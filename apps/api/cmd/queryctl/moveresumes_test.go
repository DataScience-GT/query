package main

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles/resumefilestest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const rowPDF = "data:application/pdf;base64,JVBERi0xLjQK"

// applications makes n applications with a resume in the row, by applicants
// named private-1 and up.
func applications(t *testing.T, pool *pgxpool.Pool, n int) {
	t.Helper()
	for _, sql := range []string{
		`INSERT INTO "user" (id, email) VALUES ('lead', 'lead@example.test')`,
		`INSERT INTO initiative (leader_user_id, title) VALUES ('lead', 'Sensor Net')`,
	} {
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO "user" (id, email)
		SELECT 'private-' || n, 'private-' || n || '@example.test' FROM generate_series(1, $1::int) AS n`, n); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO initiative_application (initiative_id, user_id, resume_file_name, resume_data)
		SELECT i.id, 'private-' || n, 'private.pdf', $2 FROM initiative i, generate_series(1, $1::int) AS n`, n, rowPDF); err != nil {
		t.Fatal(err)
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, where string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM initiative_application WHERE `+where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMoveResumesChecksItsArguments(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("RESUME_BUCKET", "")
	for args, want := range map[string]string{
		"extra":   "usage: queryctl move-project-resumes",
		"--force": "usage: queryctl move-project-resumes",
		"":        "DATABASE_URL is not set",
	} {
		err := run(t.Context(), append([]string{"move-project-resumes"}, strings.Fields(args)...), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", args, err, want)
		}
	}
	t.Setenv("DATABASE_URL", "postgres://nobody@localhost:1/none")
	if err := run(t.Context(), []string{"move-project-resumes", "--apply"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "RESUME_BUCKET is not set") {
		t.Errorf("--apply with no bucket: %v", err)
	}
}

func TestMoveResumesOnlyCountsWithoutApply(t *testing.T) {
	pool, dbURL := testdb.New(t)
	applications(t, pool, 2)
	t.Setenv("DATABASE_URL", dbURL)
	t.Setenv("RESUME_BUCKET", "")
	var out bytes.Buffer
	if err := run(t.Context(), []string{"move-project-resumes"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "2 resumes (80 bytes)") || !strings.Contains(got, "nothing was changed") || strings.Contains(got, "private") {
		t.Errorf("output: %s", got)
	}
	if n := countRows(t, pool, "resume_data IS NOT NULL AND resume_key IS NULL"); n != 2 {
		t.Errorf("%d rows untouched", n)
	}
}

func TestMoveResumesTakesEveryBatchAndASecondRunNothing(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	applications(t, pool, 2*moveBatch+3)
	// One that is no PDF stays where it is, and does not stop the run.
	if _, err := pool.Exec(t.Context(), `UPDATE initiative_application SET resume_data = 'data:application/pdf;base64,SGVsbG8=' WHERE user_id = 'private-1'`); err != nil {
		t.Fatal(err)
	}
	files := &resumefilestest.Store{}
	var out bytes.Buffer
	if err := moveResumes(t.Context(), dbq.New(pool), files, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "moved 22,") || !strings.Contains(got, "left in the database 1") || strings.Contains(got, "private") {
		t.Errorf("output: %s", got)
	}
	rows, err := pool.Query(t.Context(), `SELECT resume_key FROM initiative_application WHERE resume_data IS NULL AND resume_file_name = 'private.pdf' ORDER BY resume_key COLLATE "C"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	if !slices.Equal(keys, files.Keys()) {
		t.Errorf("rows point at %q, bucket holds %q", keys, files.Keys())
	}
	if pdf, err := files.Get(t.Context(), keys[0]); err != nil || string(pdf) != "%PDF-1.4\n" {
		t.Errorf("object %q, %v", pdf, err)
	}

	out.Reset()
	if err := moveResumes(t.Context(), dbq.New(pool), files, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "moved 0,") || len(files.Keys()) != 22 {
		t.Errorf("second run: %s, %d objects", out.String(), len(files.Keys()))
	}
}

// Old code writes data beside a key, so the data is the newer resume.
func TestMoveResumesReplacesTheObjectOfARowWithBoth(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	applications(t, pool, 1)
	const older = "project-resumes/older.pdf"
	files := &resumefilestest.Store{}
	if err := files.Put(t.Context(), older, []byte("%PDF-older")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE initiative_application SET resume_key = $1`, older); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := moveResumes(t.Context(), dbq.New(pool), files, &out); err != nil {
		t.Fatal(err)
	}
	var data, key *string
	if err := pool.QueryRow(t.Context(), `SELECT resume_data, resume_key FROM initiative_application`).Scan(&data, &key); err != nil {
		t.Fatal(err)
	}
	if data != nil || key == nil || *key == older || !slices.Equal(files.Keys(), []string{*key}) {
		t.Fatalf("row %v %v, objects %q", data, key, files.Keys())
	}
	if pdf, err := files.Get(t.Context(), *key); err != nil || string(pdf) != "%PDF-1.4\n" {
		t.Errorf("object %q, %v", pdf, err)
	}
}

// changing runs onPut after each upload, as a request landing between the upload
// and the update would.
type changing struct {
	*resumefilestest.Store
	onPut func()
}

func (c changing) Put(ctx context.Context, key string, pdf []byte) error {
	err := c.Store.Put(ctx, key, pdf)
	c.onPut()
	return err
}

func TestMoveResumesLeavesAResumeChangedMeanwhile(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	applications(t, pool, 1)
	const newer = "data:application/pdf;base64,JVBERi0xLjcK"
	store := &resumefilestest.Store{}
	files := changing{store, func() {
		if _, err := pool.Exec(t.Context(), `UPDATE initiative_application SET resume_data = $1`, newer); err != nil {
			t.Error(err)
		}
	}}
	var out bytes.Buffer
	if err := moveResumes(t.Context(), dbq.New(pool), files, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "moved 0, changed meanwhile 1") || len(store.Keys()) != 0 {
		t.Errorf("output: %s, objects %q", out.String(), store.Keys())
	}
	var data string
	var key *string
	if err := pool.QueryRow(t.Context(), `SELECT resume_data, resume_key FROM initiative_application`).Scan(&data, &key); err != nil || data != newer || key != nil {
		t.Errorf("row %q %v, %v", data, key, err)
	}
}
