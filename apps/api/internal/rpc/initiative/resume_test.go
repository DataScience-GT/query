package initiative_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// otherURI is a second resume, to tell a replacement from the first.
const otherURI = "data:application/pdf;base64,JVBERi0xLjcK"

const msgNoUpload = "Resume uploads are unavailable right now. Try again later."

func cv(uri string) *queryv1.InitiativeServiceResume {
	return &queryv1.InitiativeServiceResume{FileName: "cv.pdf", DataUrl: uri}
}

func pdfOf(t *testing.T, uri string) string {
	t.Helper()
	_, payload, _ := strings.Cut(uri, ",")
	pdf, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(pdf)
}

// applying is a rig with a member m who can apply to a project of lead's.
func applying(t *testing.T) (*rig, string) {
	t.Helper()
	r := newRig(t)
	r.users(t, "lead", "other", "m")
	r.leader(t, "lead")
	r.leader(t, "other")
	r.member(t, "m", time.Now().Add(30*day))
	return r, r.initiative(t, "lead", "open", 3)
}

// row is where the resume of m's application is.
func (r *rig) row(t *testing.T) (data, key *string) {
	t.Helper()
	r.scan(t, `SELECT resume_data, resume_key FROM initiative_application WHERE user_id = 'm'`)(&data, &key)
	return data, key
}

func (r *rig) resume(t *testing.T, caller, initiativeID string) (string, error) {
	t.Helper()
	res, err := r.as(caller).ApplicantResume(t.Context(), connect.NewRequest(&queryv1.InitiativeServiceApplicantResumeRequest{InitiativeId: initiativeID, UserId: "m"}))
	if err != nil {
		return "", err
	}
	return res.Msg.DataUrl, nil
}

// object is the one object in the bucket.
func (r *rig) object(t *testing.T) (key, pdf string) {
	t.Helper()
	keys := r.files.Keys()
	if len(keys) != 1 {
		t.Fatalf("objects = %q", keys)
	}
	stored, err := r.files.Get(t.Context(), keys[0])
	if err != nil {
		t.Fatal(err)
	}
	return keys[0], string(stored)
}

func TestApplyingPutsTheResumeInTheBucket(t *testing.T) {
	t.Parallel()
	r, id := applying(t)
	if err := r.join(t, "m", id, "Why me", cv(pdfURI)); err != nil {
		t.Fatal(err)
	}
	object, pdf := r.object(t)
	data, key := r.row(t)
	if data != nil || key == nil || *key != object || pdf != pdfOf(t, pdfURI) {
		t.Errorf("row = %v %v, object %q %q", data, key, object, pdf)
	}
	// The key says nothing of who, and stays out of the resume book's prefix.
	if !strings.HasPrefix(object, "project-resumes/") || strings.Contains(object, "/m.") || strings.Contains(object, "cv") {
		t.Errorf("key = %q", object)
	}

	if got, err := r.resume(t, "lead", id); err != nil || got != pdfURI {
		t.Errorf("leader reads %q, %v", got, err)
	}
	_, err := r.resume(t, "other", id)
	rpctest.Refused(t, "another leader's", err, connect.CodeNotFound, notFoundIn)
	if _, err := r.resume(t, "m", id); err == nil {
		t.Error("the applicant read it as a leader would")
	}
}

func TestAResumeIsReadFromTheRowOrTheBucket(t *testing.T) {
	t.Parallel()
	r, id := applying(t)
	r.apply(t, id, "m", "pending")

	// A key whose object is gone is a resume that is not there.
	r.exec(t, `UPDATE initiative_application SET resume_key = 'project-resumes/gone.pdf'`)
	_, err := r.resume(t, "lead", id)
	rpctest.Refused(t, "gone", err, connect.CodeNotFound, "No resume on this application.")

	// Data beside a key was written by a server on the old code, after the key.
	r.exec(t, `UPDATE initiative_application SET resume_data = $1`, otherURI)
	if got, err := r.resume(t, "lead", id); err != nil || got != otherURI {
		t.Errorf("read %q, %v", got, err)
	}
}

func TestANewResumeReplacesTheObject(t *testing.T) {
	t.Parallel()
	r, id := applying(t)
	apply := func(resume *queryv1.InitiativeServiceResume) {
		t.Helper()
		r.exec(t, `UPDATE initiative_application SET status = 'withdrawn'`)
		if err := r.join(t, "m", id, "Why me", resume); err != nil {
			t.Fatal(err)
		}
	}
	apply(cv(pdfURI))
	first, _ := r.object(t)

	// Left out, the one on file stays.
	apply(nil)
	if kept, _ := r.object(t); kept != first {
		t.Errorf("kept %q, want %q", kept, first)
	}

	apply(cv(otherURI))
	second, pdf := r.object(t)
	if _, key := r.row(t); second == first || pdf != pdfOf(t, otherURI) || key == nil || *key != second {
		t.Errorf("replaced %q with %q %q, row %v", first, second, pdf, key)
	}

	// An old object that will not delete does not fail the application.
	r.files.DeleteErr = errors.New("bucket down")
	apply(cv(pdfURI))
	if _, key := r.row(t); key == nil || *key == second || !slices.Contains(r.files.Keys(), second) {
		t.Errorf("row %v, objects %q", key, r.files.Keys())
	}
}

func TestAnApplicationThatIsRefusedLeavesNoObject(t *testing.T) {
	t.Parallel()
	r, id := applying(t)
	r.users(t, "outsider")
	rpctest.Refused(t, "not a member", r.join(t, "outsider", id, "Why me", cv(pdfURI)),
		connect.CodePermissionDenied, "An active membership is required to join a project.")
	if err := r.join(t, "m", id, "Why me", cv(pdfURI)); err != nil {
		t.Fatal(err)
	}
	first, _ := r.object(t)
	rpctest.Refused(t, "twice", r.join(t, "m", id, "Why me", cv(otherURI)),
		connect.CodeAlreadyExists, "You have already applied to this project.")
	if left, _ := r.object(t); left != first {
		t.Errorf("objects %q, want only %q", left, first)
	}
}

