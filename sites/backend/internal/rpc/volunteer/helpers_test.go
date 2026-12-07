package volunteer_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/discord/discordtest"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/mail/mailtest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/volunteer"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const (
	day         = 24 * time.Hour
	tokenSecret = "tttttttttttttttttttttttttttttttttttttttt"
	origin      = "https://datasciencegt.org"
)

var discordApp = discord.Config{ClientID: "client-1", ClientSecret: "secret-1", InviteURL: "https://discord.gg/test"}

// rig is the volunteer service behind the real mux, over a fresh database, with a
// fake Discord and an outbox that holds the mail.
type rig struct {
	pool    *pgxpool.Pool
	srv     *rpctest.Server
	out     *mailtest.Outbox
	world   *discordtest.World
	discord *discord.Discord
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	return newRigOn(t, pool, pool)
}

// newRigOn serves the service on db, which reads and writes through pool.
func newRigOn(t *testing.T, pool *pgxpool.Pool, db volunteer.DB) *rig {
	t.Helper()
	world := discordtest.New(t)
	d := discord.New(pool, discord.Options{Config: &discordApp, Secret: tokenSecret, API: world.URL(), Origin: origin})
	out := &mailtest.Outbox{}
	desk := checkin.New(pool, audit.New(pool), d)
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewVolunteerServiceHandler(volunteer.New(db, desk, d, out, origin), opts...)
	})
	return &rig{pool: pool, srv: srv, out: out, world: world, discord: d}
}

