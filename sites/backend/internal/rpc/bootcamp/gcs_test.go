// ports: none, new in the Go backend (the TypeScript route ran against the real bucket and was never tested against one)
package bootcamp_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/rpc/bootcamp"
)

// cloudStorage is the part of the Cloud Storage API that the Store uses: a
// multipart upload, a download and a delete, over a bucket in memory.
type cloudStorage struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (c *cloudStorage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	notFound := func() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":404,"message":"No such object"}}`)
	}
	switch {
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/upload/storage/v1/b/bucket/o"):
		_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		parts := multipart.NewReader(r.Body, params["boundary"])
		var name string
		var data []byte
		var readErr error
		for {
			part, err := parts.NextPart()
			if err != nil {
				readErr = err
				break
			}
			body, err := io.ReadAll(part)
			if err != nil {
				readErr = err
				break
			}
			if strings.Contains(part.Header.Get("Content-Type"), "json") {
				var meta struct{ Name, ContentType string }
				_ = json.Unmarshal(body, &meta)
				name = meta.Name
				continue
			}
			data = body
		}
		// An upload cut off before its closing boundary is not an object.
		if !errors.Is(readErr, io.EOF) {
			http.Error(w, "incomplete upload: "+readErr.Error(), http.StatusBadRequest)
			return
		}
		c.objects[name] = data
		w.Header().Set("Content-Type", "application/json")
		// The client checks the CRC32C it computed against the one the server reports.
		sum := crc32.Checksum(data, crc32.MakeTable(crc32.Castagnoli))
		_ = json.NewEncoder(w).Encode(map[string]string{
			"name": name, "bucket": "bucket", "crc32c": base64.StdEncoding.EncodeToString(binary.BigEndian.AppendUint32(nil, sum)),
		})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/bucket/"):
		data, ok := c.objects[strings.TrimPrefix(r.URL.Path, "/bucket/")]
		if !ok {
			notFound()
			return
		}
		_, _ = w.Write(data)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/storage/v1/b/bucket/o/"):
		name := strings.TrimPrefix(r.URL.EscapedPath(), "/storage/v1/b/bucket/o/")
		name = strings.ReplaceAll(name, "%2F", "/")
		if _, ok := c.objects[name]; !ok {
			notFound()
			return
		}
		delete(c.objects, name)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "unexpected "+r.Method+" "+r.URL.String(), http.StatusNotImplemented)
	}
}

// The Cloud Storage Store streams an upload, reads it back, and treats a missing
// object as ErrNotFound on the way out and as nothing on the way in.
func TestGCSStore(t *testing.T) {
	cloud := &cloudStorage{objects: map[string][]byte{}}
	srv := httptest.NewServer(cloud)
	t.Cleanup(srv.Close)
	// The client reads this itself and then needs no credentials.
	t.Setenv("STORAGE_EMULATOR_HOST", strings.TrimPrefix(srv.URL, "http://"))
	store := bootcamp.NewGCS("bucket")
	const key = "bootcamp/44444444-4444-4444-8444-444444444444/materials.zip"

	if err := store.Put(t.Context(), key, strings.NewReader(zipHead+"contents")); err != nil {
		t.Fatalf("put: %v", err)
	}
	object, err := store.Get(t.Context(), key)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, _ := io.ReadAll(object)
	_ = object.Close()
	if string(body) != zipHead+"contents" {
		t.Errorf("read back %q", body)
	}

	// An upload whose body fails midway leaves the previous object as it was.
	boom := errors.New("client went away")
	if err := store.Put(t.Context(), key, io.MultiReader(strings.NewReader(zipHead+"half"), failingReader{boom})); !errors.Is(err, boom) {
		t.Errorf("put of a failing body: %v", err)
	}
	if got := string(cloud.objects[key]); got != zipHead+"contents" {
		t.Errorf("the previous object became %q", got)
	}

	if _, err := store.Get(t.Context(), "bootcamp/nothing/materials.zip"); !errors.Is(err, bootcamp.ErrNotFound) {
		t.Errorf("get of a missing object: %v", err)
	}
	if err := store.Delete(t.Context(), key); err != nil {
		t.Errorf("delete: %v", err)
	}
	if err := store.Delete(t.Context(), key); err != nil {
		t.Errorf("delete of a missing object: %v", err)
	}
	if len(cloud.objects) != 0 {
		t.Errorf("objects left: %d", len(cloud.objects))
	}
}