func TestAnUploadThatFailsRecordsNothing(t *testing.T) {
	t.Parallel()
	r, id := applying(t)
	r.files.PutErr = errors.New("bucket down")
	rpctest.Refused(t, "bucket down", r.join(t, "m", id, "Why me", cv(pdfURI)), connect.CodeUnavailable, msgNoUpload)
	if n := r.count(t, `SELECT count(*) FROM initiative_application`); n != 0 {
		t.Errorf("%d applications", n)
	}
}

// Local development and CI have no bucket. Everything but a new resume works.
func TestWithoutABucket(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	r := newRigWith(t, pool, pool, nil)
	r.users(t, "lead", "m")
	r.leader(t, "lead")
	r.member(t, "m", time.Now().Add(30*day))
	id := r.initiative(t, "lead", "open", 3)

	rpctest.Refused(t, "a resume", r.join(t, "m", id, "Why me", cv(pdfURI)), connect.CodeUnavailable, msgNoUpload)
	if err := r.join(t, "m", id, "Why me", nil); err != nil {
		t.Fatal(err)
	}
	r.exec(t, `UPDATE initiative_application SET resume_data = $1`, pdfURI)
	if got, err := r.resume(t, "lead", id); err != nil || got != pdfURI {
		t.Errorf("a resume in the row: %q, %v", got, err)
	}
	r.exec(t, `UPDATE initiative_application SET resume_data = NULL, resume_key = 'project-resumes/x.pdf'`)
	_, err := r.resume(t, "lead", id)
	rpctest.Refused(t, "a resume in a bucket", err, connect.CodeUnavailable, "Resume storage is not configured.")
}

func TestResumeUploadsAreLimited(t *testing.T) {
	t.Parallel()
	r, id := applying(t)
	apply := func(resume *queryv1.InitiativeServiceResume) error {
		t.Helper()
		r.exec(t, `UPDATE initiative_application SET status = 'withdrawn'`)
		return r.join(t, "m", id, "Why me", resume)
	}
	for i := range 10 {
		if err := apply(cv(pdfURI)); err != nil {
			t.Fatalf("upload %d: %v", i+1, err)
		}
	}
	tenth, _ := r.object(t)
	rpctest.Refused(t, "the eleventh", apply(cv(otherURI)), connect.CodeResourceExhausted, "Too many resume uploads. Try again later.")
	if kept, _ := r.object(t); kept != tenth {
		t.Errorf("objects %q, want only %q", kept, tenth)
	}
	// Only uploads are counted.
	if err := apply(nil); err != nil {
		t.Errorf("without a resume: %v", err)
	}
}

// lostCommit commits and then fails, as when the connection drops before the
// answer arrives.
type lostCommit struct{ *pgxpool.Pool }

func (l lostCommit) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := l.Pool.Begin(ctx)
	return lostTx{tx}, err
}

type lostTx struct{ pgx.Tx }

func (l lostTx) Commit(ctx context.Context) error {
	if err := l.Tx.Commit(ctx); err != nil {
		return err
	}
	return errors.New("connection lost")
}

// Not parallel: it takes over the default logger.
func TestAFailedCommitKeepsBothObjectsAndLogsTheirKeys(t *testing.T) {
	first, id := applying(t)
	if err := first.join(t, "m", id, "Why me", cv(pdfURI)); err != nil {
		t.Fatal(err)
	}
	replaced, _ := first.object(t)
	first.exec(t, `UPDATE initiative_application SET status = 'withdrawn'`)

	var logs bytes.Buffer
	was, out, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() {
		slog.SetDefault(was)
		log.SetOutput(out)
		log.SetFlags(flags)
	})

	r := newRigWith(t, first.pool, lostCommit{first.pool}, first.files)
	if err := r.join(t, "m", id, "Why me", cv(otherURI)); err == nil {
		t.Fatal("a failed commit was reported as done")
	}
	_, key := r.row(t)
	if key == nil || *key == replaced {
		t.Fatalf("row points at %v, want the new object", key)
	}
	if keys := first.files.Keys(); len(keys) != 2 || !slices.Contains(keys, replaced) || !slices.Contains(keys, *key) {
		t.Errorf("objects %q, want %q and %q", keys, replaced, *key)
	}
	if got := logs.String(); !strings.Contains(got, "key="+*key) || !strings.Contains(got, "replaced="+replaced) {
		t.Errorf("logs: %s", got)
	}
}

// The upload happens before the transaction, so a transaction that rolls back
// has to take the object with it.
func TestARolledBackApplicationDeletesItsObject(t *testing.T) {
	t.Parallel()
	first, _ := applying(t)
	r := newRigOn(t, first.pool, beforeExec{Pool: first.pool, hook: func(ctx context.Context, tx pgx.Tx, sql string) {
		if strings.HasPrefix(sql, "-- name: InitiativeApplicationInsert") {
			if _, err := tx.Exec(ctx, `INSERT INTO initiative_application (initiative_id, user_id) SELECT id, 'm' FROM initiative`); err != nil {
				t.Error(err)
			}
		}
	}})
	var id string
	r.scan(t, `SELECT id FROM initiative`)(&id)
	rpctest.Refused(t, "lost race", r.join(t, "m", id, "Why me", cv(pdfURI)), connect.CodeAlreadyExists, "You have already applied to this project.")
	if keys := r.files.Keys(); len(keys) != 0 {
		t.Errorf("objects = %q", keys)
	}
}
