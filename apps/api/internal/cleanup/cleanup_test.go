package cleanup_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/cleanup"
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles/resumefilestest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const (
	day  = 24 * time.Hour
	week = 7 * day
	year = 365 * day
)

// now is fixed, so ages are exact.
var now = time.Date(2027, 1, 10, 15, 0, 0, 0, time.UTC)

// due and inside are a minute past an age and a minute short of it.
func due(age time.Duration) time.Time    { return now.Add(-age - time.Minute) }
func inside(age time.Duration) time.Time { return now.Add(-age + time.Minute) }

type kit struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func newKit(t *testing.T) *kit {
	t.Helper()
	pool, _ := testdb.New(t)
	return &kit{t: t, pool: pool}
}

func (k *kit) exec(sql string, args ...any) {
	k.t.Helper()
	if _, err := k.pool.Exec(context.Background(), sql, args...); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
}

func one[T any](k *kit, sql string, args ...any) T {
	k.t.Helper()
	var v T
	if err := k.pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// left checks the keys a query finds, in any order.
func (k *kit) left(what, sql string, want ...string) {
	k.t.Helper()
	got := one[[]string](k, "SELECT coalesce(array_agg(key), '{}') FROM ("+sql+") AS found(key)")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		k.t.Errorf("%s left: %q, want %q", what, got, want)
	}
}

func (k *kit) user(id string) string {
	k.t.Helper()
	k.exec(`INSERT INTO "user" (id, email) VALUES ($1::text, $1::text || '@example.test') ON CONFLICT (id) DO NOTHING`, id)
	return id
}

func (k *kit) session(token string, expires time.Time) {
	k.t.Helper()
	k.exec(`INSERT INTO session ("sessionToken", "userId", expires) VALUES ($1, $2, $3)`, token, k.user("member"), expires)
}

func (k *kit) code(identifier, token string, expires time.Time) {
	k.t.Helper()
	k.exec(`INSERT INTO "verificationToken" (identifier, token, expires) VALUES ($1, $2, $3)`, identifier, token, expires)
}

func (k *kit) throttle(identifier string, issued, failed time.Time, lockouts int, lockedUntil *time.Time) {
	k.t.Helper()
	k.exec(`INSERT INTO auth_code_throttle (identifier, issue_window_start, failure_window_start, lockouts, locked_until) VALUES ($1, $2, $3, $4, $5)`,
		identifier, issued, failed, lockouts, lockedUntil)
}

func (k *kit) initiative(title string, archived *time.Time) string {
	k.t.Helper()
	return one[string](k, `INSERT INTO initiative (leader_user_id, title, status, archived_at) VALUES ($1, $2, 'open', $3) RETURNING id`,
		k.user("lead"), title, archived)
}

// apply is an application with a resume, made three years ago.
func (k *kit) apply(initiative, user, status string, decided, withdrawn *time.Time) {
	k.t.Helper()
	k.exec(`INSERT INTO initiative_application
		(initiative_id, user_id, status, pitch, resume_file_name, resume_data, resume_uploaded_at, applied_at, decided_at, withdrawn_at)
		VALUES ($1, $2, $3, 'Why me', 'cv.pdf', 'data:application/pdf;base64,JVBERi0=', $4, $4, $5, $6)`,
		initiative, k.user(user), status, now.Add(-3*year), decided, withdrawn)
}

// draft is a draft by user, last saved at saved, of an edition of its own that
// ends at end.
func (k *kit) draft(user, status string, end, saved time.Time) {
	k.t.Helper()
	h := one[string](k, `INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, $2, $3, $4) RETURNING id`,
		"Cleanup "+user, end.Add(-2*day), end, status)
	k.exec(`INSERT INTO hackathon_application_draft (user_id, hackathon_id, data, updated_at) VALUES ($1, $2, '{}', $3)`, k.user(user), h, saved)
}

