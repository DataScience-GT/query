// ports: packages/api/src/services/judging/principal.test.ts (activateRoomLink)
// ports: packages/api/src/.internal-tests/judging-guest-admission.db.test.ts
package judging_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// hookDB runs before as each transaction begins, as if another request had
// committed between the caller's reads and its writes.
type hookDB struct {
	judging.DB
	before func()
}

func (h hookDB) Begin(ctx context.Context) (pgx.Tx, error) {
	if h.before != nil {
		h.before()
	}
	return h.DB.Begin(ctx)
}

func TestActivateRoomLinkRefusesABadSignatureWithoutTouchingTheDatabase(t *testing.T) {
	t.Parallel()
	got, err := judging.ActivateRoomLink(t.Context(), deadDB{t}, mustSigner(t), judging.ActivateInput{LinkID: link, Sig: "forged"}, time.Now())
	if err != nil || got.Kind != judging.ActivationInvalid {
		t.Errorf("got %+v, %v", got, err)
	}
}

func mustSigner(t *testing.T) *judging.Signer { return signer(t, "test-secret") }

func TestActivateRoomLinkRefusesADeadLink(t *testing.T) {
	t.Parallel()
	d := newDeskWorld(t)
	for name, kill := range map[string]string{
		"a revoked link":   `UPDATE judging_room_link SET revoked_at = now()`,
		"an archived room": `UPDATE judging_room SET archived_at = now()`,
	} {
		d.exec(kill)
		if got := d.scan(d.linkA, scanOpts{}); got.Kind != judging.ActivationInvalid {
			t.Errorf("%s: got %+v", name, got)
		}
	}
	// A signature for some other link is not a way in.
	d2 := newDeskWorld(t)
	got, err := judging.ActivateRoomLink(t.Context(), d2.pool, d2.signer, judging.ActivateInput{LinkID: d2.linkA, Sig: d2.signer.Sign(d2.linkB)}, time.Now())
	if err != nil || got.Kind != judging.ActivationInvalid {
		t.Errorf("a signature for another link: got %+v, %v", got, err)
	}
}

func TestActivateRoomLinkForAMemberJudge(t *testing.T) {
	t.Parallel()
	// The scan finds the link, the judge's roster row and desk row, and seats them.
	scan := func(t *testing.T, checkedIn bool) (*deskWorld, judging.Activation, string) {
		d := newDeskWorld(t)
		ada := d.user("ada")
		d.rosterJudge(d.hackathon, ada, "Ada", checkedIn)
		got := d.scan(d.linkA, scanOpts{user: ada})
		judge := d.id(`SELECT id FROM judging_judge WHERE user_id = $1`, ada)
		return d, got, judge
	}

	t.Run("takes a seat in the room once staff have checked them in", func(t *testing.T) {
		d, got, judge := scan(t, true)
		if want := (judging.Activation{Kind: judging.ActivationMember, HackathonID: d.hackathon, RoomID: d.roomA}); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
		if seats := d.seatsOf(judge); !reflect.DeepEqual(seats, []string{d.roomA}) {
			t.Errorf("seats: %v", seats)
		}
	})

	t.Run("lands on the desk but takes no seat before that", func(t *testing.T) {
		d, got, judge := scan(t, false)
		if want := (judging.Activation{Kind: judging.ActivationMember, HackathonID: d.hackathon, RoomID: d.roomA}); !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
		if seats := d.seatsOf(judge); len(seats) != 0 {
			t.Errorf("seats: %v", seats)
		}
	})
}

