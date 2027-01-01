package photos

import (
	"context"
	"errors"
	"fmt"
	"io"

	"cloud.google.com/go/storage"

	"github.com/DataScience-GT/query/apps/api/internal/gcsbucket"
)

// maxStoredBytes bounds what one read holds in memory. An upload stops at 2 MiB
// of data URI, so this only guards against an object written some other way.
const maxStoredBytes = 2 << 20

// Store is the bucket the profile photos live in.
type Store interface {
	// Put writes key whole. An object becomes visible when it is complete.
	Put(ctx context.Context, key, contentType string, data []byte) error
	// Get reads key. A missing object is ErrNotFound.
	Get(ctx context.Context, key string) ([]byte, error)
	// Delete removes key. A missing object is not an error.
	Delete(ctx context.Context, key string) error
}

// ErrNotFound is the error of a Store for an object that is not there.
var ErrNotFound = errors.New("photos: no such object")

type gcs struct{ *gcsbucket.Bucket }

// FromEnv is the Store over the PHOTO_BUCKET bucket, or nil when it is unset.
// With a nil Store uploaded photos stay in the database. There is no fallback to
// another bucket: the others hold private files.
func FromEnv(getenv func(string) string) Store {
	name := getenv("PHOTO_BUCKET")
	if name == "" {
		return nil
	}
	return &gcs{gcsbucket.New(name)}
}

func (g *gcs) Put(ctx context.Context, key, contentType string, data []byte) error {
	bucket, err := g.Handle(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := bucket.Object(key).NewWriter(ctx)
	w.ContentType = contentType
	// One request, no resumable session.
	w.ChunkSize = 0
	if _, err := w.Write(data); err != nil {
		cancel()
		_ = w.Close()
		return err
	}
	return w.Close()
}

func (g *gcs) Get(ctx context.Context, key string) ([]byte, error) {
	bucket, err := g.Handle(ctx)
	if err != nil {
		return nil, err
	}
	r, err := bucket.Object(key).NewReader(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(io.LimitReader(r, maxStoredBytes+1))
	if err == nil && len(data) > maxStoredBytes {
		err = fmt.Errorf("photos: an object is larger than %d bytes", maxStoredBytes)
	}
	return data, err
}
