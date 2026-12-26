package livetemplate

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"hash/maphash"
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
	directPrefix = "lvt-direct-uploads:"

	// directLifetime is as long as both built-in stores keep a session that nobody uses.
	directLifetime = 24 * time.Hour

	// maxDirectFiles limits the addresses that the SessionStore keeps for one session.
	maxDirectFiles = 1000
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

// directFileKey names a file by all that the browser must send back. It is a hash, so
// the store has no signed address, and a long name takes no more room. The address
// counts as it is: two forms of one address are two addresses.
func directFileKey(groupID, field, address, name string, size int64) string {
	return directKey(groupID, field, address, name, strconv.FormatInt(size, 10))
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

// keepDirect keeps the files of an answer to upload_start that get an address. It
// returns an error if the SessionStore cannot give them back.
func (h *liveHandler) keepDirect(ctx context.Context, groupID string, response *upload.UploadStartResponse, uploads uploadRegistry) error {
	u, err := findUpload(uploads, response.UploadName)
	if err != nil {
		return err
	}
	var files []*uploadtypes.UploadEntry
	for _, info := range response.Entries {
		if info.External != nil {
			files = append(files, u.GetEntry(info.EntryID))
		}
	}
	if len(files) == 0 {
		return nil
	}
	return h.giveDirect(ctx, groupID, response.UploadName, files)
}

func (h *liveHandler) giveDirect(ctx context.Context, groupID, field string, files []*uploadtypes.UploadEntry) error {
	if len(files) > maxDirectFiles {
		return fmt.Errorf("%d files at once, the limit is %d", len(files), maxDirectFiles)
	}
	until := time.Now().Add(directLifetime).Unix()
	keys := make([]string, len(files))
	for i, f := range files {
		keys[i] = directFileKey(groupID, field, f.ExternalRef, f.ClientName, f.ClientSize)
		record, err := jsonutil.API.Marshal(directUpload{ID: f.ID, Type: f.ClientType, Until: until})
		if err != nil {
			return err
		}
		if err := h.storeSet(ctx, keys[i], record); err != nil {
			return fmt.Errorf("the SessionStore did not take an address: %w", err)
		}
	}
	if file, err := h.directUpload(ctx, keys[0]); err != nil {
		return err
	} else if file.ID == "" {
		return errors.New("the SessionStore did not give back an address that it took")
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
func (h *liveHandler) limitDirect(ctx context.Context, groupID string, added []string) error {
	old, err := h.listDirect(ctx, groupID, added)
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx) // the list no longer has these files, so this is the only time to remove them
	for _, key := range old {
		_ = called("SessionStore.Delete", func() error {
			h.config.SessionStore.Delete(ctx, directPrefix+key)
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

	list := directKey(groupID)
	stored, err := h.storeGet(ctx, list)
	if err != nil {
		return nil, err
	}
	var keys []string // without the prefix
	if record, ok := stored.([]byte); ok {
		_ = jsonutil.API.Unmarshal(record, &keys) // without a list, the count begins again
	}
	isNew := make(map[string]bool, len(added))
	for _, key := range added {
		isNew[strings.TrimPrefix(key, directPrefix)] = true
	}
	keys = slices.DeleteFunc(keys, func(key string) bool { return isNew[key] })
	for key := range isNew {
		keys = append(keys, key)
	}
	extra := max(0, len(keys)-maxDirectFiles)
	record, err := jsonutil.API.Marshal(keys[extra:])
	if err != nil {
		return nil, err
	}
	return keys[:extra], h.storeSet(ctx, list, record)
}
