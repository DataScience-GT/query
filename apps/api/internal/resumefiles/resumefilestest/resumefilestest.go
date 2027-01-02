// Package resumefilestest is a resume bucket in memory, for tests.
package resumefilestest

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/DataScience-GT/query/apps/api/internal/resumefiles"
)

// Store is a resumefiles.Store that keeps its objects in memory.
type Store struct {
	mu      sync.Mutex
	objects map[string][]byte
	// PutErr and DeleteErr, when set, are what Put and Delete answer.
	PutErr, DeleteErr error
}

// Put stores pdf under key.
func (s *Store) Put(_ context.Context, key string, pdf []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.PutErr != nil {
		return s.PutErr
	}
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = slices.Clone(pdf)
	return nil
}

// Get reads key.
func (s *Store) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pdf, ok := s.objects[key]; ok {
		return pdf, nil
	}
	return nil, resumefiles.ErrNotFound
}

// Delete removes key.
func (s *Store) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DeleteErr != nil {
		return s.DeleteErr
	}
	delete(s.objects, key)
	return nil
}

// Keys are the keys of what is stored, sorted.
func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.objects))
}
