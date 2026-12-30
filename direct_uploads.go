package livetemplate

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
	"github.com/livetemplate/livetemplate/pubsub"
)

const (
	// directLifetime is how long the browser can end an upload.
	directLifetime = 24 * time.Hour

	// maxDirectFiles limits the files of one message without a WebSocket.
	maxDirectFiles = 1000

	secretSize  = 32               // bytes
	keptSecrets = 3                // so an upload can end after the shared secret changed
	askAgain    = 10 * time.Second // between two questions for the shared secret
	askWait     = 2 * time.Second  // the longest wait for an answer
)

var errUnknownUpload = errors.New("the upload is not known or too old, upload the file again")

// directUploads is what a handler keeps for Direct uploads.
type directUploads struct {
	uploadKeys keyRing
}

// sealedFile is a file for which the server gave an address of a storage. Core does not keep
// it: the browser gets it as a text that it can neither read nor change, and sends the text
// back when the file is in the storage. So the upload can end on a different server.
type sealedFile struct {
	ID      string `json:"i"`
	Name    string `json:"n"`
	Type    string `json:"t"`
	Size    int64  `json:"s"`
	Address string `json:"a"`
	Started int64  `json:"b"` // Unix time in milliseconds
}

// uploadScope says who can end an upload, and where. Each scope has its own key.
type uploadScope struct{ groupID, userID, template, path, field string }

// uploadScope is the only place that makes a scope. Handlers can share a session, and each has
// its own guard and its own storage, so the template and the path are parts of it. The path is the one that the
// browser sent, because http.StripPrefix gives the same URL.Path to handlers with different
// prefixes.
func (h *liveHandler) uploadScope(r *http.Request, groupID, userID, field string) uploadScope {
	path, _, _ := strings.Cut(r.RequestURI, "?")
	if path == "" {
		path = r.URL.Path
	}
	return uploadScope{groupID, userID, h.config.Template.name, path, field}
}

// box makes the cipher of a scope.
func (s uploadScope) box(secret []byte) cipher.AEAD {
	var text []byte
	for _, part := range []string{"upload", s.groupID, s.userID, s.template, s.path, s.field} {
		text = append(binary.AppendUvarint(text, uint64(len(part))), part...) // the length keeps "a", "bc" and "ab", "c" apart
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(text)
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		panic(err) // the key always has 32 bytes
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err) // AES always has the right block size
	}
	return box
}

func (f sealedFile) seal(box cipher.AEAD) string {
	text, _ := jsonutil.API.Marshal(f) // strings and numbers have no error
	return base64.RawURLEncoding.EncodeToString(box.Seal(nil, nil, text, nil))
}

// openFile returns nil if no box opens the text.
func openFile(boxes []cipher.AEAD, sealed string) *sealedFile {
	data, err := base64.RawURLEncoding.DecodeString(sealed)
	if err != nil {
		return nil
	}
	for _, box := range boxes {
		if text, err := box.Open(nil, nil, data, nil); err == nil {
			var file sealedFile
			if jsonutil.API.Unmarshal(text, &file) == nil {
				return &file
			}
		}
	}
	return nil
}

// ownSecret is the secret of this process. Without a pubsub.KeySharer, an upload over HTTP can
// end only in the process where it started.
var ownSecret = func() []byte {
	secret := make([]byte, secretSize)
	_, _ = rand.Read(secret) // it never returns an error
	return secret
}()

// keyRing has the secrets that open the files of a handler.
type keyRing struct {
	sharer pubsub.KeySharer // nil if no other server has the secret

	mu       sync.Mutex
	secrets  [][]byte      // The first one seals, and the others did so before. A change makes a new slice.
	asked    time.Time     // the time of the last question for the shared secret
	answered chan struct{} // closed when that question has its answer
	waits    bool          // it has none yet
}

func (k *keyRing) all() [][]byte {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.known()
}

func (k *keyRing) known() [][]byte {
	if len(k.secrets) == 0 {
		k.secrets = [][]byte{ownSecret}
	}
	return k.secrets
}

// ask asks for the shared secret, but not all the time. It does not wait for the answer, and
// returns the channel that closes then, and how long a request can still wait for it.
func (k *keyRing) ask() (<-chan struct{}, time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.sharer != nil && !k.waits && time.Since(k.asked) >= askAgain {
		k.asked, k.answered, k.waits = time.Now(), make(chan struct{}), true
		go k.take(k.known()[0], k.answered)
	}
	return k.answered, time.Until(k.asked.Add(askWait))
}

