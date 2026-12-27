// ports: none, helpers for the tests of this package
package judgingdesk_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/judgingdesk"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// secret signs the room links of the tests.
const secret = "test-secret"

// rig is the judge desk behind the real mux, over a fresh database with one
// edition whose judging is open. The TypeScript tests ran the router against a
// stand-in database that answered by table; these run it against Postgres, so a
// case that watched which statements ran watches them through db instead.
type rig struct {
	t    *testing.T
	pool *pgxpool.Pool
	srv  *rpctest.Server
	hack string
	// rebalanced lists the editions the itinerary asked to re-balance.
	rebalanced *[]string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	return newRigOn(t, pool, pool)
}

// newRigOn serves the desk on db, which reads and writes through pool.
func newRigOn(t *testing.T, pool *pgxpool.Pool, db judgingdesk.DB) *rig {
	t.Helper()
	rebalanced := &[]string{}
	service := judgingdesk.New(db, secret, func(_ context.Context, hackathonID string, _ time.Time) {
		*rebalanced = append(*rebalanced, hackathonID)
	})
	r := &rig{t: t, pool: pool, rebalanced: rebalanced}
	r.srv = rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewJudgingDeskServiceHandler(service, opts...)
	})
	r.hack = r.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, now() + interval '1 day', now() + interval '2 days') RETURNING id`,
		fmt.Sprintf("Edition %d", next()))
	r.exec(`INSERT INTO judging_config (hackathon_id, state) VALUES ($1, 'open')`, r.hack)
	return r
}

var counter atomic.Int64

func next() int64 { return counter.Add(1) }

// who is whoever calls: a signed-in user, a guest's cookie, or both.
type who struct{ user, guest string }

// accountOf is the account a guest cookie's session belongs to, or "".
func (r *rig) accountOf(token string) string {
	var id string
	_ = r.pool.QueryRow(r.t.Context(), `SELECT coalesce(user_id, '') FROM judging_guest_session WHERE token_hash = $1`, judging.HashGuestToken(token)).Scan(&id)
	return id
}

// desk is a client that calls as w. A guest is signed in as the account their
// session belongs to, unless w names another.
func (r *rig) desk(w who) queryv1connect.JudgingDeskServiceClient {
	if w.user == "" && w.guest != "" {
		w.user = r.accountOf(w.guest)
	}
	opts := []connect.ClientOption{connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			if w.guest != "" {
				req.Header().Set(auth.JudgeGuestHeader, w.guest)
			}
			return next(ctx, req)
		}
	}))}
	if w.user != "" {
		opts = append(opts, rpctest.As(w.user))
	}
	return queryv1connect.NewJudgingDeskServiceClient(http.DefaultClient, r.srv.URL, opts...)
}

// as is a client that calls as the signed-in user id.
func (r *rig) as(id string) queryv1connect.JudgingDeskServiceClient { return r.desk(who{user: id}) }

func (r *rig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
}

// id runs an INSERT ... RETURNING id.
func (r *rig) id(sql string, args ...any) string {
	r.t.Helper()
	var id string
	if err := r.pool.QueryRow(r.t.Context(), sql, args...).Scan(&id); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (r *rig) count(sql string, args ...any) int {
	r.t.Helper()
	var n int
	if err := r.pool.QueryRow(r.t.Context(), sql, args...).Scan(&n); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

// ids are the first column of every row the query returns.
func (r *rig) ids(sql string, args ...any) []string {
	r.t.Helper()
	rows, err := r.pool.Query(r.t.Context(), sql, args...)
	if err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			r.t.Fatal(err)
		}
		out = append(out, id)
	}
	return out
}

// user makes a signed-in account called id, whose email is "<id>@example.test".
func (r *rig) user(id string) string {
	r.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, id+"@example.test", strings.ToUpper(id[:1])+id[1:])
	return id
}

func (r *rig) admin(userID, role string) {
	r.exec(`INSERT INTO admin (user_id, role) VALUES ($1, $2)`, userID, role)
}

// memberJudge is the account userID as a member judge of the edition: on the roster
// and active, checked in when checkedIn, with the desk row they get on first use.
// It returns the desk row's id, which is what drafts, evaluations and seats name.
func (r *rig) memberJudge(userID, name string, checkedIn bool) string {
	var at *time.Time
	if checkedIn {
		now := time.Now()
		at = &now
	}
	r.exec(`INSERT INTO judge (user_id, hackathon_id, name, is_active, checked_in_at) VALUES ($1, $2, $3, true, $4)`, userID, r.hack, name, at)
	return r.id(`INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, $3) RETURNING id`, r.hack, userID, name)
}

// rosterID is the judge roster row of the user, which is what their pass carries.
func (r *rig) rosterID(userID string) string {
	return r.id(`SELECT id FROM judge WHERE user_id = $1 AND hackathon_id = $2`, userID, r.hack)
}

// checkIn stamps the judge as checked in, or clears it.
func (r *rig) checkIn(userID string, checkedIn bool) {
	r.exec(`UPDATE judge SET checked_in_at = CASE WHEN $3 THEN now() ELSE NULL END WHERE user_id = $1 AND hackathon_id = $2`, userID, r.hack, checkedIn)
}

// checkedInJudge is a member judge with a user of the same name, already checked in.
func (r *rig) checkedInJudge(name string) (userID, judgeID string) {
	userID = r.user(name)
	return userID, r.memberJudge(userID, name, true)
}

func (r *rig) challenge(label, mode string, general bool, parent *string) string {
	return r.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, is_general, is_group, parent_id) VALUES ($1, $2, $3, $4, false, $5) RETURNING id`,
		r.hack, label, mode, general, parent)
}

