// ports: packages/api/src/services/judging/principal.test.ts
// ports: packages/api/src/.internal-tests/judging-guest-admission.db.test.ts
package judging_test

import (
	"context"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// deadDB fails the test when anything uses it: the code under test must not reach
// the database.
type deadDB struct{ t *testing.T }

func (d deadDB) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	d.t.Helper()
	d.t.Fatal("the database was used")
	return pgconn.CommandTag{}, nil
}
func (d deadDB) Query(context.Context, string, ...any) (pgx.Rows, error) {
	d.t.Helper()
	d.t.Fatal("the database was used")
	return nil, nil
}
func (d deadDB) QueryRow(context.Context, string, ...any) pgx.Row {
	d.t.Helper()
	d.t.Fatal("the database was used")
	return nil
}
func (d deadDB) Begin(context.Context) (pgx.Tx, error) {
	d.t.Helper()
	d.t.Fatal("the database was used")
	return nil, nil
}

func TestCanJudge(t *testing.T) {
	t.Parallel()
	guest := &judging.Principal{Kind: judging.KindGuest, SessionID: "s", LinkID: "l", RoomID: "r", RoomChallengeID: "c", Admitted: true}
	if guest.CanJudge() {
		t.Error("holds back a guest who has not given a name")
	}
	named := *guest
	named.JudgeID, named.DisplayName = "j", "Ada"
	member := &judging.Principal{Kind: judging.KindMember, UserID: "u", JudgeID: "j", DisplayName: "Ada", RosterID: new("r")}
	if !named.CanJudge() || !member.CanJudge() {
		t.Error("lets a named guest and any member judge")
	}
}

func TestAssertCheckedIn(t *testing.T) {
	t.Parallel()
	member := func(roster *string, checkedIn *time.Time) *judging.Principal {
		return &judging.Principal{Kind: judging.KindMember, UserID: "u", JudgeID: "j", DisplayName: "Ada", RosterID: roster, CheckedInAt: checkedIn}
	}
	refusal := func(err error, message string) bool {
		var ce *connect.Error
		return err != nil && connect.CodeOf(err) == connect.CodePermissionDenied && asConnect(err, &ce) && ce.Message() == message
	}

	if err := member(new("r"), nil).AssertCheckedIn(); !refusal(err, judging.JudgeNotCheckedIn) {
		t.Errorf("refuses a member staff have not checked in: %v", err)
	}
	if err := member(new("r"), new(time.Now())).AssertCheckedIn(); err != nil {
		t.Errorf("lets a checked-in member through: %v", err)
	}
	if err := member(nil, nil).AssertCheckedIn(); !refusal(err, judging.JudgeNotOnRoster) {
		t.Errorf("says why staff with no roster row cannot check in: %v", err)
	}
	guest := &judging.Principal{Kind: judging.KindGuest, SessionID: "s", LinkID: "l", RoomID: "r", RoomChallengeID: "c", JudgeID: "j", DisplayName: "Guest", Admitted: true}
	if !guest.CheckedIn() || guest.AssertCheckedIn() != nil {
		t.Error("leaves guests to the organizer who lets them in")
	}
}

