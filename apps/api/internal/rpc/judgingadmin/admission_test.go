// ports: packages/api/src/.internal-tests/judging-guest-admission.db.test.ts (the organiser's side: judging.admin.admitGuest, judging.admin.listRooms), packages/api/src/.internal-tests/bug-tester-secrets.test.ts (judging.admin.listRooms)
package judgingadmin_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// door is an edition with a room that has a QR link, and the guests who scan it.
type door struct {
	*rig
	hackathon, challenge, roomA, roomB, linkA string
	signer                                    *judging.Signer
	scans                                     int
}

func newDoor(t *testing.T) *door {
	t.Helper()
	r := newRig(t)
	d := &door{rig: r, hackathon: r.hackathon("Admission")}
	r.exec(`INSERT INTO judging_challenge (hackathon_id, label, is_general, mode) VALUES ($1, 'General', true, 'unscheduled')`, d.hackathon)
	d.challenge = r.id(`SELECT id FROM judging_challenge WHERE hackathon_id = $1`, d.hackathon)
	d.roomA, d.roomB = r.room(d.hackathon, d.challenge, "Room A"), r.room(d.hackathon, d.challenge, "Room B")
	d.linkA = r.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, d.hackathon, d.roomA)
	r.config(d.hackathon)
	var err error
	if d.signer, err = judging.NewSigner(authSecret); err != nil {
		t.Fatal(err)
	}
	return d
}

// scan is a guest scanning Room A's code, as the signed-in user (a fresh account
// when user is empty: every judge signs in), and the session they got. A name is given as a person at the door would.
func (d *door) scan(name, user string) string {
	d.t.Helper()
	now := time.Now()
	if user == "" {
		d.scans++
		user = rpctest.User(d.t, d.pool, fmt.Sprintf("guest-%d", d.scans))
	}
	got, err := judging.ActivateRoomLink(d.t.Context(), d.pool, d.signer, judging.ActivateInput{LinkID: d.linkA, Sig: d.signer.Sign(d.linkA), UserID: user}, now)
	if err != nil || got.Kind != judging.ActivationGuest {
		d.t.Fatalf("scan: %+v, %v", got, err)
	}
	session := d.id(`SELECT id FROM judging_guest_session WHERE token_hash = $1`, judging.HashGuestToken(got.Token))
	if name != "" {
		guest, err := judging.ResolveDeskPrincipal(d.t.Context(), d.pool, judging.DeskInput{HackathonID: d.hackathon, UserID: user, GuestToken: got.Token}, now)
		if err != nil {
			d.t.Fatal(err)
		}
		if _, err := judging.NameGuest(d.t.Context(), d.pool, guest, name, now); err != nil {
			d.t.Fatal(err)
		}
	}
	return session
}

func (d *door) admit(c queryv1connect.JudgingAdminServiceClient, session string) error {
	_, err := c.AdmitGuest(d.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceAdmitGuestRequest{SessionId: session}))
	return err
}

func (d *door) listRooms(c queryv1connect.JudgingAdminServiceClient) *queryv1.JudgingAdminServiceListRoomsResponse {
	d.t.Helper()
	res, err := c.ListRooms(d.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListRoomsRequest{HackathonId: d.hackathon}))
	if err != nil {
		d.t.Fatal(err)
	}
	return res.Msg
}

func (d *door) waiting(c queryv1connect.JudgingAdminServiceClient, session string) *queryv1.JudgingAdminServiceGuestWaiting {
	for _, g := range d.listRooms(c).GuestsWaiting {
		if g.SessionId == session {
			return g
		}
	}
	return nil
}

func (d *door) admitted(session string) (at bool, by string) {
	return one[bool](d.rig, `SELECT admitted_at IS NOT NULL FROM judging_guest_session WHERE id = $1`, session),
		one[string](d.rig, `SELECT coalesce(admitted_by_id, '') FROM judging_guest_session WHERE id = $1`, session)
}

func TestAnOrganizerAdmitsAGuestAndTheGuestTakesTheirSeat(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	admin := d.organiser("organizer")
	session := d.scan("Remy", "")

	// A named guest held back from judging has no seat yet.
	if n := d.count(`SELECT count(*) FROM judging_presence`); n != 0 {
		t.Fatalf("%d seats before admission", n)
	}
	if err := d.admit(admin, session); err != nil {
		t.Fatal(err)
	}
	if at, by := d.admitted(session); !at || by != "organizer" {
		t.Errorf("admitted = %v by %q", at, by)
	}
	if rooms := d.strings(`SELECT room_id FROM judging_presence WHERE left_at IS NULL`); len(rooms) != 1 || rooms[0] != d.roomA {
		t.Errorf("seated in %v, want Room A", rooms)
	}
	a := d.audits("judging.admitGuest")
	if len(a) != 1 || a[0].resourceID != session || a[0].metadata["roomId"] != d.roomA {
		t.Errorf("audit = %+v", a)
	}
}

func TestAdmittingTwiceChangesNothing(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	first, second := d.organiser("first"), d.organiser("second")
	session := d.scan("Remy", "")
	if err := d.admit(first, session); err != nil {
		t.Fatal(err)
	}
	when := one[string](d.rig, `SELECT admitted_at::text FROM judging_guest_session WHERE id = $1`, session)
	if err := d.admit(second, session); err != nil {
		t.Fatal(err)
	}
	if at, by := d.admitted(session); !at || by != "first" {
		t.Errorf("admitted by %q, want the first organizer", by)
	}
	if again := one[string](d.rig, `SELECT admitted_at::text FROM judging_guest_session WHERE id = $1`, session); again != when {
		t.Errorf("admission moved from %s to %s", when, again)
	}
}