// take puts the shared secret in front. If there is none, the other servers get the one of this
// server. So a Redis that lost the secret has it again after a short time.
func (k *keyRing) take(mine []byte, answered chan struct{}) {
	defer close(answered)
	ctx, cancel := context.WithTimeout(context.Background(), askWait)
	defer cancel()
	var shared []byte
	err := called("KeySharer.SharedKey", func() (err error) {
		shared, err = k.sharer.SharedKey(ctx, slices.Clone(mine))
		return err
	})
	if err == nil && len(shared) < secretSize {
		err = fmt.Errorf("it has %d bytes, and must have %d or more", len(shared), secretSize)
	}
	logFailed(slog.LevelWarn, "No secret that all servers share, so an upload without a WebSocket can end only on the server where it started", err)

	k.mu.Lock()
	defer k.mu.Unlock()
	k.waits = false
	if err != nil {
		return
	}
	secrets := [][]byte{slices.Clone(shared)}
	for _, old := range k.known() {
		if !hmac.Equal(old, shared) && len(secrets) < keptSecrets {
			secrets = append(secrets, old)
		}
	}
	k.secrets = secrets
}

// wait asks for the shared secret and waits for the answer. All requests of this time wait for
// the same one. It returns false if there is nobody to ask.
func (k *keyRing) wait(ctx context.Context) bool {
	answered, left := k.ask()
	if answered == nil {
		return false
	}
	select {
	case <-answered:
	case <-ctx.Done():
	case <-time.After(left):
	}
	return true
}

// open returns the file of each entry, or nil for a text that this server cannot open.
// Another server can have a newer secret, so it then asks for it.
func (k *keyRing) open(ctx context.Context, scope uploadScope, entries []upload.CompletedEntryMeta) []*sealedFile {
	files := make([]*sealedFile, len(entries))
	try := func() bool {
		var boxes []cipher.AEAD
		for _, secret := range k.all() {
			boxes = append(boxes, scope.box(secret))
		}
		for i, e := range entries {
			if files[i] == nil {
				files[i] = openFile(boxes, e.Sealed)
			}
		}
		return !slices.Contains(files, nil)
	}
	if !try() && k.wait(ctx) {
		try()
	}
	return files
}

// shareUploadKeys lets the servers of an app end the uploads of each other. An app without a
// Direct upload needs no secret in its broadcaster.
func (h *liveHandler) shareUploadKeys() {
	sharer, ok := h.config.PubSubBroadcaster.(pubsub.KeySharer)
	if !ok {
		return
	}
	for _, c := range h.config.UploadConfigs {
		if c.Mode == uploadtypes.UploadModeDirect {
			h.uploadKeys.sharer = sharer
			h.uploadKeys.wait(context.Background())
			return
		}
	}
}

// validateDirectCount limits the files of one message without a WebSocket.
func validateDirectCount(count int, config uploadtypes.UploadConfig) error {
	if config.MaxEntries <= 0 || config.MaxEntries > maxDirectFiles {
		config.MaxEntries = maxDirectFiles
	}
	return upload.ValidateCount(count, config)
}

// sealDirect gives the browser each file of an answer to upload_start that gets an address.
// started is a time before the address was made, so a sign-out in between ends it too.
func (h *liveHandler) sealDirect(r *http.Request, groupID, userID string, started time.Time, response *upload.UploadStartResponse) {
	var box cipher.AEAD
	for i := range response.Entries {
		info := &response.Entries[i]
		if info.External == nil {
			continue
		}
		if box == nil {
			h.uploadKeys.ask() // no start waits for the answer
			box = h.uploadScope(r, groupID, userID, response.UploadName).box(h.uploadKeys.all()[0])
		}
		info.Sealed = sealedFile{
			ID: info.EntryID, Name: info.ClientName, Type: info.ClientType, Size: info.ClientSize,
			Address: info.External.URL, Started: started.UnixMilli(),
		}.seal(box)
	}
}

// openDirect returns the files of the end of an upload. A file that this session and user did
// not start on this page for this field is nil, and one that is too old or from before a
// sign-out too.
func (h *liveHandler) openDirect(r *http.Request, groupID, userID string, msg *upload.UploadCompleteHTTPMessage) (files []*sealedFile, err error) {
	files = h.uploadKeys.open(r.Context(), h.uploadScope(r, groupID, userID, msg.UploadName), msg.Entries)
	if !slices.ContainsFunc(files, func(f *sealedFile) bool { return f != nil }) {
		return files, nil
	}
	store := coreStore{h.config.SessionStore}
	ended, err := store.ended(r.Context(), store.session(groupID))
	for i, f := range files {
		if f == nil {
			continue
		}
		started := time.UnixMilli(f.Started)
		if err != nil || !started.After(ended) || time.Since(started) > directLifetime {
			files[i] = nil
		}
	}
	return files, err
}