func TestResolveMemberJudge(t *testing.T) {
	t.Parallel()
	now := time.Now // the instant of the call, not of the test's start
	in := func(w *world, hackathon, user string) judging.MemberInput {
		return judging.MemberInput{UserID: user, HackathonID: hackathon}
	}

	t.Run("is an approved judge with their existing desk row", func(t *testing.T) {
		w := newWorld(t)
		hackathon, ada := w.hackathon(), w.user("ada")
		roster := w.rosterJudge(hackathon, ada, "Ada", false)
		judge := w.id(`INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, 'Ada') RETURNING id`, hackathon, ada)

		got, err := judging.ResolveMemberJudge(t.Context(), w.pool, in(w, hackathon, ada), now())
		want := &judging.Principal{Kind: judging.KindMember, HackathonID: hackathon, UserID: ada, JudgeID: judge, DisplayName: "Ada", RosterID: &roster}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, %v\nwant %+v", got, err, want)
		}
		if n := w.count(`SELECT count(*)::int FROM judging_judge WHERE hackathon_id = $1`, hackathon); n != 1 {
			t.Errorf("writes nothing: %d judge rows", n)
		}
	})

	t.Run("carries the time staff checked the judge in", func(t *testing.T) {
		w := newWorld(t)
		hackathon, ada := w.hackathon(), w.user("ada")
		arrived := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)
		roster := w.id(`INSERT INTO judge (user_id, hackathon_id, name, is_active, checked_in_at) VALUES ($1, $2, 'Ada', true, $3) RETURNING id`, ada, hackathon, arrived)
		got, err := judging.ResolveMemberJudge(t.Context(), w.pool, in(w, hackathon, ada), now())
		if err != nil || got == nil || got.RosterID == nil || *got.RosterID != roster || got.CheckedInAt == nil || !got.CheckedInAt.Equal(arrived) {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("gives staff with no roster row nothing to check in", func(t *testing.T) {
		w := newWorld(t)
		hackathon, grace := w.hackathon(), w.user("grace")
		w.admin(grace, "admin")
		w.exec(`INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, 'Grace')`, hackathon, grace)
		got, err := judging.ResolveMemberJudge(t.Context(), w.pool, in(w, hackathon, grace), now())
		if err != nil || got == nil || got.RosterID != nil || got.CheckedInAt != nil || got.DisplayName != "Grace" {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("is nil for someone who is neither a judge nor staff", func(t *testing.T) {
		w := newWorld(t)
		hackathon, ada := w.hackathon(), w.user("ada")
		got, err := judging.ResolveMemberJudge(t.Context(), w.pool, in(w, hackathon, ada), now())
		if err != nil || got != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("is nil for volunteers and lapsed staff", func(t *testing.T) {
		w := newWorld(t)
		hackathon, vol, lapsed := w.hackathon(), w.user("vol"), w.user("lapsed")
		w.admin(vol, "volunteer")
		w.exec(`INSERT INTO admin (user_id, role, expires_at) VALUES ($1, 'admin', now() - interval '1 second')`, lapsed)
		for name, user := range map[string]string{"volunteer": vol, "lapsed staff": lapsed} {
			if got, err := judging.ResolveMemberJudge(t.Context(), w.pool, in(w, hackathon, user), now()); err != nil || got != nil {
				t.Errorf("%s: got %+v, %v", name, got, err)
			}
		}
	})

	t.Run("is nil for a judge who is not on the roster and an inactive admin row", func(t *testing.T) {
		w := newWorld(t)
		hackathon, ada := w.hackathon(), w.user("ada")
		w.exec(`INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ($1, $2, 'Ada', false)`, ada, hackathon)
		w.exec(`INSERT INTO admin (user_id, role, is_active) VALUES ($1, 'admin', false)`, ada)
		if got, err := judging.ResolveMemberJudge(t.Context(), w.pool, in(w, hackathon, ada), now()); err != nil || got != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("creates staff's desk row on first use, named from the session", func(t *testing.T) {
		w := newWorld(t)
		hackathon, grace := w.hackathon(), w.user("grace")
		w.admin(grace, "admin")
		got, err := judging.ResolveMemberJudge(t.Context(), w.pool, judging.MemberInput{UserID: grace, HackathonID: hackathon, UserName: " Grace "}, now())
		if err != nil || got == nil || got.DisplayName != "Grace" || got.JudgeID == "" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if n := w.count(`SELECT count(*)::int FROM judging_judge WHERE hackathon_id = $1 AND user_id = $2 AND kind = 'member'`, hackathon, grace); n != 1 {
			t.Errorf("inserts: %d", n)
		}
		// Named "Judge" with no name to go on, and the roster name outranks the session's.
		bare, ada := w.user("bare"), w.user("ada")
		w.admin(bare, "super_admin")
		if got, err := judging.ResolveMemberJudge(t.Context(), w.pool, judging.MemberInput{UserID: bare, HackathonID: hackathon, UserName: "  "}, now()); err != nil || got == nil || got.DisplayName != "Judge" {
			t.Errorf("no name: got %+v, %v", got, err)
		}
		w.rosterJudge(hackathon, ada, " Ada Lovelace ", false)
		if got, err := judging.ResolveMemberJudge(t.Context(), w.pool, judging.MemberInput{UserID: ada, HackathonID: hackathon, UserName: "Other"}, now()); err != nil || got == nil || got.DisplayName != "Ada Lovelace" {
			t.Errorf("roster name: got %+v, %v", got, err)
		}
	})

	t.Run("refuses staff an edition that does not exist", func(t *testing.T) {
		w := newWorld(t)
		grace := w.user("grace")
		w.admin(grace, "super_admin")
		got, err := judging.ResolveMemberJudge(t.Context(), w.pool, judging.MemberInput{UserID: grace, HackathonID: "6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b"}, now())
		if got != nil || connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("got %+v, %v", got, err)
		}
		if n := w.count(`SELECT count(*)::int FROM judging_judge`); n != 0 {
			t.Errorf("inserts nothing: %d", n)
		}
	})

	t.Run("reads the row a parallel first request created", func(t *testing.T) {
		w := newWorld(t)
		hackathon, ada := w.hackathon(), w.user("ada")
		w.rosterJudge(hackathon, ada, "Ada", false)
		var created string
		// Queries: the roster, the desk row (a miss), then the insert, which finds the
		// row a parallel request put there.
		db := &beforeQuery{DBTX: w.pool, at: 3, hook: func() {
			created = w.id(`INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, 'Ada') RETURNING id`, hackathon, ada)
		}}
		got, err := judging.ResolveMemberJudge(t.Context(), db, in(w, hackathon, ada), now())
		if err != nil || got == nil || got.JudgeID != created {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

// session is a judging_guest_session row.
type session struct {
	ID                                 string
	RoomID                             string
	JudgeID, UserID, AdmittedByID      *string
	AdmittedAt, CompletedAt, RevokedAt *time.Time
	ExpiresAt                          time.Time
}

// sessionOf is the guest session a raw token names.
func (w *world) sessionOf(token string) session {
	w.t.Helper()
	var s session
	err := w.pool.QueryRow(w.t.Context(), `SELECT id, room_id, judge_id, user_id, admitted_by_id, admitted_at, completed_at, revoked_at, expires_at
		FROM judging_guest_session WHERE token_hash = $1`, judging.HashGuestToken(token)).
		Scan(&s.ID, &s.RoomID, &s.JudgeID, &s.UserID, &s.AdmittedByID, &s.AdmittedAt, &s.CompletedAt, &s.RevokedAt, &s.ExpiresAt)
	if err != nil {
		w.t.Fatalf("no session for the token: %v", err)
	}
	return s
}

// deskWorld is an edition with two rooms, each with a QR link, and an organizer.
type deskWorld struct {
	*world
	hackathon, challenge, roomA, roomB, linkA, linkB, organizer string
	signer                                                      *judging.Signer
}

func newDeskWorld(t *testing.T) *deskWorld {
	w := newWorld(t)
	d := &deskWorld{world: w, signer: w.signer()}
	d.hackathon = w.hackathon()
	d.challenge = w.challenge(d.hackathon, "General", "unscheduled", nil)
	d.roomA, d.roomB = w.room(d.hackathon, d.challenge, "Room A"), w.room(d.hackathon, d.challenge, "Room B")
	d.linkA, d.linkB = w.link(d.hackathon, d.roomA), w.link(d.hackathon, d.roomB)
	d.organizer = w.user("organizer")
	return d
}

type scanOpts struct{ user, token string }

var scanners atomic.Int32

func (d *deskWorld) scan(link string, o scanOpts) judging.Activation {
	d.t.Helper()
	// Judges are accounts: a fresh scan with no account is somebody new who is signed in.
	if o.user == "" && o.token == "" {
		o.user = d.user(fmt.Sprintf("scanner%d", scanners.Add(1)))
	}
	// A browser that holds a session scans as the account it is bound to.
	if o.user == "" {
		var u *string
		_ = d.pool.QueryRow(d.t.Context(), `SELECT user_id FROM judging_guest_session WHERE token_hash = $1`, judging.HashGuestToken(o.token)).Scan(&u)
		if u != nil {
			o.user = *u
		}
	}
	got, err := judging.ActivateRoomLink(d.t.Context(), d.pool, d.signer, judging.ActivateInput{
		LinkID: link, Sig: d.signer.Sign(link), UserID: o.user, GuestToken: o.token,
	}, time.Now())
	if err != nil {
		d.t.Fatal(err)
	}
	return got
}

// guestScan is a scan that starts a guest session, and the token it set.
func (d *deskWorld) guestScan(link string, o scanOpts) string {
	d.t.Helper()
	got := d.scan(link, o)
	if got.Kind != judging.ActivationGuest || got.Token == "" {
		d.t.Fatalf("no session: %+v", got)
	}
	return got.Token
}

// arrive scans a code and gives the guest a name, as a person at the door would.
func (d *deskWorld) arrive(link, name string, o scanOpts) string {
	d.t.Helper()
	token := d.guestScan(link, o)
	guest := d.resolve(token, o.user)
	if _, err := judging.NameGuest(d.t.Context(), d.pool, guest, name, time.Now()); err != nil {
		d.t.Fatal(err)
	}
	return token
}

// accountOf is the account a guest session belongs to.
func (d *deskWorld) accountOf(token string) string {
	d.t.Helper()
	var id string
	if err := d.pool.QueryRow(d.t.Context(), `SELECT user_id FROM judging_guest_session WHERE token_hash = $1`, judging.HashGuestToken(token)).Scan(&id); err != nil {
		d.t.Fatal(err)
	}
	return id
}

// resolve is the desk principal for the cookie, signed in as user, or as the
// session's own account when user is empty.
func (d *deskWorld) resolve(token, user string) *judging.Principal {
	d.t.Helper()
	if user == "" {
		user = d.accountOf(token)
	}
	p, err := judging.ResolveDeskPrincipal(d.t.Context(), d.pool, judging.DeskInput{HackathonID: d.hackathon, UserID: user, GuestToken: token}, time.Now())
	if err != nil || p == nil {
		d.t.Fatalf("no principal: %v", err)
	}
	return p
}

// admit lets the guest in, as the organizer's admitGuest does: the admission is
// stamped once, and a named guest takes their seat.
func (d *deskWorld) admit(token string) {
	d.t.Helper()
	s := d.sessionOf(token)
	d.exec(`UPDATE judging_guest_session SET admitted_at = coalesce(admitted_at, now()), admitted_by_id = coalesce(admitted_by_id, $2) WHERE id = $1`, s.ID, d.organizer)
	if s.JudgeID != nil {
		err := pgx.BeginFunc(d.t.Context(), d.pool, func(tx pgx.Tx) error {
			return judging.SeatJudge(d.t.Context(), tx, *s.JudgeID, s.RoomID, d.hackathon, time.Now())
		})
		if err != nil {
			d.t.Fatal(err)
		}
	}
}

func TestResolveDeskPrincipal(t *testing.T) {
	t.Parallel()
	now := time.Now // the instant of the call, not of the test's start

	t.Run("is nobody without a judge account or a guest cookie", func(t *testing.T) {
		got, err := judging.ResolveDeskPrincipal(t.Context(), deadDB{t}, judging.DeskInput{HackathonID: "h"}, now())
		if got != nil || err != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("is a member judge", func(t *testing.T) {
		d := newDeskWorld(t)
		ada := d.user("ada")
		roster := d.rosterJudge(d.hackathon, ada, "Ada", true)
		got, err := judging.ResolveDeskPrincipal(t.Context(), d.pool, judging.DeskInput{HackathonID: d.hackathon, UserID: ada, GuestToken: "ignored"}, now())
		if err != nil || got == nil || got.Kind != judging.KindMember || got.RosterID == nil || *got.RosterID != roster || got.CheckedInAt == nil || got.DisplayName != "Ada" {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("is the guest the cookie belongs to", func(t *testing.T) {
		d := newDeskWorld(t)
		scanner := d.user("scanned")
		token := d.guestScan(d.linkA, scanOpts{user: scanner})
		got := d.resolve(token, "")
		want := &judging.Principal{
			Kind: judging.KindGuest, HackathonID: d.hackathon, SessionID: d.sessionOf(token).ID, LinkID: d.linkA, RoomID: d.roomA,
			RoomChallengeID: d.challenge, AccountIDs: []string{scanner},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("an unadmitted guest:\n got %+v\nwant %+v", got, want)
		}
	})

	t.Run("is admitted once an organizer has let them in", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.arrive(d.linkA, "Remy", scanOpts{})
		if d.resolve(token, "").Admitted {
			t.Fatal("admitted before an organizer said so")
		}
		d.admit(token)
		got := d.resolve(token, "")
		if !got.Admitted || got.DisplayName != "Remy" || !got.CanJudge() {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("is the guest only for the account the session belongs to", func(t *testing.T) {
		d := newDeskWorld(t)
		scanner := d.user("scanner")
		token := d.guestScan(d.linkA, scanOpts{user: scanner})
		for _, c := range []struct {
			name, user string
			guest      bool
		}{
			{"the account that scanned", scanner, true},
			{"another account", d.user("other"), false},
			{"signed out", "", false},
		} {
			got, err := judging.ResolveDeskPrincipal(t.Context(), d.pool, judging.DeskInput{HackathonID: d.hackathon, UserID: c.user, GuestToken: token}, now())
			if err != nil || (got != nil) != c.guest {
				t.Errorf("%s: got %+v, %v", c.name, got, err)
			}
		}
	})

	t.Run("does not let a guest cookie into another edition", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.guestScan(d.linkA, scanOpts{})
		got, err := judging.ResolveDeskPrincipal(t.Context(), d.pool, judging.DeskInput{HackathonID: d.world.hackathon(), UserID: d.accountOf(token), GuestToken: token}, now())
		if got != nil || err != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("is nobody once the session is over", func(t *testing.T) {
		for name, end := range map[string]string{
			"an expired guest":   `UPDATE judging_guest_session SET expires_at = now() - interval '1 second'`,
			"a signed-out guest": `UPDATE judging_guest_session SET revoked_at = now()`,
			"a revoked link":     `UPDATE judging_room_link SET revoked_at = now()`,
			"an archived room":   `UPDATE judging_room SET archived_at = now()`,
		} {
			d := newDeskWorld(t)
			token := d.arrive(d.linkA, "Wren", scanOpts{})
			d.exec(end)
			got, err := judging.ResolveDeskPrincipal(t.Context(), d.pool, judging.DeskInput{HackathonID: d.hackathon, UserID: d.accountOf(token), GuestToken: token}, now())
			if got != nil || err != nil {
				t.Errorf("%s: got %+v, %v", name, got, err)
			}
		}
	})

	t.Run("is nobody for a token that matches no session", func(t *testing.T) {
		d := newDeskWorld(t)
		got, err := judging.ResolveDeskPrincipal(t.Context(), d.pool, judging.DeskInput{HackathonID: d.hackathon, GuestToken: "not-a-token"}, now())
		if got != nil || err != nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}