func (r *rig) group(label string) string {
	return r.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, is_general, is_group) VALUES ($1, $2, 'unscheduled', false, true) RETURNING id`, r.hack, label)
}

func (r *rig) entry(title string, challenges ...string) string {
	id := r.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories, participant_count)
		VALUES ($1, 'devpost', $2, '{}', '{}', '{}', '{}', 2) RETURNING id`, r.hack, title)
	for _, c := range challenges {
		r.enter(id, c)
	}
	return id
}

func (r *rig) enter(entry, challenge string) {
	r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, entry, challenge, r.hack)
}

func (r *rig) teamMember(entry, name, email string, userID *string) {
	r.exec(`INSERT INTO judging_entry_member (hackathon_id, entry_id, name, email, user_id) VALUES ($1, $2, $3, $4, $5)`, r.hack, entry, name, email, userID)
}

func (r *rig) rubric(kind, label string, required bool, guestVisibility *string, order int) string {
	return r.id(`INSERT INTO judging_rubric_item (hackathon_id, kind, label, required, guest_visibility, display_order) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		r.hack, kind, label, required, guestVisibility, order)
}

func (r *rig) room(challenge, name string) string {
	return r.id(`INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, $3) RETURNING id`, r.hack, challenge, name)
}

func (r *rig) link(room string) string {
	return r.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, r.hack, room)
}

func (r *rig) schedule(setup, judgingMinutes int) string {
	return r.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end, setup_minutes, judging_minutes)
		VALUES ($1, now() - interval '30 days', now() + interval '30 days', $2, $3) RETURNING id`, r.hack, setup, judgingMinutes)
}

func (r *rig) appointment(schedule, entry, challenge, room string, startsAt, deadlineAt time.Time, assigned *string) string {
	return r.id(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at, assigned_judge_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7, $8) RETURNING id`, schedule, r.hack, entry, challenge, room, startsAt, deadlineAt, assigned)
}

// sit seats the judge in the room.
func (r *rig) sit(judge, room string) {
	r.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3)`, judge, room, r.hack)
}

// seatsOf are the rooms the judge has an open seat in.
func (r *rig) seatsOf(judge string) []string {
	return r.ids(`SELECT room_id FROM judging_presence WHERE judge_id = $1 AND left_at IS NULL ORDER BY room_id`, judge)
}

// draftOf is an unsubmitted draft. ratings and responses are jsonb text.
type draftOf struct {
	judge, entry, challenge string
	appointment             *string
	ratings, responses      string
	deadline                *time.Time
	revision                int
	updatedAt               time.Time
}

func (r *rig) draft(d draftOf) string {
	if d.ratings == "" {
		d.ratings = "{}"
	}
	if d.responses == "" {
		d.responses = "{}"
	}
	if d.updatedAt.IsZero() {
		d.updatedAt = time.Now()
	}
	return r.id(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses, deadline_at, revision, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb, $8, $9, $10) RETURNING id`,
		r.hack, d.judge, d.entry, d.challenge, d.appointment, d.ratings, d.responses, d.deadline, d.revision, d.updatedAt)
}

// drafts is how many drafts the judge holds of the project.
func (r *rig) drafts(judge, entry string) int {
	return r.count(`SELECT count(*)::int FROM judging_evaluation_draft WHERE judge_id = $1 AND entry_id = $2`, judge, entry)
}

// evaluation is a submitted evaluation, with a rating of 4 for each item named.
func (r *rig) evaluation(judge, entry, challenge string, rated ...string) string {
	id := r.id(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id) VALUES ($1, $2, $3, $4) RETURNING id`,
		r.hack, judge, entry, challenge)
	for _, item := range rated {
		r.rate(id, item, 4)
	}
	return id
}

