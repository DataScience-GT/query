// Package gcsbucket is a Cloud Storage bucket whose client is made on first use,
// so a server without credentials still starts and a route that never reaches
// the bucket never needs them.
package gcsbucket

import (
	"context"
	"errors"
	"sync"

	"cloud.google.com/go/storage"
)

// Bucket is the Cloud Storage bucket a Store reads and writes.
type Bucket struct {
	name   string
	mu     sync.Mutex
	bucket *storage.BucketHandle
}

// New is the Bucket over the Cloud Storage bucket name, with the credentials of
// the environment.
func New(name string) *Bucket { return &Bucket{name: name} }

// Handle is the bucket, opening the client on the first call.
func (b *Bucket) Handle(ctx context.Context) (*storage.BucketHandle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.bucket == nil {
		client, err := storage.NewClient(ctx)
		if err != nil {
			return nil, err
		}
		b.bucket = client.Bucket(b.name)
	}
	return b.bucket, nil
}

// Delete removes key. A missing object is not an error.
func (b *Bucket) Delete(ctx context.Context, key string) error {
	bucket, err := b.Handle(ctx)
	if err != nil {
		return err
	}
	err = bucket.Object(key).Delete(ctx)
	if errors.Is(err, storage.ErrObjectNotExist) {
		return nil
	}
	return err
}
