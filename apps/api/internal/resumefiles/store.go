package resumefiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"cloud.google.com/go/storage"

	"github.com/DataScience-GT/query/apps/api/internal/gcsbucket"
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

// gcs is a Store over a Cloud Storage bucket.
type gcs struct{ *gcsbucket.Bucket }

// NewGCS is the Store over the Cloud Storage bucket name, with the credentials of
// the environment.
func NewGCS(name string) Store { return &gcs{gcsbucket.New(name)} }

func (g *gcs) Put(ctx context.Context, key string, pdf []byte) error {
	bucket, err := g.Handle(ctx)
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
	pdf, err := io.ReadAll(io.LimitReader(r, maxStoredBytes+1))
	if err == nil && len(pdf) > maxStoredBytes {
		err = fmt.Errorf("resumefiles: %s is larger than %d bytes", key, maxStoredBytes)
	}
	return pdf, err
}
