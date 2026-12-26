package livetemplate

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/maphash"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/jsonutil"
	"github.com/livetemplate/livetemplate/internal/upload"
	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

const (
	directPrefix   = "lvt-direct-uploads:"
	directHashSize = 43 // characters of a key after the prefix

	// directLifetime is as long as both built-in stores keep a session that nobody uses.
	directLifetime = 24 * time.Hour

	// maxDirectFiles limits the addresses that the SessionStore keeps for one session.
	maxDirectFiles = 1000

	// maxDirectWriters limits the starts over a WebSocket that wait for the SessionStore,
	// and directWriteTime limits how long one of them goes on.
	maxDirectWriters = 256
	directWriteTime  = 30 * time.Second
)

const directStoreFailed = "Cannot keep the addresses of Direct uploads in the SessionStore"

var errUnknownUpload = errors.New("the upload is not known or too old, upload the file again")

// directUpload is a file for which the server gave an address of a storage. The
// browser sends the address back when the file is there. Without a WebSocket that is
// a new request, maybe to a different server, so the SessionStore keeps one value for
// each file. Its key has the rest of the file, see directFileKey.
type directUpload struct {
	ID    string `json:"direct_upload"` // a name that no state of an app has
	Type  string `json:"type"`
	Until int64  `json:"until"` // Unix time
}

// directFileKey names a file by its page and by what the browser must send back. It is a
// hash, so the store has no signed address, and a long name takes no more room. The
// address counts as it is: two forms of one address are two addresses. The size is not
// in the key: only the browser knows it, and for two files with one name the client
// sends the size of the last one.
func directFileKey(groupID, page, field, address, name string) string {
	return directKey(groupID, page, field, address, name)
}

// directPage names the page of a request. Handlers can share a store and a session, and
// each has its own guard and its own storage. The path is the one that the browser sent,
// because http.StripPrefix gives the same URL.Path to handlers with different prefixes.
func (h *liveHandler) directPage(r *http.Request) string {
	path, _, _ := strings.Cut(r.RequestURI, "?")
	if path == "" {
		path = r.URL.Path
	}
	return strconv.Quote(h.config.Template.name) + path
}

func directKey(parts ...string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q", parts))
	return directPrefix + base64.RawURLEncoding.EncodeToString(sum[:])
}

// validateDirectCount limits the files of one message without a WebSocket.
func validateDirectCount(count int, config uploadtypes.UploadConfig) error {
	if config.MaxEntries <= 0 || config.MaxEntries > maxDirectFiles {
		config.MaxEntries = maxDirectFiles
	}
	return upload.ValidateCount(count, config)
}

// directRecord is a file as the SessionStore keeps it.
type directRecord struct {
	key   string
	value []byte
}

// directRecords returns the files of an answer to upload_start that get an address.
func directRecords(groupID, page string, response *upload.UploadStartResponse) ([]directRecord, error) {
	until := time.Now().Add(directLifetime).Unix()
	var files []directRecord
	for _, info := range response.Entries {
		if info.External == nil {
			continue
		}
		value, err := jsonutil.API.Marshal(directUpload{ID: info.EntryID, Type: info.ClientType, Until: until})
		if err != nil {
			return nil, err
		}
		files = append(files, directRecord{directFileKey(groupID, page, response.UploadName, info.External.URL, info.ClientName), value})
	}
	return files, nil
}

// keepDirect keeps the files of an answer to upload_start that get an address. It
// returns an error if the SessionStore cannot give them back.
func (h *liveHandler) keepDirect(ctx context.Context, groupID, page string, response *upload.UploadStartResponse) error {
	files, err := directRecords(groupID, page, response)
	if err != nil {
		return err
	}
	return h.giveDirect(ctx, groupID, files)
}

// keepDirectLater is keepDirect for a WebSocket. The connection knows its addresses, and
// needs the store only if it is gone at the end of the upload. So the answer and the
// other messages of the connection do not wait for the store.
func (h *liveHandler) keepDirectLater(ctx context.Context, groupID, page string, response *upload.UploadStartResponse) {
	field := response.UploadName
	failed := func(err error) {
		if isPanic(err) {
			return // the log has it already
		}
		slog.Warn(directStoreFailed,
			slog.String("component", "upload_handler"),
			slog.String("upload_name", field),
			slog.Any("error", err))
	}
	files, err := directRecords(groupID, page, response)
	if err != nil {
		failed(err)
		return
	}
	if len(files) == 0 {
		return
	}
	if h.directWriters.Add(1) > maxDirectWriters {
		h.directWriters.Add(-1)
		failed(errors.New("the SessionStore is too slow, and too many uploads wait for it"))
		return
	}
	h.shutdownWg.Add(1) // the client can end the upload on the next server
	go func() {
		defer h.shutdownWg.Done()
		defer h.directWriters.Add(-1)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), directWriteTime)
		defer cancel()
		if err := h.giveDirect(ctx, groupID, files); err != nil {
			failed(err)
		}
	}()
}

