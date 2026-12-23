package builds

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/vcwx/rpm/files"
)

type Entry struct {
	InputHash  string    `json:"input_hash"`
	Timestamp  time.Time `json:"timestamp"`
	DurationMs int64     `json:"duration_ms"`
}

type Store struct {
	path    string
	entries map[string]*Entry
	mu      sync.RWMutex
}

func NewStore(path string) *Store {
	return &Store{
		path:    path,
		entries: make(map[string]*Entry),
	}
}

func (s *Store) Load() error {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to read builds file %s: %w", s.path, err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err = json.Unmarshal(data, &s.entries); err != nil {
		return fmt.Errorf("failed to parse builds file %s: %w", s.path, err)
	}

	return nil
}

func (s *Store) Get(targetID string) (*Entry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	entry, ok := s.entries[targetID]
	return entry, ok
}

func (s *Store) Set(targetID string, entry *Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.entries[targetID] = entry
}

func (s *Store) Delete(targetID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, ok := s.entries[targetID]
	delete(s.entries, targetID)
	return ok
}

func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal builds: %w", err)
	}

	if err = files.WriteAtomic(s.path, data, 0644); err != nil {
		return fmt.Errorf("failed to write builds file %s: %w", s.path, err)
	}

	return nil
}
