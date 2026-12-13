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
	// Put streams body to key. A body that fails midway leaves no object, and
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
	bucket, err := g.handle(ctx)
	if err != nil {
		return err
	}
	// Cancelling the context is how an upload is abandoned, so that a rejected
	// body never becomes an object.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := bucket.Object(key).NewWriter(ctx)
	w.ContentType = "application/zip"
	// One request, no resumable session: the body streams through, and nothing the
	// size of the request is held in memory.
	w.ChunkSize = 0
	if _, err := io.Copy(w, body); err != nil {
		// No Close: it ends the body cleanly, and the request could then finish
		// before the cancel reaches it, saving the half that was sent.
		cancel()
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