func TestAnOrganizerAdmitsAGuestWhoHasNotGivenANameYetWithoutASeat(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	session := d.scan("", "")
	if err := d.admit(d.organiser("organizer"), session); err != nil {
		t.Fatal(err)
	}
	if at, _ := d.admitted(session); !at {
		t.Error("the guest was not admitted")
	}
	// One not yet named takes theirs when they give a name.
	if n := d.count(`SELECT count(*) FROM judging_presence`); n != 0 {
		t.Errorf("%d seats for a guest with no name", n)
	}
}

func TestTheWaitingListNamesTheGuestAndTheAccountTheyScannedWith(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	admin := d.organiser("organizer")
	rpctest.User(t, d.pool, "hacker")
	d.exec(`UPDATE "user" SET name = 'Hana' WHERE id = 'hacker'`)
	session := d.scan("Tamsin", "hacker")

	got := d.waiting(admin, session)
	if got == nil || got.Name != "Tamsin" || got.RoomName != "Room A" || got.RoomId != d.roomA || got.Account == nil || *got.Account != "Hana (hacker@gatech.edu)" {
		t.Fatalf("waiting = %v", got)
	}

	if err := d.admit(admin, session); err != nil {
		t.Fatal(err)
	}
	if d.waiting(admin, session) != nil {
		t.Error("an admitted guest is still waiting")
	}
}

func TestTheWaitingListIsOldestFirst(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	admin := d.organiser("organizer")
	first := d.scan("Ula", "")
	second := d.scan("Vale", "")
	d.exec(`UPDATE judging_guest_session SET created_at = now() - interval '1 hour' WHERE id = $1`, second)

	list := d.listRooms(admin).GuestsWaiting
	if len(list) != 2 || list[0].SessionId != second || list[1].SessionId != first {
		t.Fatalf("waiting = %v", list)
	}
}

func TestTheWaitingListLeavesOutAGuestWhoHasNotGivenANameYet(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	session := d.scan("", "")
	if d.waiting(d.organiser("organizer"), session) != nil {
		t.Error("an unnamed guest is listed; an organizer has nothing to recognise them by")
	}
}

func TestOnlyStaffAdmitAGuestAndNotABugTester(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	session := d.scan("Ula", "")
	rpctest.User(t, d.pool, "outsider")
	for who, c := range map[string]queryv1connect.JudgingAdminServiceClient{"outsider": d.as("outsider"), "bug tester": d.staff("tester", "bug_tester"), "anonymous": d.as("")} {
		if err := d.admit(c, session); code(err) != connect.CodePermissionDenied && code(err) != connect.CodeUnauthenticated {
			t.Errorf("%s: code = %v", who, code(err))
		}
	}
	if at, _ := d.admitted(session); at {
		t.Error("a guest was admitted by someone who is not staff")
	}
}

func TestASignedOutSessionIsNotAdmitted(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	session := d.scan("Vale", "")
	d.exec(`UPDATE judging_guest_session SET revoked_at = now() WHERE id = $1`, session)
	err := d.admit(d.organiser("organizer"), session)
	refused(t, "admit a signed-out session", err, connect.CodeNotFound, "That guest's session has ended. Ask them to scan the room's code again.")

	// So is one that has run out.
	other := d.scan("Wilder", "")
	d.exec(`UPDATE judging_guest_session SET expires_at = now() - interval '1 minute' WHERE id = $1`, other)
	refused(t, "admit an expired session", d.admit(d.as("organizer"), other), connect.CodeNotFound, "That guest's session has ended. Ask them to scan the room's code again.")
	if at, _ := d.admitted(other); at {
		t.Error("an expired session was admitted")
	}
}

func TestListRoomsGivesAnAdminTheQRLinkAndABugTesterNotTheKey(t *testing.T) {
	t.Parallel()
	d := newDoor(t)
	admin, tester := d.organiser("organizer"), d.staff("tester", "bug_tester")
	find := func(c queryv1connect.JudgingAdminServiceClient) *queryv1.JudgingAdminServiceRoomLink {
		for _, r := range d.listRooms(c).Rooms {
			if r.Id == d.roomA {
				return r.Link
			}
		}
		return nil
	}

	link := find(admin)
	wantURL := "https://portal.example.test" + d.signer.Path(d.linkA)
	if link == nil || link.Id != d.linkA || link.Url != wantURL {
		t.Errorf("an admin's link = %v, want %s at %s", link, d.linkA, wantURL)
	}
	link = find(tester)
	if link == nil || link.Id != "" || link.Url != "" || link.CreatedAt == nil {
		t.Errorf("a bug tester's link = %v, want the door's credential left out", link)
	}
	for _, r := range d.listRooms(tester).Rooms {
		if r.Id == d.roomB && r.Link != nil {
			t.Error("a room with no link has one")
		}
	}
	if strings.Contains(d.listRooms(tester).String(), "sig=") {
		t.Error("a bug tester was given a signature")
	}
}
