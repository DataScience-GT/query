package photos_test

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/photos"
	"github.com/DataScience-GT/query/apps/api/internal/photos/photostest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

func dataURI(kind string, b []byte) string {
	return "data:image/" + kind + ";base64," + base64.StdEncoding.EncodeToString(b)
}

func addUser(t *testing.T, pool *pgxpool.Pool, id string, image *string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO "user" (id, email, image) VALUES ($1, $1 || '@example.test', $2)`, id, image); err != nil {
		t.Fatal(err)
	}
}

func imageOf(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var image *string
	if err := pool.QueryRow(t.Context(), `SELECT image FROM "user" WHERE id = $1`, id).Scan(&image); err != nil {
		t.Fatal(err)
	}
	if image == nil {
		return ""
	}
	return *image
}

func TestMoveTurnsInlinePhotosIntoLinksAndCanRunAgain(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	inline := map[string][]byte{"a": jpeg, "b": png, "c": webp}
	addUser(t, pool, "a", new(dataURI("jpeg", jpeg)))
	addUser(t, pool, "b", new(strings.TrimRight(dataURI("png", png), "=")))
	addUser(t, pool, "c", new(dataURI("webp", webp)))
	broken := dataURI("png", []byte("only text"))
	addUser(t, pool, "broken", &broken)
	addUser(t, pool, "google", new("https://lh3.googleusercontent.com/a/x"))
	addUser(t, pool, "none", nil)
	store := &photostest.Store{}

	// Two rows at a time, so it has to page.
	tally, err := photos.Move(t.Context(), dbq.New(pool), store, 2)
	if err != nil || tally != (photos.Tally{Moved: 3, Unreadable: 1}) {
		t.Fatalf("got %+v, %v", tally, err)
	}
	for id, data := range inline {
		name, ok := strings.CutPrefix(imageOf(t, pool, id), photos.Path)
		if !ok {
			t.Fatalf("%s: image is %q", id, imageOf(t, pool, id))
		}
		if rec := serve(t, store, name); rec.Code != 200 || rec.Body.String() != string(data) {
			t.Errorf("%s: got %d %q", id, rec.Code, rec.Body)
		}
	}
	if imageOf(t, pool, "broken") != broken || imageOf(t, pool, "google") != "https://lh3.googleusercontent.com/a/x" || imageOf(t, pool, "none") != "" {
		t.Error("a row that had nothing to move changed")
	}

	tally, err = photos.Move(t.Context(), dbq.New(pool), store, 2)
	if err != nil || tally != (photos.Tally{Unreadable: 1}) || len(store.Keys()) != 3 {
		t.Errorf("a second run: %+v, %v, %d objects", tally, err, len(store.Keys()))
	}
}

func TestMoveNeverOverwritesANewerPhoto(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	addUser(t, pool, "a", new(dataURI("png", png)))
	newer := "https://example.com/newer.png"
	store := &photostest.Store{}
	store.OnPut = func() {
		if _, err := pool.Exec(t.Context(), `UPDATE "user" SET image = $1 WHERE id = 'a'`, newer); err != nil {
			t.Error(err)
		}
	}

	tally, err := photos.Move(t.Context(), dbq.New(pool), store, 2)
	if err != nil || tally != (photos.Tally{Changed: 1}) {
		t.Fatalf("got %+v, %v", tally, err)
	}
	if got := imageOf(t, pool, "a"); got != newer || len(store.Keys()) != 0 {
		t.Errorf("image %q, objects %v", got, store.Keys())
	}
}

func TestMoveLeavesTheRowWhenTheUploadFails(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	inline := dataURI("png", png)
	addUser(t, pool, "a", &inline)

	boom := errors.New("bucket down")
	tally, err := photos.Move(t.Context(), dbq.New(pool), &photostest.Store{PutErr: boom}, 2)
	if !errors.Is(err, boom) || tally != (photos.Tally{}) || imageOf(t, pool, "a") != inline {
		t.Errorf("got %+v, %v, image changed: %t", tally, err, imageOf(t, pool, "a") != inline)
	}
}

func TestMoveSkipsAPhotoTooLargeToReadBack(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	sized := func(n int) []byte { return append(slices.Clone(jpeg), make([]byte, n-len(jpeg))...) }
	over := dataURI("jpeg", sized(2<<20+1))
	addUser(t, pool, "over", &over)
	addUser(t, pool, "limit", new(dataURI("jpeg", sized(2<<20))))
	store := &photostest.Store{}

	tally, err := photos.Move(t.Context(), dbq.New(pool), store, 2)
	if err != nil || tally != (photos.Tally{Moved: 1, TooLarge: 1}) {
		t.Fatalf("got %+v, %v", tally, err)
	}
	if imageOf(t, pool, "over") != over || len(store.Keys()) != 1 {
		t.Errorf("the large photo moved: objects %v", store.Keys())
	}
}