func TestActivateRoomLinkForAGuest(t *testing.T) {
	t.Parallel()
	t.Run("starts a session that expires in eight hours and keeps it on a second scan of the same link", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.arrive(d.linkA, "Sol", scanOpts{})
		first := d.sessionOf(token)
		if left := time.Until(first.ExpiresAt); left < 8*time.Hour-time.Minute || left > 8*time.Hour {
			t.Errorf("expires in %v", left)
		}
		// Scanning twice must not turn a named guest into a new, nameless one.
		again := d.scan(d.linkA, scanOpts{token: token})
		if again.Kind != judging.ActivationGuest || again.Token != "" || again.ExpiresAt != nil {
			t.Errorf("the browser keeps its cookie: %+v", again)
		}
		if n := d.count(`SELECT count(*)::int FROM judging_guest_session`); n != 1 {
			t.Errorf("sessions: %d", n)
		}
	})

	// A named guest's session from room A's link; each case scans room B's with
	// the same browser cookie.
	type old struct {
		named, admitted bool
		hackathon       string // the edition the old session is in, or the world's
		revoked         bool
		expiresIn       time.Duration
		seatedInA       bool
	}
	setup := func(t *testing.T, o old) (d *deskWorld, token, judge string, sessionID string) {
		d = newDeskWorld(t)
		token = judging.NewGuestToken()
		host := d.hackathon
		if o.hackathon == "other" {
			host = d.world.hackathon()
		}
		var judgeID *string
		if o.named {
			judge = d.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', 'Guest') RETURNING id`, host)
			judgeID = &judge
		}
		var admittedAt, admittedBy any
		if o.admitted {
			admittedAt, admittedBy = time.Now(), d.organizer
		}
		var revokedAt any
		if o.revoked {
			revokedAt = time.Now()
		}
		guest := d.user(fmt.Sprintf("guest%d", scanners.Add(1)))
		sessionID = d.id(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, judge_id, admitted_at, admitted_by_id, revoked_at, expires_at, user_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING id`,
			judging.HashGuestToken(token), d.linkA, d.roomA, host, judgeID, admittedAt, admittedBy, revokedAt, time.Now().Add(o.expiresIn), guest)
		if o.seatedInA {
			d.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3)`, judge, d.roomA, host)
		}
		return d, token, judge, sessionID
	}

	t.Run("keeps their judge row in the next room and seats them there", func(t *testing.T) {
		d, token, judge, oldID := setup(t, old{named: true, admitted: true, expiresIn: time.Hour, seatedInA: true})
		got := d.scan(d.linkB, scanOpts{token: token})
		if got.Kind != judging.ActivationGuest || got.RoomID != d.roomB || got.Token == "" {
			t.Fatalf("got %+v", got)
		}
		next := d.sessionOf(got.Token)
		if next.RoomID != d.roomB || next.JudgeID == nil || *next.JudgeID != judge || next.CompletedAt == nil || next.AdmittedAt == nil {
			t.Errorf("the new session: %+v", next)
		}
		if seats := d.seatsOf(judge); !reflect.DeepEqual(seats, []string{d.roomB}) {
			t.Errorf("seated in the next room only: %v", seats)
		}
		// The session for the room they left ends.
		if end := d.sessionOf(token); end.ID != oldID || end.ExpiresAt.After(time.Now()) {
			t.Errorf("the old session still lives: %+v", end)
		}
	})

	t.Run("leaves the room they were in, and takes no seat, when they were never let in", func(t *testing.T) {
		d, token, judge, _ := setup(t, old{named: true, expiresIn: time.Hour, seatedInA: true})
		got := d.scan(d.linkB, scanOpts{token: token})
		if got.Kind != judging.ActivationGuest || got.RoomID != d.roomB || got.Token == "" {
			t.Fatalf("got %+v", got)
		}
		next := d.sessionOf(got.Token)
		if next.JudgeID == nil || *next.JudgeID != judge || next.AdmittedAt != nil {
			t.Errorf("the new session: %+v", next)
		}
		if seats := d.seatsOf(judge); len(seats) != 0 {
			t.Errorf("no presence row in the room they moved to, and none in the one they left: %v", seats)
		}
		if end := d.sessionOf(token); end.ExpiresAt.After(time.Now()) {
			t.Errorf("the old session still lives: %+v", end)
		}
	})

	t.Run("recognises a session that lapsed a little while ago", func(t *testing.T) {
		d, token, judge, _ := setup(t, old{named: true, admitted: true, expiresIn: -time.Hour})
		got := d.scan(d.linkB, scanOpts{token: token})
		next := d.sessionOf(got.Token)
		if next.JudgeID == nil || *next.JudgeID != judge {
			t.Errorf("the new session: %+v", next)
		}
		if seats := d.seatsOf(judge); !reflect.DeepEqual(seats, []string{d.roomB}) {
			t.Errorf("seats: %v", seats)
		}
	})

	for name, o := range map[string]old{
		"has not given a name":        {named: false, expiresIn: time.Hour},
		"is from another edition":     {named: true, hackathon: "other", expiresIn: time.Hour},
		"was revoked by an organiser": {named: true, revoked: true, expiresIn: time.Hour},
		"lapsed long ago":             {named: true, expiresIn: -5 * time.Hour},
	} {
		t.Run("starts a nameless session when the old one "+name, func(t *testing.T) {
			d, token, _, _ := setup(t, o)
			before := d.sessionOf(token)
			got := d.scan(d.linkB, scanOpts{token: token})
			if got.Kind != judging.ActivationGuest || got.RoomID != d.roomB || got.Token == "" {
				t.Fatalf("got %+v", got)
			}
			next := d.sessionOf(got.Token)
			if next.JudgeID != nil || next.CompletedAt != nil || next.AdmittedAt != nil {
				t.Errorf("the new session: %+v", next)
			}
			if after := d.sessionOf(token); !after.ExpiresAt.Equal(before.ExpiresAt) {
				t.Errorf("the old session is left as it was: %v then %v", before.ExpiresAt, after.ExpiresAt)
			}
		})
	}

	t.Run("starts a nameless session when the cookie matches nothing", func(t *testing.T) {
		d := newDeskWorld(t)
		got := d.scan(d.linkB, scanOpts{token: "unknown"})
		next := d.sessionOf(got.Token)
		if next.JudgeID != nil || next.CompletedAt != nil {
			t.Errorf("the new session: %+v", next)
		}
	})
}