// seed puts every rule's rows on both sides of its age.
func (k *kit) seed() {
	k.t.Helper()
	k.session("s-due", due(week))
	k.session("s-inside", inside(week))
	k.session("s-live", now.Add(day))

	k.code("old@example.test", "custom:111111", due(week))
	k.code("old@example.test", "link-hash", due(week))
	k.code("inside@example.test", "custom:222222", inside(week))
	k.code("live@example.test", "custom:333333", now.Add(10*time.Minute))

	long, past, ahead := now.Add(-2*year), due(week), now.Add(time.Hour)
	k.throttle("stale@example.test", due(week), due(week), 0, nil)
	k.throttle("issued@example.test", inside(week), long, 0, nil)
	k.throttle("failed@example.test", long, inside(week), 0, nil)
	k.throttle("locked@example.test", long, long, 1, &ahead)
	// The lock is over, but it still doubles the next one.
	k.throttle("locked-before@example.test", long, long, 1, &past)

	decidedDue, decidedInside := due(year), inside(year)
	live := k.initiative("Live", nil)
	k.apply(live, "accepted-due", "accepted", &decidedDue, nil)
	k.apply(live, "rejected-due", "rejected", &decidedDue, nil)
	k.apply(live, "accepted-inside", "accepted", &decidedInside, nil)
	k.apply(live, "withdrawn-due", "withdrawn", nil, &decidedDue)
	k.apply(live, "withdrawn-inside", "withdrawn", nil, &decidedInside)
	k.apply(live, "withdrawn-undated", "withdrawn", nil, nil)
	k.apply(live, "pending", "pending", nil, nil)
	// A date left over from a decision says nothing about one that is pending.
	k.apply(live, "pending-dated", "pending", &long, &long)
	k.apply(k.initiative("Archived long ago", &decidedDue), "archived-due", "pending", nil, nil)
	k.apply(k.initiative("Archived lately", &decidedInside), "archived-inside", "pending", nil, nil)

	k.draft("draft-due", "completed", due(year), due(year))
	k.draft("draft-inside", "completed", inside(year), long)
	// An edition reopened with its old dates still takes drafts.
	k.draft("draft-saved-lately", "open", long, inside(year))
	k.draft("draft-running", "in_progress", now.Add(day), long)
	k.draft("draft-future", "open", now.Add(90*day), long)
}

var (
	seeded = map[string]int64{"sessions": 1, "codes": 2, "throttles": 1, "resumes": 4, "drafts": 1}
	none   = map[string]int64{"sessions": 0, "codes": 0, "throttles": 0, "resumes": 0, "drafts": 0}
)

func (k *kit) keptWhatIsStillUsed() {
	k.t.Helper()
	k.left("sessions", `SELECT "sessionToken" FROM session`, "s-inside", "s-live")
	k.left("codes", `SELECT identifier FROM "verificationToken"`, "inside@example.test", "live@example.test")
	k.left("throttles", `SELECT identifier FROM auth_code_throttle`,
		"issued@example.test", "failed@example.test", "locked@example.test", "locked-before@example.test")
	resumes := []string{"accepted-inside", "withdrawn-inside", "withdrawn-undated", "pending", "pending-dated", "archived-inside"}
	k.left("whole resumes", `SELECT user_id FROM initiative_application
		WHERE resume_data IS NOT NULL AND resume_file_name IS NOT NULL AND resume_uploaded_at IS NOT NULL`, resumes...)
	k.left("parts of resumes", `SELECT user_id FROM initiative_application
		WHERE resume_data IS NOT NULL OR resume_file_name IS NOT NULL OR resume_uploaded_at IS NOT NULL`, resumes...)
	k.left("drafts", `SELECT user_id FROM hackathon_application_draft`, "draft-inside", "draft-saved-lately", "draft-running", "draft-future")
}

