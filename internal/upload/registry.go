package upload

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// Registry tracks active uploads for a single connection.
// Each connection has its own registry to isolate upload state.
type Registry struct {
	uploads map[string]*Upload // upload name → Upload
	mu      sync.RWMutex
}

// Upload tracks entries for a specific upload field.
type Upload struct {
	Name      string                              // Field name (e.g., "avatar")
	Config    uploadtypes.UploadConfig            // Upload configuration
	Entries   map[string]*uploadtypes.UploadEntry // entry ID → entry
	budget    map[string]int                      // entry ID → messages left, see TakeMessage
	onlyShown map[string]bool                     // the entries of AddRefused that AddEntry never got
	files     map[*uploadtypes.UploadEntry]string // the files that core made, see File
	mu        sync.RWMutex
}

// NewRegistry creates a new upload registry.
func NewRegistry() *Registry {
	return &Registry{
		uploads: make(map[string]*Upload),
	}
}

// CreateUpload creates a new upload field with the given configuration.
// Returns error if upload with this name already exists.
func (r *Registry) CreateUpload(name string, config uploadtypes.UploadConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.uploads[name]; exists {
		return fmt.Errorf("upload %q already exists", name)
	}

	r.uploads[name] = &Upload{
		Name:    name,
		Config:  config,
		Entries: make(map[string]*uploadtypes.UploadEntry),
	}

	return nil
}

// GetUpload returns the upload for a given name.
// Returns nil if upload doesn't exist.
// Returns interface{} to satisfy the uploadRegistry interface in main package.
func (r *Registry) GetUpload(name string) interface{} {
	r.mu.RLock()
	defer r.mu.RUnlock()
	upload := r.uploads[name]
	if upload == nil {
		return nil
	}
	return upload
}

// GetAllUploads returns all uploads.
func (r *Registry) GetAllUploads() map[string]*Upload {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make(map[string]*Upload, len(r.uploads))
	for name, upload := range r.uploads {
		result[name] = upload
	}
	return result
}

// DeleteUpload removes an upload and all its entries.
func (r *Registry) DeleteUpload(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.uploads, name)
}

// AddEntry adds an upload entry to the specified upload.
// Returns error if entry validation fails.
// Invalid entries are marked but still added for error display purposes.
func (u *Upload) AddEntry(entry *uploadtypes.UploadEntry) error {
	return u.Adder()(entry)
}

// Adder returns AddEntry for all files of one message. A message can have very many files,
// so it counts the entries of the upload only one time, and only if they can be too many.
// Do not keep it for a later message: the app can change the entries in between.
func (u *Upload) Adder() func(*uploadtypes.UploadEntry) error {
	taken := -1 // the number of entries without an error, or -1 before the count
	return func(entry *uploadtypes.UploadEntry) error {
		u.mu.Lock()
		defer u.mu.Unlock()

		entry.CreatedAt = time.Now()

		if limit := u.Config.MaxEntries; taken < 0 && limit > 0 && len(u.Entries) >= limit {
			taken = 0
			for _, e := range u.Entries {
				if e.Error == "" {
					taken++
				}
			}
		}
		err := ValidateCount(taken+1, u.Config)
		if err == nil {
			err = ValidateEntry(entry, u.Config)
		}
		// A presigner can give two files the same ID. The new entry then replaces the old one.
		if old := u.Entries[entry.ID]; taken >= 0 && old != nil && old.Error == "" {
			taken--
		}
		if err != nil {
			entry.Valid = false
			entry.Error = err.Error()
			u.Entries[entry.ID] = entry
			return err
		}

		entry.Valid = true
		u.Entries[entry.ID] = entry
		if taken >= 0 && entry.Error == "" {
			taken++
		}
		// In the other modes, a presigner can set TempPath to a file of the app.
		if entry.TempPath != "" && u.Config.Mode == uploadtypes.UploadModeVolume {
			if u.files == nil {
				u.files = make(map[*uploadtypes.UploadEntry]string)
			}
			u.files[entry] = entry.TempPath
		}
		if !entry.Done { // the browser keeps the file of a preview
			if u.budget == nil {
				u.budget = make(map[string]int)
			}
			u.budget[entry.ID] = messageBudget(entry.ClientSize, u.Config.ChunkSize)
		}
		return nil
	}
}

// AddRefused adds an entry that only shows its error. HasUploads does not count it,
// if AddEntry did not get it before.
func (u *Upload) AddRefused(entry *uploadtypes.UploadEntry) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, ok := u.Entries[entry.ID]; !ok {
		if u.onlyShown == nil {
			u.onlyShown = make(map[string]bool)
		}
		u.onlyShown[entry.ID] = true
	}
	entry.CreatedAt = time.Now()
	u.Entries[entry.ID] = entry
}

// messageBudget is the number of messages that a file of this size needs: its
// chunks, one of them not full, the complete message and a cancel message. A
// client can choose its chunk size, but smaller chunks than 16 KB get no more.
func messageBudget(size int64, chunkSize int) int {
	chunk := int64(16 << 10)
	if chunkSize > 0 {
		chunk = min(chunk, int64(chunkSize))
	}
	return int(size/chunk) + 3
}

// TakeMessage reports whether an accepted entry can send one more message
// that no rate limit counts, and takes it from the budget of the entry. The
// last message of an entry ends its budget.
func (u *Upload) TakeMessage(entryID string, last bool) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	left := u.budget[entryID]
	if left <= 1 || last {
		delete(u.budget, entryID)
	} else {
		u.budget[entryID] = left - 1
	}
	return left > 0
}