func TestGuestAdmission(t *testing.T) {
	t.Parallel()
	t.Run("remembers the signed-in account that scanned the code", func(t *testing.T) {
		d := newDeskWorld(t)
		hacker := d.user("hacker")
		s := d.sessionOf(d.arrive(d.linkA, "Hana", scanOpts{user: hacker}))
		if s.UserID == nil || *s.UserID != hacker || s.AdmittedAt != nil {
			t.Errorf("got %+v", s)
		}
	})

	t.Run("tells the guest they are waiting until an organizer lets them in", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.arrive(d.linkA, "Wren", scanOpts{})
		if p := d.resolve(token, ""); p.Admitted || !p.CanJudge() {
			t.Errorf("named, not admitted: %+v", p)
		}
		d.admit(token)
		s := d.sessionOf(token)
		if s.AdmittedByID == nil || *s.AdmittedByID != d.organizer || s.AdmittedAt == nil {
			t.Errorf("the organizer is named: %+v", s)
		}
		if p := d.resolve(token, ""); !p.Admitted {
			t.Errorf("sees it at once: %+v", p)
		}
	})

	t.Run("carries admission and the scanning account to the next room's session", func(t *testing.T) {
		d := newDeskWorld(t)
		hacker := d.user("hacker")
		first := d.arrive(d.linkA, "Wilder", scanOpts{user: hacker})
		d.admit(first)

		// Same browser, another door, signed out this time.
		next := d.guestScan(d.linkB, scanOpts{token: first})
		s := d.sessionOf(next)
		if s.RoomID != d.roomB || s.UserID == nil || *s.UserID != hacker || s.AdmittedAt == nil {
			t.Errorf("got %+v", s)
		}
		if p := d.resolve(next, ""); !p.Admitted {
			t.Errorf("admitted: %+v", p)
		}
	})

	t.Run("asks for admission again when the browser signs in as someone else", func(t *testing.T) {
		d := newDeskWorld(t)
		hacker, outsider := d.user("hacker"), d.user("outsider")
		first := d.arrive(d.linkA, "Wynn", scanOpts{user: hacker})
		d.admit(first)

		next := d.guestScan(d.linkB, scanOpts{token: first, user: outsider})
		if s := d.sessionOf(next); s.UserID == nil || *s.UserID != outsider || s.AdmittedAt != nil {
			t.Errorf("got %+v", s)
		}
	})

	t.Run("does not admit the next room's session when the first was never admitted", func(t *testing.T) {
		d := newDeskWorld(t)
		first := d.arrive(d.linkA, "Xan", scanOpts{})
		next := d.guestScan(d.linkB, scanOpts{token: first})
		if s := d.sessionOf(next); s.AdmittedAt != nil {
			t.Errorf("got %+v", s)
		}
	})

	t.Run("reports the accounts a guest has shown: the scanner's and the one signed in now", func(t *testing.T) {
		d := newDeskWorld(t)
		hacker, outsider := d.user("hacker"), d.user("outsider")
		token := d.arrive(d.linkA, "Yael", scanOpts{user: hacker})
		got := d.resolve(token, outsider)
		if got.Kind != judging.KindGuest || !reflect.DeepEqual(got.AccountIDs, []string{hacker, outsider}) {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("will not resolve a session that was signed out", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.arrive(d.linkA, "Vale", scanOpts{})
		d.exec(`UPDATE judging_guest_session SET revoked_at = now()`)
		p, err := judging.ResolveDeskPrincipal(t.Context(), d.pool, judging.DeskInput{HackathonID: d.hackathon, GuestToken: token}, time.Now())
		if p != nil || err != nil {
			t.Errorf("got %+v, %v", p, err)
		}
	})
}

func TestWhoCountsAsInARoom(t *testing.T) {
	t.Parallel()
	judgeOf := func(d *deskWorld, token string) string {
		s := d.sessionOf(token)
		if s.JudgeID == nil {
			return ""
		}
		return *s.JudgeID
	}

	t.Run("does not seat a guest who has a name but has not been let in", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.arrive(d.linkA, "Zed", scanOpts{})
		if seats := d.seatsOf(judgeOf(d, token)); len(seats) != 0 {
			t.Errorf("seats: %v", seats)
		}
	})

	t.Run("seats them in their room when an organizer lets them in", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.arrive(d.linkA, "Zia", scanOpts{})
		d.admit(token)
		if seats := d.seatsOf(judgeOf(d, token)); !reflect.DeepEqual(seats, []string{d.roomA}) {
			t.Errorf("seats: %v", seats)
		}
	})

	t.Run("seats a guest who was let in before they gave a name, once they do", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.guestScan(d.linkA, scanOpts{})
		d.admit(token)
		if judgeOf(d, token) != "" {
			t.Fatal("named already")
		}

		named, err := judging.NameGuest(t.Context(), d.pool, d.resolve(token, ""), "Zoe", time.Now())
		if err != nil || named.DisplayName != "Zoe" {
			t.Fatalf("got %+v, %v", named, err)
		}
		if seats := d.seatsOf(named.JudgeID); !reflect.DeepEqual(seats, []string{d.roomA}) {
			t.Errorf("seats: %v", seats)
		}
	})

	t.Run("moves an admitted guest's seat to the next room they scan", func(t *testing.T) {
		d := newDeskWorld(t)
		first := d.arrive(d.linkA, "Zack", scanOpts{})
		d.admit(first)
		next := d.guestScan(d.linkB, scanOpts{token: first})
		if seats := d.seatsOf(judgeOf(d, next)); !reflect.DeepEqual(seats, []string{d.roomB}) {
			t.Errorf("seats: %v", seats)
		}
	})

	t.Run("leaves the first account's seat alone when someone else scans on the same browser", func(t *testing.T) {
		d := newDeskWorld(t)
		hacker, outsider := d.user("hacker"), d.user("outsider")
		first := d.arrive(d.linkA, "Zara", scanOpts{user: hacker})
		d.admit(first)
		judge := judgeOf(d, first)
		if seats := d.seatsOf(judge); !reflect.DeepEqual(seats, []string{d.roomA}) {
			t.Fatalf("seats: %v", seats)
		}

		// Signed in as someone else this time: a new session of their own, which an
		// organizer has not seen, and the first account's judge keeps its room.
		if next := d.guestScan(d.linkB, scanOpts{token: first, user: outsider}); next == first {
			t.Error("the second account took over the first one's session")
		}
		if seats := d.seatsOf(judge); !reflect.DeepEqual(seats, []string{d.roomA}) {
			t.Errorf("seats: %v", seats)
		}
	})
}