func TestEachRuleRemovesOnlyWhatIsPastItsAgeAndASecondRunNothing(t *testing.T) {
	k := newKit(t)
	k.seed()
	users := one[int](k, `SELECT count(*) FROM "user"`)

	// The preview comes first: had it removed anything, the run would count less.
	if got, err := cleanup.Preview(t.Context(), k.pool, now); err != nil || !maps.Equal(got, seeded) {
		t.Errorf("preview %v %v, want %v", got, err, seeded)
	}
	if got := cleanup.Run(t.Context(), k.pool, nil, now); !maps.Equal(got, seeded) {
		t.Errorf("removed %v, want %v", got, seeded)
	}
	k.keptWhatIsStillUsed()
	// A cleared resume leaves its application as it was, and no rule takes more.
	if n := one[int](k, `SELECT count(*) FROM initiative_application WHERE pitch = 'Why me'`); n != 10 {
		t.Errorf("%d applications, want 10", n)
	}
	if n := one[int](k, `SELECT count(*) FROM hackathon`); n != 5 {
		t.Errorf("%d hackathons, want 5", n)
	}
	if n := one[int](k, `SELECT count(*) FROM "user"`); n != users {
		t.Errorf("%d users, want %d", n, users)
	}

	if got := cleanup.Run(t.Context(), k.pool, nil, now); !maps.Equal(got, none) {
		t.Errorf("a second run removed %v", got)
	}
	k.keptWhatIsStillUsed()
}

func TestARunTakesManyBatchesAndLeavesWhatIsPastItsLimitForTheNext(t *testing.T) {
	k := newKit(t)
	// 20 batches of 500 is the most one run takes of a rule.
	k.exec(`INSERT INTO session ("sessionToken", "userId", expires) SELECT 'old-' || n, $1::text, $2::timestamptz FROM generate_series(1, 10007) AS n`,
		k.user("member"), due(week))
	k.session("s-live", now.Add(day))
	// Resumes go ten at a time.
	initiative := k.initiative("Big", nil)
	k.exec(`INSERT INTO "user" (id, email) SELECT 'a-' || n, 'a-' || n || '@example.test' FROM generate_series(1, 120) AS n`)
	k.exec(`INSERT INTO initiative_application (initiative_id, user_id, status, resume_data, decided_at)
		SELECT $1::uuid, 'a-' || n, 'rejected', 'data:application/pdf;base64,JVBERi0=', $2::timestamptz FROM generate_series(1, 120) AS n`,
		initiative, due(year))

	if got := cleanup.Run(t.Context(), k.pool, nil, now); got["sessions"] != 10000 || got["resumes"] != 120 {
		t.Errorf("first run %v", got)
	}
	if got := cleanup.Run(t.Context(), k.pool, nil, now); got["sessions"] != 7 || got["resumes"] != 0 {
		t.Errorf("second run %v", got)
	}
	k.left("sessions", `SELECT "sessionToken" FROM session`, "s-live")
}

func TestARuleThatFailsDoesNotStopTheOthers(t *testing.T) {
	k := newKit(t)
	k.seed()
	// Sessions are the first rule, so everything else runs after its failure.
	k.exec(`ALTER TABLE session RENAME TO session_moved`)

	want := maps.Clone(seeded)
	want["sessions"] = 0
	if got := cleanup.Run(t.Context(), k.pool, nil, now); !maps.Equal(got, want) {
		t.Errorf("removed %v, want %v", got, want)
	}
	if _, err := cleanup.Preview(t.Context(), k.pool, now); err == nil {
		t.Error("a preview that could not count a rule reported none due")
	}
}

// A member applying again holds the row. The run neither waits for them nor
// takes the resume of what may now be a pending application.
func TestARunLeavesARowSomebodyIsChangingForTheNext(t *testing.T) {
	k := newKit(t)
	decided := due(year)
	initiative := k.initiative("Live", nil)
	k.apply(initiative, "again", "rejected", &decided, nil)
	k.apply(initiative, "other", "rejected", &decided, nil)

	tx, err := k.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `UPDATE initiative_application SET status = 'pending', decided_at = NULL WHERE user_id = 'again'`); err != nil {
		t.Fatal(err)
	}
	if got := cleanup.Run(t.Context(), k.pool, nil, now); got["resumes"] != 1 {
		t.Errorf("removed %v with one row held, want the other", got)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := cleanup.Run(t.Context(), k.pool, nil, now); got["resumes"] != 0 {
		t.Errorf("removed %v from a pending application", got)
	}
	k.left("resumes", `SELECT user_id FROM initiative_application WHERE resume_data IS NOT NULL`, "again")
}