// HasBudget reports whether an entry can still send messages, see TakeMessage.
func (u *Upload) HasBudget() bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return len(u.budget) > 0
}

// File returns the path of the file that core made for an entry and can remove, or "".
// If the app names a different file in UploadEntry.TempPath, or clears it, both files belong
// to the app. The absolute form of the same path is not a different file.
func (u *Upload) File(entry *uploadtypes.UploadEntry) string {
	u.mu.RLock()
	defer u.mu.RUnlock()
	path := u.files[entry]
	if path == "" || entry.TempPath == "" {
		return ""
	}
	if path != entry.TempPath {
		made, err := filepath.Abs(path)
		named, nameErr := filepath.Abs(entry.TempPath)
		if err != nil || nameErr != nil || made != named {
			return ""
		}
	}
	return path
}

// ChangedAfter reports whether an entry came after t.
func (u *Upload) ChangedAfter(t time.Time) bool {
	u.mu.RLock()
	defer u.mu.RUnlock()
	for _, entry := range u.Entries {
		if entry.CreatedAt.After(t) {
			return true
		}
	}
	return false
}

// GetEntry returns an entry by ID.
// Returns nil if entry doesn't exist.
func (u *Upload) GetEntry(entryID string) *uploadtypes.UploadEntry {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.Entries[entryID]
}

// GetEntries returns all entries for this upload.
func (u *Upload) GetEntries() []*uploadtypes.UploadEntry {
	u.mu.RLock()
	defer u.mu.RUnlock()

	entries := make([]*uploadtypes.UploadEntry, 0, len(u.Entries))
	for _, entry := range u.Entries {
		entries = append(entries, entry)
	}
	return entries
}

// GetValidEntries returns only valid entries.
func (u *Upload) GetValidEntries() []*uploadtypes.UploadEntry {
	u.mu.RLock()
	defer u.mu.RUnlock()

	entries := make([]*uploadtypes.UploadEntry, 0, len(u.Entries))
	for _, entry := range u.Entries {
		if entry.Valid {
			entries = append(entries, entry)
		}
	}
	return entries
}

// GetCompletedEntries returns only completed valid entries.
func (u *Upload) GetCompletedEntries() []*uploadtypes.UploadEntry {
	u.mu.RLock()
	defer u.mu.RUnlock()

	entries := make([]*uploadtypes.UploadEntry, 0, len(u.Entries))
	for _, entry := range u.Entries {
		if entry.Valid && entry.Done {
			entries = append(entries, entry)
		}
	}
	return entries
}

// UpdateEntry updates an existing entry.
// Returns error if entry doesn't exist.
func (u *Upload) UpdateEntry(entryID string, updateFn func(*uploadtypes.UploadEntry)) error {
	u.mu.Lock()
	defer u.mu.Unlock()

	entry, exists := u.Entries[entryID]
	if !exists {
		return fmt.Errorf("entry %q not found", entryID)
	}

	updateFn(entry)
	return nil
}

// RemoveEntry removes an entry by ID.
func (u *Upload) RemoveEntry(entryID string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.files, u.Entries[entryID])
	delete(u.Entries, entryID)
	delete(u.onlyShown, entryID)
	delete(u.budget, entryID)
}

// RemoveFailed removes the entries that have an error, and reports whether
// there was one. They keep their budget, because the client can still send
// chunks of them.
func (u *Upload) RemoveFailed() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	before := len(u.Entries)
	for id, entry := range u.Entries {
		if entry.Error != "" {
			delete(u.Entries, id)
			delete(u.onlyShown, id)
			delete(u.files, entry)
		}
	}
	return len(u.Entries) < before
}

// ClearEntries removes all entries.
func (u *Upload) ClearEntries() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.Entries = make(map[string]*uploadtypes.UploadEntry)
	u.onlyShown, u.budget, u.files = nil, nil, nil
}

// HasError returns true if any entry has an error.
func (u *Upload) HasError() bool {
	u.mu.RLock()
	defer u.mu.RUnlock()

	for _, entry := range u.Entries {
		if entry.Error != "" {
			return true
		}
	}
	return false
}

// GetError returns the error of the entry that is in the registry for the longest time,
// or an empty string. So the page does not change between two errors.
func (u *Upload) GetError() string {
	u.mu.RLock()
	defer u.mu.RUnlock()

	var first *uploadtypes.UploadEntry
	for _, entry := range u.Entries {
		if entry.Error != "" && (first == nil || entry.CreatedAt.Before(first.CreatedAt)) {
			first = entry
		}
	}
	if first == nil {
		return ""
	}
	return first.Error
}

// HasUploads checks if there are any uploads for the given field name.
// Implements UploadAccessor interface for use with Context.
func (r *Registry) HasUploads(name string) bool {
	upload := r.GetUpload(name)
	if upload == nil {
		return false
	}
	u := upload.(*Upload)
	u.mu.RLock()
	defer u.mu.RUnlock()
	return len(u.Entries) > len(u.onlyShown)
}

// GetCompletedUploads returns all completed upload entries for the given field name.
// Implements UploadAccessor interface for use with Context.
func (r *Registry) GetCompletedUploads(name string) []*uploadtypes.UploadEntry {
	upload := r.GetUpload(name)
	if upload == nil {
		return nil
	}
	u := upload.(*Upload)

	var completed []*uploadtypes.UploadEntry
	for _, entry := range u.GetEntries() {
		if entry.Done && entry.Valid && entry.Error == "" {
			completed = append(completed, entry)
		}
	}
	return completed
}
