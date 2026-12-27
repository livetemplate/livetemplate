package upload

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// CreateRetainedFile creates an empty staging file under dir for a Volume-mode
// upload that should persist. Unlike TempFileManager.CreateTempFile, the file is
// not tracked by any session, so RemoveSession never deletes it — the app owns
// its lifecycle. Returns the created file's path (dir/uploadName/entryID).
func CreateRetainedFile(dir, uploadName, entryID string) (string, error) {
	target := filepath.Join(dir, uploadName)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return "", fmt.Errorf("failed to create upload dir %q: %w", target, err)
	}
	path := filepath.Join(target, entryID)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", fmt.Errorf("failed to create retained file: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("failed to close retained file: %w", err)
	}
	return path, nil
}

// TempFileManager manages temporary upload files with automatic cleanup.
// Each session has a folder with its files. A folder for each field in it would double the
// time that a form with a small file needs for the disk.
type TempFileManager struct {
	baseDir string
	mu      sync.RWMutex
	files   map[string]*tempFileInfo // entry ID → file info
}

type tempFileInfo struct {
	path      string
	createdAt time.Time
	sessionID string
}

// NewTempFileManager creates a new temp file manager.
// baseDir defaults to ./.uploads/.tmp if empty (relative to current working directory).
// This avoids cross-filesystem rename issues when moving uploaded files.
func NewTempFileManager(baseDir string) (*TempFileManager, error) {
	if baseDir == "" {
		baseDir = filepath.Join(".", ".uploads", ".tmp")
	}

	// Create base directory if it doesn't exist
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create temp directory: %w", err)
	}

	return &TempFileManager{
		baseDir: baseDir,
		files:   make(map[string]*tempFileInfo),
	}, nil
}

// sessionDir returns the folder of a session. A browser or a user can choose the
// session ID, so it can hold "../". The hash is always the name of one folder.
func (m *TempFileManager) sessionDir(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return filepath.Join(m.baseDir, hex.EncodeToString(sum[:]))
}

// CreateTempFile creates a temporary file for an upload entry.
// Path format: {baseDir}/{hash of sessionID}/{entryID}
func (m *TempFileManager) CreateTempFile(sessionID, entryID string) (string, error) {
	f, err := m.create(sessionID, entryID)
	if err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("failed to close temp file after creation: %w", err)
	}
	return f.Name(), nil
}

// create is CreateTempFile, and the file is open for writing.
func (m *TempFileManager) create(sessionID, entryID string) (*os.File, error) {
	if sessionID == "" || entryID == "" {
		return nil, fmt.Errorf("sessionID and entryID are required")
	}

	// Only the user of the server can open the folder. The file keeps the usual mode,
	// because an app can move it to a folder that a different program reads.
	dir := m.sessionDir(sessionID)
	err := os.Mkdir(dir, 0o700)
	if os.IsNotExist(err) { // somebody removed the base folder
		err = os.MkdirAll(dir, 0o700)
	}
	if err != nil && !os.IsExist(err) {
		return nil, fmt.Errorf("failed to create upload directory: %w", err)
	}

	path := filepath.Join(dir, entryID)
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("failed to create temp file: %w", err)
	}

	// Track the file
	m.mu.Lock()
	m.files[entryID] = &tempFileInfo{
		path:      path,
		createdAt: time.Now(),
		sessionID: sessionID,
	}
	m.mu.Unlock()

	return f, nil
}

// GetFilePath returns the path for a temp file by entry ID.
// Returns empty string if file doesn't exist.
func (m *TempFileManager) GetFilePath(entryID string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()

	info, exists := m.files[entryID]
	if !exists {
		return ""
	}
	return info.path
}

// RemoveFile removes a temp file by entry ID.
func (m *TempFileManager) RemoveFile(entryID string) error {
	m.mu.Lock()
	info, exists := m.files[entryID]
	if !exists {
		m.mu.Unlock()
		return nil // Already removed
	}
	delete(m.files, entryID)
	m.mu.Unlock()

	// Remove the file
	if err := os.Remove(info.path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to remove temp file: %w", err)
	}

	return nil
}

// RemoveSession removes the folder of a session with all its files. First it removes the
// files that it knows, because most folders are then empty, and os.RemoveAll reads a folder.
func (m *TempFileManager) RemoveSession(sessionID string) error {
	m.mu.Lock()
	// Find all files for this session
	var toRemove []string
	for entryID, info := range m.files {
		if info.sessionID == sessionID {
			toRemove = append(toRemove, info.path)
			delete(m.files, entryID)
		}
	}
	m.mu.Unlock()

	for _, path := range toRemove {
		_ = os.Remove(path) // os.RemoveAll below gives the error, and the app can have moved the file
	}
	dir := m.sessionDir(sessionID)
	if err := os.Remove(dir); err == nil || os.IsNotExist(err) {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("failed to remove session directory: %w", err)
	}

	return nil
}

// CleanupStale removes temp files older than the specified TTL.
// Returns the number of files removed.
func (m *TempFileManager) CleanupStale(ttl time.Duration) (int, error) {
	m.mu.Lock()
	now := time.Now()
	var toRemove []*tempFileInfo

	// Find stale files and collect their info
	for entryID, info := range m.files {
		if now.Sub(info.createdAt) > ttl {
			toRemove = append(toRemove, info)
			delete(m.files, entryID)
		}
	}
	m.mu.Unlock()

	// Remove the files
	var removed int
	for _, info := range toRemove {
		if err := os.Remove(info.path); err != nil && !os.IsNotExist(err) {
			// Log error but continue cleanup
			continue
		}
		removed++
	}

	return removed, nil
}

// Count returns the number of tracked temp files.
func (m *TempFileManager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.files)
}

// GenerateEntryID generates a unique entry ID for an upload.
// Returns an error if random generation fails (extremely rare).
func GenerateEntryID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("failed to generate entry ID: %w", err)
	}
	return hex.EncodeToString(b), nil
}
