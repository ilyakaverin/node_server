// Package storage maintains the watcher's per-resource URL snapshots.
package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"unicode/utf8"
)

// Change distinguishes the silent baseline from a potential notification.
type Change uint8

const (
	Unchanged Change = iota
	FirstRun
	NewFiles
)

var ErrLocked = errors.New("another watcher holds the database lock")

// Store is shared by all resources in one run. Do not copy it after opening.
type Store struct {
	mu   sync.Mutex
	path string
	lock *os.File
}

// Open takes an advisory lock for the entire run, including time spent sending
// mail. The lock must survive replacement of the database inode.
func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("database path is empty")
	}
	// Keep the lock and all subsequent operations anchored to one directory.
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	lock, _, err := openRegular(path+".lock", os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, fmt.Errorf("open database lock: %w", err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("lock database: %w", err)
	}
	return &Store{path: path, lock: lock}, nil
}

// Close releases the lock. Never unlink the lock file: another process could
// already have opened it and a new file would allow two simultaneous owners.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lock == nil {
		return nil
	}
	err := s.lock.Close()
	s.lock = nil
	return err
}

// Compare does not save current. A failed delivery can therefore be retried.
func (s *Store) Compare(id string, current []string) (Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	files, err := s.load()
	if err != nil {
		return Unchanged, err
	}
	if len(current) == 0 {
		return Unchanged, nil
	}
	previous, ok := files[id]
	if !ok {
		return FirstRun, nil
	}
	known := make(map[string]bool, len(previous))
	for _, link := range previous {
		known[link] = true
	}
	for _, link := range current {
		if !known[link] {
			return NewFiles, nil
		}
	}
	return Unchanged, nil
}

// Save replaces just one resource's snapshot. Always read again under the
// mutex because other resources may have been saved since Compare.
func (s *Store) Save(id string, urls []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	files, err := s.load()
	if err != nil {
		return err
	}
	if urls == nil {
		urls = []string{}
	}
	if id == "" || !utf8.ValidString(id) || !validURLs(urls) {
		return errors.New("invalid resource ID or URL list")
	}
	files[id] = urls
	data, err := json.MarshalIndent(map[string]map[string][]string{"parsedFiles": files}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode database: %w", err)
	}
	return replace(s.path, data)
}

// load requires s.mu. Even a comparison can move a corrupt file aside.
func (s *Store) load() (map[string][]string, error) {
	if s.lock == nil {
		return nil, os.ErrClosed
	}
	data, err := readDatabase(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return make(map[string][]string), nil
	}
	if err != nil {
		return nil, fmt.Errorf("read database: %w", err)
	}
	files, err := decode(data)
	if err == nil {
		return files, nil
	}
	backup, backupErr := backupCorrupt(s.path, data)
	if backupErr != nil {
		return nil, fmt.Errorf("back up corrupt database: %w", backupErr)
	}
	slog.Error("corrupt database backed up, starting with empty history", "backup", backup, "reason", err)
	return make(map[string][]string), nil
}

func decode(data []byte) (map[string][]string, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("invalid UTF-8")
	}
	// Map lookup is case-sensitive, like JSON.parse, and ignores legacy users.
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var files map[string][]string
	if err := json.Unmarshal(doc["parsedFiles"], &files); err != nil || files == nil {
		return nil, errors.New("expected parsedFiles object with arrays of URLs")
	}
	for _, urls := range files {
		if !validURLs(urls) {
			return nil, errors.New("invalid URL array in parsedFiles")
		}
	}
	return files, nil
}

// Keep legacy URL strings verbatim. encoding/json also decodes null into
// a string's zero value, which cannot be a valid file link.
func validURLs(urls []string) bool {
	if urls == nil {
		return false
	}
	for _, link := range urls {
		if link == "" || !utf8.ValidString(link) {
			return false
		}
	}
	return true
}