func (r *rig) rate(evaluation, item string, value int) {
	r.exec(`INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, $3)`, evaluation, item, value)
}

// arrive scans the room's link as a guest and gives the guest a name, as a person at
// the door would. The guest is not let in until admit.
func (r *rig) arrive(link, name string, opts ...scanOption) guestSession {
	r.t.Helper()
	g := r.scan(link, opts...)
	if g.token == "" {
		r.t.Fatal("scanning the link started no session")
	}
	if _, err := r.desk(who{user: g.user, guest: g.token}).SetGuestName(r.t.Context(), connect.NewRequest(setName(r.hack, name))); err != nil {
		r.t.Fatal(err)
	}
	g.judge = r.id(`SELECT judge_id FROM judging_guest_session WHERE id = $1`, g.session)
	return g
}

// guestSession is a guest's cookie, and the rows behind it.
type guestSession struct {
	token, session, judge string
	// user is the account the guest scanned with, signed in on later calls.
	user string
}

var scanners atomic.Int32

type scanOption func(*judging.ActivateInput)

// signedInAs scans as the user, and the guest calls as them afterwards.
func signedInAs(userID string) scanOption {
	return func(in *judging.ActivateInput) { in.UserID = userID }
}

// cookie scans with a guest cookie the browser already holds.
func cookie(token string) scanOption {
	return func(in *judging.ActivateInput) { in.GuestToken = token }
}

// scan is what a scan of the link does, as the activate route runs it.
func (r *rig) scan(link string, opts ...scanOption) guestSession {
	r.t.Helper()
	signer, err := judging.NewSigner(secret)
	if err != nil {
		r.t.Fatal(err)
	}
	in := judging.ActivateInput{LinkID: link, Sig: signer.Sign(link)}
	for _, opt := range opts {
		opt(&in)
	}
	// Judges are accounts: a fresh scan with no account is somebody new who is signed in.
	if in.UserID == "" && in.GuestToken == "" {
		in.UserID = r.user(fmt.Sprintf("scanner%d", scanners.Add(1)))
	}
	// A browser that holds a session scans as the account it is bound to.
	if in.UserID == "" {
		var u *string
		_ = r.pool.QueryRow(r.t.Context(), `SELECT user_id FROM judging_guest_session WHERE token_hash = $1`, judging.HashGuestToken(in.GuestToken)).Scan(&u)
		if u != nil {
			in.UserID = *u
		}
	}
	got, err := judging.ActivateRoomLink(r.t.Context(), r.pool, signer, in, time.Now())
	if err != nil {
		r.t.Fatal(err)
	}
	g := guestSession{token: got.Token, user: in.UserID}
	if got.Token != "" {
		g.session = r.id(`SELECT id FROM judging_guest_session WHERE token_hash = $1`, judging.HashGuestToken(got.Token))
	}
	return g
}

// admit lets the guest in, as an organizer does, and seats a named guest in their
// room.
func (r *rig) admit(g guestSession, organizer string) {
	r.t.Helper()
	r.exec(`UPDATE judging_guest_session SET admitted_at = now(), admitted_by_id = $2 WHERE id = $1`, g.session, organizer)
	if g.judge != "" {
		r.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id)
			SELECT judge_id, room_id, hackathon_id FROM judging_guest_session WHERE id = $1`, g.session)
	}
}

// guestAt is a named guest at the room's challenge who an organizer has let in.
func (r *rig) guestAt(room, name string) guestSession {
	g := r.arrive(r.link(room), name)
	r.admit(g, r.user("organizer"+fmt.Sprint(next())))
	return g
}

func setName(hackathonID, name string) *queryv1.JudgingDeskServiceSetGuestNameRequest {
	return &queryv1.JudgingDeskServiceSetGuestNameRequest{HackathonId: hackathonID, DisplayName: name}
}

// refusal fails the test unless err is the connect error with code and message.
func refusal(t *testing.T, err error, code connect.Code, message string) {
	t.Helper()
	rpctest.Refused(t, "call", err, code, message)
}

func minutesAgo(m int) time.Time   { return time.Now().Add(-time.Duration(m) * time.Minute) }
func minutesAhead(m int) time.Time { return time.Now().Add(time.Duration(m) * time.Minute) }

// asConnect is errors.As for a *connect.Error.
func asConnect(err error, target **connect.Error) bool { return errors.As(err, target) }
