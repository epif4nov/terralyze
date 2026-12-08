package api

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"time"
)

// A store owns its directory for the lifetime of the server. OS locks are
// released on process death, so the next owner can reclaim interrupted uploads.
const storeLimit int64 = 500_000_000

var errStoreFull = errors.New("shared session capacity exhausted")
var ownedFile = regexp.MustCompile(`^analysis-[0-9a-f]{32}\.(jsonl|search)$`)

type sessionStore struct {
	mu          sync.RWMutex
	sessions    map[string]*session
	dir         string
	lock        *os.File
	used, limit int64
}

func openStore(dir string) (*sessionStore, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, errors.New("session directory must be private")
	}
	lock, err := lockDirectory(filepath.Join(dir, "store.lock"))
	if err != nil {
		return nil, fmt.Errorf("lock session directory: %w", err)
	}
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, entry := range entries {
			if entry.Type().IsRegular() && ownedFile.MatchString(entry.Name()) {
				if err = os.Remove(filepath.Join(dir, entry.Name())); err != nil {
					break
				}
			}
		}
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	return &sessionStore{sessions: make(map[string]*session), dir: dir, lock: lock, limit: storeLimit}, nil
}

type sessionFiles struct {
	store        *sessionStore
	data, search *os.File
	reserved     int64
	closed       bool
}

func (s *sessionStore) createFiles() (*sessionFiles, error) {
	s.mu.RLock()
	full := len(s.sessions) >= 4096
	s.mu.RUnlock()
	if full {
		return nil, errStoreFull
	}
	prefix := filepath.Join(s.dir, "analysis-"+id())
	data, err := os.OpenFile(prefix+".jsonl", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	search, err := os.OpenFile(prefix+".search", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		data.Close()
		os.Remove(data.Name())
		return nil, err
	}
	return &sessionFiles{store: s, data: data, search: search}, nil
}
func (f *sessionFiles) reserve(n int64) bool {
	s := f.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if n > s.limit-s.used {
		return false
	}
	s.used += n
	f.reserved += n
	return true
}
func (f *sessionFiles) close() error {
	if f.closed {
		return nil
	}
	f.closed = true
	return errors.Join(f.data.Close(), f.search.Close())
}

// Release the reservation only after both files are gone, even after a failed POST.
func (f *sessionFiles) discard() {
	f.close()
	for _, file := range []*os.File{f.data, f.search} {
		if err := os.Remove(file.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
			time.AfterFunc(time.Minute, f.discard)
			return
		}
	}
	f.store.mu.Lock()
	f.store.used -= f.reserved
	f.reserved = 0
	f.store.mu.Unlock()
}

type session struct {
	mu      sync.RWMutex
	expires time.Time
	files   *sessionFiles
	entries []eventIndex
	ops     []operation
	bounds  *timeBounds
	gone    bool
}

func (e *session) expire() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.gone {
		return
	}
	e.gone = true
	e.entries = nil
	e.ops = nil
	e.files.discard()
}
func (s *sessionStore) put(id string, entry *session) {
	s.mu.Lock()
	s.sessions[id] = entry
	s.mu.Unlock()
	time.AfterFunc(time.Until(entry.expires), func() {
		entry.expire()
		time.AfterFunc(15*time.Minute, func() { s.mu.Lock(); delete(s.sessions, id); s.mu.Unlock() })
	})
}