// keyed puts the resumes of these users in the bucket, as an upload does.
func (k *kit) keyed(files *resumefilestest.Store, users ...string) {
	k.t.Helper()
	for _, user := range users {
		key := "project-resumes/" + user + ".pdf"
		if err := files.Put(context.Background(), key, []byte("%PDF-")); err != nil {
			k.t.Fatal(err)
		}
		k.exec(`UPDATE initiative_application SET resume_key = $2, resume_data = NULL WHERE user_id = $1`, user, key)
	}
}

func TestClearingAResumeDeletesItsObject(t *testing.T) {
	k := newKit(t)
	decided, lately := due(year), inside(year)
	initiative := k.initiative("Live", nil)
	k.apply(initiative, "in-bucket", "rejected", &decided, nil)
	k.apply(initiative, "in-row", "rejected", &decided, nil)
	k.apply(initiative, "inside", "rejected", &lately, nil)
	files := &resumefilestest.Store{}
	k.keyed(files, "in-bucket", "inside")

	if got, err := cleanup.Preview(t.Context(), k.pool, now); err != nil || got["resumes"] != 2 {
		t.Errorf("preview %v %v", got, err)
	}
	if got := cleanup.Run(t.Context(), k.pool, files, now); got["resumes"] != 2 {
		t.Errorf("removed %v", got)
	}
	k.left("keys", `SELECT user_id FROM initiative_application WHERE resume_key IS NOT NULL`, "inside")
	k.left("names", `SELECT user_id FROM initiative_application WHERE resume_file_name IS NOT NULL`, "inside")
	if keys := files.Keys(); !slices.Equal(keys, []string{"project-resumes/inside.pdf"}) {
		t.Errorf("objects %q", keys)
	}
}

// The row goes first, so a bucket that is down leaves an object behind and never
// a row that points at nothing.
func TestAnObjectThatWillNotDeleteDoesNotKeepItsRow(t *testing.T) {
	k := newKit(t)
	decided := due(year)
	k.apply(k.initiative("Live", nil), "stuck", "rejected", &decided, nil)
	files := &resumefilestest.Store{}
	k.keyed(files, "stuck")
	files.DeleteErr = errors.New("bucket down")

	if got := cleanup.Run(t.Context(), k.pool, files, now); got["resumes"] != 1 {
		t.Errorf("removed %v", got)
	}
	k.left("keys", `SELECT user_id FROM initiative_application WHERE resume_key IS NOT NULL`)
	if len(files.Keys()) != 1 {
		t.Errorf("objects %q", files.Keys())
	}
}

// Clearing a row is the last that is heard of its object, so without a bucket to
// delete it from, the row stays.
func TestWithoutABucketAResumeInOneIsLeft(t *testing.T) {
	k := newKit(t)
	decided := due(year)
	initiative := k.initiative("Live", nil)
	k.apply(initiative, "in-bucket", "rejected", &decided, nil)
	k.apply(initiative, "in-row", "rejected", &decided, nil)
	k.keyed(&resumefilestest.Store{}, "in-bucket")

	if got := cleanup.Run(t.Context(), k.pool, nil, now); got["resumes"] != 1 {
		t.Errorf("removed %v", got)
	}
	k.left("keys", `SELECT user_id FROM initiative_application WHERE resume_key IS NOT NULL`, "in-bucket")
	k.left("rows", `SELECT user_id FROM initiative_application WHERE resume_data IS NOT NULL`)
}

// A bucket that is down costs one batch of orphaned objects a run, not twenty.
func TestAFailedDeleteStopsTheResumeRule(t *testing.T) {
	k := newKit(t)
	decided := due(year)
	initiative := k.initiative("Live", nil)
	var users []string
	// One more than a batch.
	for i := range 11 {
		users = append(users, fmt.Sprintf("u%d", i))
		k.apply(initiative, users[i], "rejected", &decided, nil)
	}
	files := &resumefilestest.Store{}
	k.keyed(files, users...)
	files.DeleteErr = errors.New("bucket down")

	if got := cleanup.Run(t.Context(), k.pool, files, now); got["resumes"] != 10 {
		t.Errorf("removed %v", got)
	}
	if n := one[int](k, `SELECT count(*) FROM initiative_application WHERE resume_key IS NOT NULL`); n != 1 {
		t.Errorf("%d rows left, want 1", n)
	}
}
