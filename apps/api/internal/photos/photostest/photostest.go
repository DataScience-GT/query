// Package photostest is a photo bucket held in memory, for tests.
package photostest

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/DataScience-GT/query/apps/api/internal/photos"
)

// Store is a photos.Store over a map. Do not set its fields during a call.
type Store struct {
	// PutErr and DeleteErr, when set, are what Put and Delete answer.
	PutErr, DeleteErr error
	// DeleteFails is how many more Deletes fail before one works.
	DeleteFails int
	// OnPut runs after each object Put stores.
	OnPut func()

	mu      sync.Mutex
	objects map[string][]byte
	gets    int
}

var _ photos.Store = (*Store)(nil)

func (s *Store) Put(_ context.Context, key, _ string, data []byte) error {
	if s.PutErr != nil {
		return s.PutErr
	}
	s.Add(key, data)
	if s.OnPut != nil {
		s.OnPut()
	}
	return nil
}

func (s *Store) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	if data, ok := s.objects[key]; ok {
		return data, nil
	}
	return nil, photos.ErrNotFound
}

func (s *Store) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.DeleteErr != nil {
		return s.DeleteErr
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.DeleteFails > 0 {
		s.DeleteFails--
		return errors.New("photostest: delete failed")
	}
	delete(s.objects, key)
	return nil
}

// Add puts an object there without going through Put.
func (s *Store) Add(key string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.objects == nil {
		s.objects = map[string][]byte{}
	}
	s.objects[key] = data
}

// Keys are the objects held, sorted.
func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Sorted(maps.Keys(s.objects))
}

// Gets is how many reads the bucket has had.
func (s *Store) Gets() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets
}
