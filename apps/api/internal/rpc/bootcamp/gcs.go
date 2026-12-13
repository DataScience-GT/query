package bootcamp

import (
	"context"
	"errors"
	"io"
	"sync"

	"cloud.google.com/go/storage"
)

// Store is the bucket the workshop ZIPs live in.
type Store interface {
	// Put writes body to key. A body that fails midway leaves no object, and
	// leaves the previous one in place: an object becomes visible when it is whole.
	Put(ctx context.Context, key string, body io.Reader) error
	// Get opens key. A missing object is ErrNotFound.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Delete removes key. A missing object is not an error.
	Delete(ctx context.Context, key string) error
}

// ErrNotFound is the error of a Store for an object that is not there.
var ErrNotFound = errors.New("bootcamp: no such object")

// gcs is a Store over a Cloud Storage bucket. Its client is made on first use,
// so a server without credentials still starts and a route that never reaches the
// bucket never needs them.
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

func (g *gcs) Put(ctx context.Context, key string, body io.Reader) error {
	// The whole body is read before a byte is sent, so a body that fails midway
	// (a client that hangs up, a ZIP that zipBody refuses) never becomes an
	// object. Streaming it and cancelling on failure still let the request finish
	// with the half that was sent.
	// shortcut: holds up to maxZipBytes (20 MB, zipBody's cap) per upload in
	// memory, fine for staff uploads; stream to a temporary object and copy it
	// into place if uploads grow.
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	bucket, err := g.handle(ctx)
	if err != nil {
		return err
	}
	w := bucket.Object(key).NewWriter(ctx)
	w.ContentType = "application/zip"
	// One request, no resumable session.
	w.ChunkSize = 0
	if _, err := w.Write(data); err != nil {
		_ = w.Close()
		return err
	}
	return w.Close()
}

func (g *gcs) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	bucket, err := g.handle(ctx)
	if err != nil {
		return nil, err
	}
	r, err := bucket.Object(key).NewReader(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil, ErrNotFound
	}
	return r, err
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