// as is a client that calls as the user id, or anonymously when it is empty.
func (r *rig) as(id string) queryv1connect.VolunteerServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewVolunteerServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) scan(t *testing.T, sql string, args ...any) func(dest ...any) {
	t.Helper()
	return func(dest ...any) {
		t.Helper()
		if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(dest...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
}

func (r *rig) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	r.scan(t, sql, args...)(&n)
	return n
}

// user makes a user whose email is "<id>@gatech.edu", with the admin role when one is given.
func (r *rig) user(t *testing.T, id string, role ...string) string {
	t.Helper()
	rpctest.User(t, r.pool, id)
	for _, ro := range role {
		rpctest.Admin(t, r.pool, id, ro)
	}
	return id
}

// edition makes an open hackathon that starts in a month, unless a change says otherwise.
func (r *rig) edition(t *testing.T, tag string, change ...string) string {
	t.Helper()
	status, public, start, end := "open", true, time.Now().Add(30*day), time.Now().Add(32*day)
	for _, c := range change {
		switch c {
		case "draft", "announced", "closed", "completed":
			status = c
		case "hidden":
			public = false
		case "started":
			start, end = time.Now().Add(-time.Hour), time.Now().Add(day)
		}
	}
	var id string
	r.scan(t, `INSERT INTO hackathon (name, start_date, end_date, status, is_public) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		"Hacklytics VOL "+tag, start, end, status, public)(&id)
	return id
}

// venue is the answers of an in-person volunteer, changed by each change.
func venue(change ...func(*queryv1.VolunteerServiceAnswers)) *queryv1.VolunteerServiceAnswers {
	a := &queryv1.VolunteerServiceAnswers{
		Mode: "in_person", Affiliation: "gt_student", Availability: []string{"sat_morning", "fri_setup"}, Roles: []string{"check_in", "meals"},
		Experience: "Ran registration for a 300-person career fair.", ShirtSize: "M", Dietary: []string{"Vegetarian"},
		Phone: "(404) 555-0142", Acknowledged: true,
	}
	for _, c := range change {
		c(a)
	}
	return a
}

// mentor is the answers of an online mentor: no shirt size, diet or phone.
func mentor(change ...func(*queryv1.VolunteerServiceAnswers)) *queryv1.VolunteerServiceAnswers {
	a := &queryv1.VolunteerServiceAnswers{
		Mode: "online", Affiliation: "industry", Topics: []string{"llm_apps", "python"}, OnlineAvailability: []string{"o_sat_evening", "o_fri_evening"},
		MentorExperience: "Four years shipping ML services; mentored at two hackathons.", Acknowledged: true,
	}
	for _, c := range change {
		c(a)
	}
	return a
}

// both has the questions of the venue and of mentoring.
func both(change ...func(*queryv1.VolunteerServiceAnswers)) *queryv1.VolunteerServiceAnswers {
	return mentor(append([]func(*queryv1.VolunteerServiceAnswers){func(a *queryv1.VolunteerServiceAnswers) {
		a.Mode, a.Availability, a.Roles, a.ShirtSize, a.Dietary, a.Phone = "both", []string{"sat_morning"}, []string{"help_desk"}, "L", []string{}, "(404) 555-0142"
	}}, change...)...)
}

func (r *rig) submit(t *testing.T, id, hackathon string, a *queryv1.VolunteerServiceAnswers) error {
	t.Helper()
	_, err := r.as(id).Submit(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceSubmitRequest{HackathonId: hackathon, Answers: a}))
	return err
}

func (r *rig) update(t *testing.T, id, hackathon string, a *queryv1.VolunteerServiceAnswers) error {
	t.Helper()
	_, err := r.as(id).Update(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceUpdateRequest{HackathonId: hackathon, Answers: a}))
	return err
}

func (r *rig) withdraw(t *testing.T, id, hackathon string) error {
	t.Helper()
	_, err := r.as(id).Withdraw(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceWithdrawRequest{HackathonId: hackathon}))
	return err
}

// apply files an application that must succeed and returns its id.
func (r *rig) apply(t *testing.T, id, hackathon string, a *queryv1.VolunteerServiceAnswers) string {
	t.Helper()
	if err := r.submit(t, id, hackathon, a); err != nil {
		t.Fatalf("%s applying: %v", id, err)
	}
	return r.application(t, id, hackathon).id
}

func (r *rig) decide(t *testing.T, admin, application, decision string) (*queryv1.VolunteerServiceDecideResponse, error) {
	t.Helper()
	res, err := r.as(admin).Decide(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceDecideRequest{ApplicationId: application, Decision: decision}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// row is an application as the table holds it.
type row struct {
	id, status, mode        string
	answers                 map[string]any
	reviewedBy, checkedInBy *string
	reviewedAt, checkedInAt *time.Time
	createdAt, updatedAt    time.Time
}

func (r *rig) maybeApplication(t *testing.T, user, hackathon string) (row, bool) {
	t.Helper()
	var x row
	var raw []byte
	err := r.pool.QueryRow(t.Context(), `SELECT id, status, mode, answers, reviewed_by_id, reviewed_at, checked_in_at, checked_in_by_id, created_at, updated_at
		FROM hackathon_volunteer_application WHERE user_id = $1 AND hackathon_id = $2`, user, hackathon).
		Scan(&x.id, &x.status, &x.mode, &raw, &x.reviewedBy, &x.reviewedAt, &x.checkedInAt, &x.checkedInBy, &x.createdAt, &x.updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return row{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &x.answers); err != nil {
		t.Fatal(err)
	}
	return x, true
}

func (r *rig) application(t *testing.T, user, hackathon string) row {
	t.Helper()
	x, ok := r.maybeApplication(t, user, hackathon)
	if !ok {
		t.Fatalf("%s has no application", user)
	}
	return x
}

// audits are the metadata of the audit rows of one action on one resource, oldest first.
func (r *rig) audits(t *testing.T, action, resource string) []map[string]any {
	t.Helper()
	rows, err := r.pool.Query(t.Context(), `SELECT metadata FROM audit_logs WHERE action = $1 AND resource_id = $2 ORDER BY created_at, id`, action, resource)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

// beforeExec runs hook ahead of every statement a transaction executes, as if
// another request had got in between a read and a write.
type beforeExec struct {
	*pgxpool.Pool
	hook func(ctx context.Context, tx pgx.Tx, sql string)
}

func (b beforeExec) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := b.Pool.Begin(ctx)
	return hooked{Tx: tx, hook: b.hook}, err
}

type hooked struct {
	pgx.Tx
	hook func(ctx context.Context, tx pgx.Tx, sql string)
}

func (h hooked) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	h.hook(ctx, h.Tx, sql)
	return h.Tx.Exec(ctx, sql, args...)
}

func (h hooked) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	h.hook(ctx, h.Tx, sql)
	return h.Tx.QueryRow(ctx, sql, args...)
}

// violations are the messages of the buf.validate.Violations detail of err, in
// order: what the client reads for a request that broke a rule.
func violations(err error) []string {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return nil
	}
	var messages []string
	for _, d := range ce.Details() {
		if v, err := d.Value(); err == nil {
			if vs, ok := v.(*validate.Violations); ok {
				for _, violation := range vs.GetViolations() {
					messages = append(messages, violation.GetMessage())
				}
			}
		}
	}
	return messages
}

// code is the Connect code of err, or Unknown for an error that is not one.
func code(err error) connect.Code {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce.Code()
	}
	return connect.CodeUnknown
}

func ptr[T any](v T) *T { return &v }