func TestNameGuest(t *testing.T) {
	t.Parallel()
	t.Run("a second call returns the judge the first one created", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.guestScan(d.linkA, scanOpts{})
		guest := d.resolve(token, "")
		first, err := judging.NameGuest(t.Context(), d.pool, guest, "Ada", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		second, err := judging.NameGuest(t.Context(), d.pool, guest, "Another name", time.Now())
		if err != nil || second != first {
			t.Errorf("got %+v, %v, want %+v", second, err, first)
		}
		if n := d.count(`SELECT count(*)::int FROM judging_judge WHERE kind = 'guest'`); n != 1 {
			t.Errorf("guest judge rows: %d", n)
		}
		if s := d.sessionOf(token); s.CompletedAt == nil || s.JudgeID == nil || *s.JudgeID != first.JudgeID {
			t.Errorf("the session holds the judge: %+v", s)
		}
	})

	t.Run("a session that ended cannot be named", func(t *testing.T) {
		d := newDeskWorld(t)
		token := d.guestScan(d.linkA, scanOpts{})
		guest := d.resolve(token, "")
		d.exec(`UPDATE judging_guest_session SET revoked_at = now()`)
		_, err := judging.NameGuest(t.Context(), d.pool, guest, "Ada", time.Now())
		var ce *connect.Error
		if connect.CodeOf(err) != connect.CodeUnauthenticated || !asConnect(err, &ce) || ce.Message() != judging.GuestSessionEnded {
			t.Errorf("got %v", err)
		}
	})
}

