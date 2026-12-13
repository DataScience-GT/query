package resumefiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"cloud.google.com/go/storage"
)

// maxStoredBytes bounds what one read holds in memory. Uploads stop at
// MaxResumeBytes, so this only guards against an object written some other way.
const maxStoredBytes = 16 << 20

// Store is the bucket the resume PDFs live in.
type Store interface {
	// Put writes key whole. An object becomes visible when it is complete.
	Put(ctx context.Context, key string, pdf []byte) error
	// Get reads key. A missing object is ErrNotFound.
	Get(ctx context.Context, key string) ([]byte, error)
	// Delete removes key. A missing object is not an error.
	Delete(ctx context.Context, key string) error
}

// ErrNotFound is the error of a Store for an object that is not there.
var ErrNotFound = errors.New("resumefiles: no such object")

// gcs is a Store over a Cloud Storage bucket. Its client is made on first use, so
// a server without credentials still starts.
type gcs struct {
	name   string
	mu     sync.Mutex
	bucket *storage.BucketHandle
}

// NewGCS is the Store over the Cloud Storage bucket name, with the credentials of
// the environment.
func NewGCS(name string) Store { return &gcs{name: name} }

func (g *gcs) handle(ctx context.Context) (*storage.BucketHandle, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bucket == nil {
		client, err := storage.NewClient(ctx)
		if err != nil {
			return nil, err
		}
		g.bucket = client.Bucket(g.name)
	}
	return g.bucket, nil
}

func (g *gcs) Put(ctx context.Context, key string, pdf []byte) error {
	bucket, err := g.handle(ctx)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := bucket.Object(key).NewWriter(ctx)
	w.ContentType = "application/pdf"
	w.ChunkSize = 0
	if _, err := io.Copy(w, bytes.NewReader(pdf)); err != nil {
		cancel()
		_ = w.Close()
		return err
	}
	return w.Close()
}

func (g *gcs) Get(ctx context.Context, key string) ([]byte, error) {
	bucket, err := g.handle(ctx)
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
	pdf, err := io.ReadAll(io.LimitReader(r, maxStoredBytes+1))
	if err == nil && len(pdf) > maxStoredBytes {
		err = fmt.Errorf("resumefiles: %s is larger than %d bytes", key, maxStoredBytes)
	}
	return pdf, err
}

func (g *gcs) Delete(ctx context.Context, key string) error {
	bucket, err := g.handle(ctx)
	if err != nil {
		return err
	}
	err = bucket.Object(key).Delete(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil
	}
	return err
}