func (h *liveHandler) giveDirect(ctx context.Context, groupID string, files []directRecord) error {
	if len(files) == 0 {
		return nil
	}
	if len(files) > maxDirectFiles {
		return fmt.Errorf("%d files at once, the limit is %d", len(files), maxDirectFiles)
	}
	keys := make([]string, len(files))
	for i, f := range files {
		keys[i] = f.key
		err := ctx.Err() // a store can ignore the context
		if err == nil {
			err = h.storeSet(ctx, f.key, f.value)
		}
		if err != nil {
			return fmt.Errorf("the SessionStore did not take an address: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A store that changes the value is of no use here. A store that does not have it yet
	// can be a replica that is a little behind.
	if _, err := h.directUpload(ctx, keys[0]); err != nil {
		return err
	}
	return h.limitDirect(ctx, groupID, keys)
}

// directUpload returns the file of a key, or a file without an ID if there is none.
func (h *liveHandler) directUpload(ctx context.Context, key string) (directUpload, error) {
	stored, err := h.storeGet(ctx, key)
	if stored == nil {
		return directUpload{}, err
	}
	record, ok := stored.([]byte)
	if !ok {
		return directUpload{}, fmt.Errorf("the SessionStore returned %T and not the []byte that it took", stored)
	}
	var file directUpload
	if err := jsonutil.API.Unmarshal(record, &file); err != nil {
		return directUpload{}, fmt.Errorf("the SessionStore did not return the address that it took: %w", err)
	}
	if file.Until < time.Now().Unix() {
		return directUpload{}, nil
	}
	return file, nil
}

var (
	directSeed  = maphash.MakeSeed()
	directLocks [64]sync.Mutex // by session group, for all handlers, because they can share a store
)

// limitDirect removes the oldest files of a session that has too many. If the session
// starts one of these files again at the same moment, with the same address, the file can
// go too. Its upload then gets errUnknownUpload.
//
// The list and the new files are in the store before the old files go. So if the store is
// too slow for this, the old files stay for their lifetime, and that is no error.
func (h *liveHandler) limitDirect(ctx context.Context, groupID string, added []string) error {
	old, err := h.listDirect(ctx, groupID, added)
	if err != nil {
		return err
	}
	// The list no longer has these files, so this is the only time to remove them.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), directWriteTime)
	defer cancel()
	for i, key := range old {
		if err := ctx.Err(); err != nil {
			slog.Warn("The SessionStore is too slow to remove the old addresses of Direct uploads",
				slog.String("component", "upload_handler"),
				slog.Int("left", len(old)-i),
				slog.Any("error", err))
			return nil
		}
		_ = called("SessionStore.Delete", func() error {
			h.config.SessionStore.Delete(ctx, key)
			return nil
		})
	}
	return nil
}

// listDirect adds files to the list of a session, and returns the oldest ones that the
// list has no room for. The list is only for this limit: if two servers write it at the
// same moment, a file can be missing in it, and then it stays for its lifetime in the
// store. Other sessions can wait for the lock, so nothing else runs under it.
func (h *liveHandler) listDirect(ctx context.Context, groupID string, added []string) ([]string, error) {
	lock := &directLocks[maphash.String(directSeed, groupID)%uint64(len(directLocks))]
	lock.Lock()
	defer lock.Unlock()

	key := directKey(groupID)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stored, err := h.storeGet(ctx, key)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	record, _ := stored.([]byte)
	list, old := addDirectKeys(record, added)
	return old, h.storeSet(ctx, key, list)
}

// addDirectKeys adds keys to a list, and returns the oldest ones that it has no room for.
// A list is one JSON string with the hashes of the keys, the oldest first. All have the
// same size, so a start of a session with many files does not parse them. If the record
// is no list, the count begins again.
func addDirectKeys(record []byte, added []string) (list []byte, old []string) {
	isNew := make(map[string]bool, len(added))
	for _, key := range added {
		isNew[strings.TrimPrefix(key, directPrefix)] = true
	}
	var hashes []byte
	if n := len(record) - 2; n > 0 && n%directHashSize == 0 && record[0] == '"' {
		hashes = record[1 : n+1]
	}
	list = make([]byte, 0, len(hashes)+len(isNew)*directHashSize+2)
	list = append(list, '"')
	for hash := range slices.Chunk(hashes, directHashSize) {
		if !isNew[string(hash)] {
			list = append(list, hash...)
		}
	}
	for hash := range isNew {
		list = append(list, hash...)
	}
	if extra := len(list) - 1 - maxDirectFiles*directHashSize; extra > 0 {
		for hash := range slices.Chunk(list[1:1+extra], directHashSize) {
			old = append(old, directPrefix+string(hash))
		}
		list = append(list[:1], list[1+extra:]...)
	}
	return append(list, '"'), old
}