func TestSeatJudge(t *testing.T) {
	t.Parallel()
	d := newDeskWorld(t)
	judge := d.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', 'Ada') RETURNING id`, d.hackathon)
	seat := func(room string, now time.Time) {
		t.Helper()
		if err := judging.SeatJudge(t.Context(), d.pool, judge, room, d.hackathon, now); err != nil {
			t.Fatal(err)
		}
	}
	lastSeen := func() time.Time {
		var at time.Time
		if err := d.pool.QueryRow(t.Context(), `SELECT last_seen_at FROM judging_presence WHERE judge_id = $1 AND left_at IS NULL`, judge).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}

	t0 := time.Now().Truncate(time.Second)
	seat(d.roomA, t0)
	seat(d.roomA, t0.Add(time.Minute))
	if n := d.count(`SELECT count(*)::int FROM judging_presence WHERE judge_id = $1`, judge); n != 1 || !lastSeen().Equal(t0.Add(time.Minute)) {
		t.Errorf("sitting down where they already are only refreshes the heartbeat: %d rows, last seen %v", n, lastSeen())
	}
	seat(d.roomB, t0.Add(2*time.Minute))
	if seats := d.seatsOf(judge); !reflect.DeepEqual(seats, []string{d.roomB}) || d.count(`SELECT count(*)::int FROM judging_presence WHERE judge_id = $1`, judge) != 2 {
		t.Errorf("closes the room they were in: %v", seats)
	}
}

