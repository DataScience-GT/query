package photos_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/photos"
	"github.com/DataScience-GT/query/apps/api/internal/photos/photostest"
)

// The smallest bytes that read as each type.
var (
	jpeg = []byte("\xff\xd8\xff\xe0 jpeg")
	png  = []byte("\x89PNG\r\n\x1a\n png")
	webp = []byte("RIFF\x00\x00\x00\x00WEBPVP8 webp")
)

func save(t *testing.T, store *photostest.Store, userID string, data []byte) string {
	t.Helper()
	link, err := photos.Save(t.Context(), store, userID, data)
	if err != nil {
		t.Fatal(err)
	}
	return link
}

func serve(t *testing.T, store photos.Store, name string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	photos.Serve(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/files/photo/x", nil), store, name)
	return rec
}

func TestServeSendsASavedPhotoUnderItsOwnType(t *testing.T) {
	t.Parallel()
	store := &photostest.Store{}
	for contentType, data := range map[string][]byte{"image/jpeg": jpeg, "image/png": png, "image/webp": webp} {
		name, ok := strings.CutPrefix(save(t, store, "u1", data), photos.Path)
		if !ok {
			t.Fatalf("%s: the link does not start with %s", contentType, photos.Path)
		}
		rec := serve(t, store, name)
		if rec.Code != 200 || rec.Body.String() != string(data) {
			t.Errorf("%s: got %d %q", contentType, rec.Code, rec.Body)
		}
		for header, want := range map[string]string{
			"Content-Type":           contentType,
			"X-Content-Type-Options": "nosniff",
			"Cache-Control":          "private, max-age=31536000, immutable",
		} {
			if got := rec.Header().Get(header); got != want {
				t.Errorf("%s: %s is %q, want %q", contentType, header, got, want)
			}
		}
	}
}

func TestSaveMakesANewUnguessableNameEveryTime(t *testing.T) {
	t.Parallel()
	store := &photostest.Store{}
	first, second := save(t, store, "u1", png), save(t, store, "u1", png)
	if first == second {
		t.Errorf("both saves are %s", first)
	}
	// bb82030dbc2bcaba is `printf %s u1 | sha256sum | cut -c1-16`, which the
	// data retention page has an operator run to remove a deleted user's photos.
	for _, key := range store.Keys() {
		if !strings.HasPrefix(key, "photos/bb82030dbc2bcaba-") {
			t.Errorf("stored under %s", key)
		}
	}
}

func TestSaveRefusesWhatIsNotAPicture(t *testing.T) {
	t.Parallel()
	store := &photostest.Store{}
	for name, data := range map[string][]byte{
		"a gif": []byte("GIF89a"), "a pdf": []byte("%PDF-1.7"), "html": []byte("<html><script>"), "nothing": nil,
	} {
		if link, err := photos.Save(t.Context(), store, "u1", data); !errors.Is(err, photos.ErrNotImage) {
			t.Errorf("%s: got %q, %v", name, link, err)
		}
	}
	if keys := store.Keys(); len(keys) != 0 {
		t.Errorf("stored %v", keys)
	}
}

func TestServeReadsNothingForANameItNeverGives(t *testing.T) {
	t.Parallel()
	store := &photostest.Store{}
	name := strings.TrimPrefix(save(t, store, "u1", png), photos.Path)
	store.Add("resumes/u1.pdf", []byte("a resume"))
	stem := strings.TrimSuffix(name, ".png")
	for _, bad := range []string{
		"", ".", "..", "u1.pdf", "resumes/u1.pdf", "../resumes/u1.pdf", "..%2Fresumes%2Fu1.pdf",
		"photos/" + name, name + "/", name + ".pdf", "x" + name, strings.ToLower(name),
		stem, stem + ".svg", stem + ".gif", stem + ".pdf", name + "%00",
	} {
		if rec := serve(t, store, bad); rec.Code != 404 {
			t.Errorf("%q: got %d", bad, rec.Code)
		}
	}
	if n := store.Gets(); n != 0 {
		t.Errorf("the bucket was read %d times", n)
	}
}

func TestServeWithoutAPhotoOrABucket(t *testing.T) {
	t.Parallel()
	const name = "bb82030dbc2bcaba-ABCDEFGHIJKLMNOPQRSTUVWXYZ.png"
	if rec := serve(t, &photostest.Store{}, name); rec.Code != 404 {
		t.Errorf("a missing photo: got %d", rec.Code)
	}
	if rec := serve(t, nil, name); rec.Code != 503 {
		t.Errorf("no bucket: got %d", rec.Code)
	}
}

func TestReleaseDeletesOnlyTheUsersOwnReplacedPhoto(t *testing.T) {
	t.Parallel()
	store := &photostest.Store{}
	mine, theirs := save(t, store, "u1", png), save(t, store, "u2", png)
	store.Add("resumes/u1.pdf", []byte("a resume"))
	before := store.Keys()

	for name, old := range map[string]*string{
		"no image":             nil,
		"a data URI":           new("data:image/png;base64,AAAA"),
		"a provider's URL":     new("https://lh3.googleusercontent.com/a/x"),
		"somebody else's":      &theirs,
		"a path out":           new(photos.Path + "../resumes/u1.pdf"),
		"an absolute link":     new("https://datasciencegt.org" + mine),
		"the one still in use": &mine,
	} {
		photos.Release(t.Context(), store, "u1", old, mine)
		if got := store.Keys(); !slices.Equal(got, before) {
			t.Fatalf("%s: objects are now %v", name, got)
		}
	}

	photos.Release(t.Context(), store, "u1", &mine, "https://example.com/new.png")
	want := []string{"photos/" + strings.TrimPrefix(theirs, photos.Path), "resumes/u1.pdf"}
	if got := store.Keys(); !slices.Equal(got, want) {
		t.Errorf("after replacing: %v, want %v", got, want)
	}
	// No bucket is no reason to fail.
	photos.Release(t.Context(), nil, "u2", &theirs, "")
}

func TestReleaseStillDeletesWhenTheRequestIsGone(t *testing.T) {
	t.Parallel()
	store := &photostest.Store{}
	old := save(t, store, "u1", png)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	photos.Release(ctx, store, "u1", &old, "")
	if got := store.Keys(); len(got) != 0 {
		t.Errorf("objects are still %v", got)
	}
}

func TestReleaseTriesAFailedDeleteAgain(t *testing.T) {
	t.Parallel()
	store := &photostest.Store{}
	old := save(t, store, "u1", png)
	store.DeleteFails = 2

	photos.Release(t.Context(), store, "u1", &old, "")
	if got := store.Keys(); len(got) != 0 {
		t.Errorf("objects are still %v", got)
	}
}
