package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

func TestMovePhotosNeedsADatabaseAndABucketToApply(t *testing.T) {
	t.Setenv("PHOTO_BUCKET", "")
	t.Setenv("DATABASE_URL", "")
	for _, args := range [][]string{{"move-photos", "extra"}, {"move-photos", "--delete"}} {
		if err := run(t.Context(), args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage: queryctl move-photos") {
			t.Errorf("run(%q) = %v, want a usage error", args, err)
		}
	}
	if err := run(t.Context(), []string{"move-photos"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "DATABASE_URL is not set") {
		t.Errorf("with no DATABASE_URL = %v, want it named", err)
	}
	t.Setenv("DATABASE_URL", "postgres://localhost/query")
	if err := run(t.Context(), []string{"move-photos", "--apply"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "PHOTO_BUCKET is not set") {
		t.Errorf("--apply with no PHOTO_BUCKET = %v, want it named", err)
	}
}

func TestMovePhotosCountsWithoutChangingUnlessToldTo(t *testing.T) {
	pool, dbURL := testdb.New(t)
	t.Setenv("DATABASE_URL", dbURL)
	t.Setenv("PHOTO_BUCKET", "")
	const inline = "data:image/png;base64,iVBORw0KGgo="
	if _, err := pool.Exec(t.Context(), `INSERT INTO "user" (id, email, name, image) VALUES ('secret-id', 'private@example.test', 'Private Name', $1)`, inline); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{"move-photos"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{": 1 (", "nothing was changed", "--apply"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output has no %q: %s", want, out.String())
		}
	}
	for _, private := range []string{"secret-id", "private@example.test", "Private Name", "iVBOR"} {
		if strings.Contains(out.String(), private) {
			t.Errorf("output shows %q", private)
		}
	}
	var image string
	if err := pool.QueryRow(t.Context(), `SELECT image FROM "user" WHERE id = 'secret-id'`).Scan(&image); err != nil || image != inline {
		t.Errorf("image %q after a dry run, %v", image, err)
	}
}