func TestRevokeWhileAGuestMovesRooms(t *testing.T) {
	t.Parallel()
	t.Run("starts no session in a room whose code was revoked after the scan was checked", func(t *testing.T) {
		d := newDeskWorld(t)
		room := d.room(d.hackathon, d.challenge, "Revoked")
		revoked := d.link(d.hackathon, room)
		first := d.arrive(d.linkA, "Rio", scanOpts{})
		d.admit(first)

		hooked := hookDB{DB: d.pool, before: func() {
			d.exec(`UPDATE judging_room_link SET revoked_at = now() WHERE id = $1`, revoked)
		}}
		got, err := judging.ActivateRoomLink(t.Context(), hooked, d.signer,
			judging.ActivateInput{LinkID: revoked, Sig: d.signer.Sign(revoked), GuestToken: first}, time.Now())
		if err != nil || got.Kind != judging.ActivationInvalid {
			t.Errorf("got %+v, %v", got, err)
		}
		if n := d.count(`SELECT count(*)::int FROM judging_guest_session WHERE link_id = $1`, revoked); n != 0 {
			t.Errorf("sessions on the revoked link: %d", n)
		}
		if n := d.count(`SELECT count(*)::int FROM judging_presence WHERE room_id = $1`, room); n != 0 {
			t.Errorf("seats in its room: %d", n)
		}
		if s := d.sessionOf(first); s.RevokedAt != nil || !s.ExpiresAt.After(time.Now()) {
			t.Errorf("the guest keeps the session they had: %+v", s)
		}
	})

	t.Run("does not carry admission from a session that was revoked after it was read", func(t *testing.T) {
		d := newDeskWorld(t)
		first := d.arrive(d.linkA, "Rex", scanOpts{})
		d.admit(first)
		firstSession := d.sessionOf(first)

		hooked := hookDB{DB: d.pool, before: func() {
			d.exec(`UPDATE judging_guest_session SET revoked_at = now() WHERE id = $1`, firstSession.ID)
		}}
		got, err := judging.ActivateRoomLink(t.Context(), hooked, d.signer,
			judging.ActivateInput{LinkID: d.linkB, Sig: d.signer.Sign(d.linkB), GuestToken: first}, time.Now())
		if err != nil || got.Kind != judging.ActivationGuest || got.Token == "" {
			t.Fatalf("got %+v, %v", got, err)
		}

		// A stranger to the organizers again: no judge, no admission, no seat.
		if s := d.sessionOf(got.Token); s.RoomID != d.roomB || s.JudgeID != nil || s.AdmittedAt != nil {
			t.Errorf("got %+v", s)
		}
		if n := d.count(`SELECT count(*)::int FROM judging_presence WHERE judge_id = $1 AND room_id = $2`, *firstSession.JudgeID, d.roomB); n != 0 {
			t.Errorf("seats in the next room: %d", n)
		}
	})
}

// A session from before judges had to sign in has no account to check against the
// teams, so it no longer judges and nothing carries over from it.
func TestAGuestSessionWithNoAccountIsRefused(t *testing.T) {
	t.Parallel()
	d := newDeskWorld(t)
	token := judging.NewGuestToken()
	d.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, admitted_at, admitted_by_id, expires_at)
		VALUES ($1, $2, $3, $4, now(), $5, now() + interval '1 hour')`,
		judging.HashGuestToken(token), d.linkA, d.roomA, d.hackathon, d.organizer)
	p, err := judging.ResolveDeskPrincipal(t.Context(), d.pool, judging.DeskInput{HackathonID: d.hackathon, GuestToken: token}, time.Now())
	if err != nil || p != nil {
		t.Errorf("principal = %+v, %v", p, err)
	}
}

// A cookie left in a shared browser belongs to the account that scanned: the next
// person to scan the same link gets a session of their own, not the last one's.
func TestASecondAccountDoesNotInheritTheFirstsSession(t *testing.T) {
	t.Parallel()
	d := newDeskWorld(t)
	a, b := d.user("sharea"), d.user("shareb")
	token := d.arrive(d.linkA, "Ada", scanOpts{user: a})
	d.admit(token)

	got := d.scan(d.linkA, scanOpts{user: b, token: token})
	if got.Token == "" {
		t.Fatal("the second account reused the first one's session")
	}
	s := d.sessionOf(got.Token)
	if s.UserID == nil || *s.UserID != b || s.AdmittedAt != nil || s.JudgeID != nil {
		t.Errorf("the new session: %+v", s)
	}
	// The same account scanning again keeps theirs.
	if again := d.scan(d.linkA, scanOpts{user: a, token: token}); again.Token != "" {
		t.Errorf("the same account got a new session: %+v", again)
	}
}
