package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/photos"
	"github.com/DataScience-GT/query/apps/api/internal/photos/photostest"
)

// No pool is mounted here, so serving a photo cannot touch the database.
func TestPhotoRouteServesFromTheBucketAlone(t *testing.T) {
	store := &photostest.Store{}
	link, err := photos.Save(t.Context(), store, "u1", []byte("\x89PNG\r\n\x1a\n png"))
	if err != nil {
		t.Fatal(err)
	}
	store.Add("resumes/u1.pdf", []byte("a resume"))
	name := strings.TrimPrefix(link, photos.Path)
	engine := newEngine(nil)
	mountPhotos(engine, store)
	for path, status := range map[string]int{
		"/files/photo/" + name:                   200,
		"/files/photo/resumes%2Fu1.pdf":          404,
		"/files/photo/..%2Fresumes%2Fu1.pdf":     404,
		"/files/photo/u1.pdf":                    404,
		"/files/photo/" + name + "/../../resume": 404,
	} {
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		if rec.Code != status {
			t.Errorf("%s: got %d, want %d", path, rec.Code, status)
		}
	}
}
