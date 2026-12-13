// ports: packages/api/src/services/judging/rooms.test.ts
package judging_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

func TestPortalOrigin(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ authURL, want string }{
		"the configured site URL, without its path": {"https://datasciencegt.org/some/path", "https://datasciencegt.org"},
		"AUTH_URL as set":                     {"http://localhost:3000", "http://localhost:3000"},
		"a trailing slash":                    {"https://portal.example.org/", "https://portal.example.org"},
		"the public site when nothing is set": {"", "https://datasciencegt.org"},
	} {
		if got := judging.PortalOrigin(c.authURL); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}

func TestRoomLinkURL(t *testing.T) {
	t.Parallel()
	s := signer(t, "test-secret-for-room-links")
	id := "0b6f1c1e-7f44-4b0e-9d1a-2f3c4d5e6f70"
	got := s.RoomLinkURL(id, "https://datasciencegt.org")
	want := "https://datasciencegt.org/judge/activate/" + id + "?sig=" + s.Sign(id)
	if got != want {
		t.Errorf("an absolute activation link whose signature verifies: got %s, want %s", got, want)
	}
}

func TestRevokeRoomAccess(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	hackathon := w.hackathon()
	challenge := w.challenge(hackathon, "General", "unscheduled", nil)
	roomA, roomB := w.room(hackathon, challenge, "Room A"), w.room(hackathon, challenge, "Room B")
	linkA, linkB := w.link(hackathon, roomA), w.link(hackathon, roomB)
	officer := w.user("officer")

	guest := func(link, room string, named bool) (judgeID string) {
		var judge *string
		if named {
			id := w.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', 'Guest') RETURNING id`, hackathon)
			judge = &id
			judgeID = id
			w.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3)`, id, room, hackathon)
		}
		w.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, judge_id, expires_at)
			VALUES ($1, $2, $3, $4, $5, now() + interval '1 hour')`, judging.HashGuestToken(judging.NewGuestToken()), link, room, hackathon, judge)
		return judgeID
	}
	now := time.Now()

	// Two guests sit in room A under one judge row between them, one is unnamed.
	named := guest(linkA, roomA, true)
	w.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, judge_id, expires_at)
		VALUES ('second', $1, $2, $3, $4, now() + interval '1 hour')`, linkA, roomA, hackathon, named)
	guest(linkA, roomA, false)
	// A member judge sits in the room too, and a guest in room B.
	member := w.id(`INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, 'Ada') RETURNING id`, hackathon, officer)
	w.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3)`, member, roomA, hackathon)
	otherRoom := guest(linkB, roomB, true)

	got, err := judging.RevokeRoomAccess(ctx, w.pool, hackathon, &roomA, &officer, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := (judging.RevokedAccess{Links: 1, Sessions: 3, Presence: 1}); got != want {
		t.Errorf("retires links, ends guest sessions and stands their judges up: got %+v, want %+v", got, want)
	}
	if n := w.count(`SELECT count(*)::int FROM judging_room_link WHERE room_id = $1 AND revoked_at IS NOT NULL AND revoked_by_id = $2`, roomA, officer); n != 1 {
		t.Errorf("the link is retired by the officer: %d", n)
	}
	if seats := w.seatsOf(member); len(seats) != 1 {
		t.Errorf("member judges keep their seats: %v", seats)
	}
	if seats := w.seatsOf(otherRoom); len(seats) != 1 {
		t.Errorf("the other room is untouched: %v", seats)
	}

	// With no room: what is left of the edition, room B's link, its one guest
	// session and that guest's seat.
	got, err = judging.RevokeRoomAccess(ctx, w.pool, hackathon, nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := (judging.RevokedAccess{Links: 1, Sessions: 1, Presence: 1}); got != want {
		t.Errorf("a whole edition: got %+v, want %+v", got, want)
	}
	if seats := w.seatsOf(member); len(seats) != 1 {
		t.Errorf("member judges still keep their seats: %v", seats)
	}

	// Nothing named: no seats to stand up.
	empty := w.hackathon()
	c2 := w.challenge(empty, "General", "unscheduled", nil)
	r2 := w.room(empty, c2, "Room")
	l2 := w.link(empty, r2)
	guest2 := judging.HashGuestToken("x")
	w.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, expires_at) VALUES ($1, $2, $3, $4, now() + interval '1 hour')`, guest2, l2, r2, empty)
	got, err = judging.RevokeRoomAccess(ctx, w.pool, empty, nil, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if want := (judging.RevokedAccess{Links: 1, Sessions: 1}); got != want {
		t.Errorf("touches no seats when no guest had given a name: got %+v, want %+v", got, want)
	}
}

func TestIssueRoomLinkRetiresTheOldOneAndLocksTheInventory(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	hackathon := w.hackathon()
	challenge := w.challenge(hackathon, "General", "unscheduled", nil)
	room := w.room(hackathon, challenge, "Room A")
	old := w.link(hackathon, room)
	officer := w.user("officer")
	now := time.Now()

	issued, err := judging.IssueRoomLink(ctx, w.pool, room, hackathon, officer, now)
	if err != nil {
		t.Fatal(err)
	}
	if issued.ID == old || issued.Revoked.Links != 1 {
		t.Errorf("a fresh link, the old one retired: %+v", issued)
	}
	if n := w.count(`SELECT count(*)::int FROM judging_room_link WHERE room_id = $1 AND revoked_at IS NULL`, room); n != 1 {
		t.Errorf("a room has one live link: %d", n)
	}
	config, err := judging.EnsureConfig(ctx, w.pool, hackathon)
	if err != nil || config.InventoryLockedAt == nil || config.InventoryLockedByID == nil || *config.InventoryLockedByID != officer {
		t.Errorf("the first link locks the inventory: %+v, %v", config, err)
	}
}

func TestEmptyRoomAndAppointmentCount(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	hackathon := w.hackathon()
	challenge := w.challenge(hackathon, "General", "scheduled", nil)
	room := w.room(hackathon, challenge, "Room A")
	ada := w.user("ada")
	for _, id := range []string{ada, w.user("grace")} {
		judge := w.id(`INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', $2, $3) RETURNING id`, hackathon, id, id)
		w.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3)`, judge, room, hackathon)
	}
	n, err := judging.EmptyRoom(ctx, w.pool, room, time.Now())
	if err != nil || n != 2 {
		t.Errorf("everyone still seated stands up, members included: %d, %v", n, err)
	}
	if n, err := judging.EmptyRoom(ctx, w.pool, room, time.Now()); err != nil || n != 0 {
		t.Errorf("nobody left to stand: %d, %v", n, err)
	}

	count, err := judging.RoomAppointmentCount(ctx, w.pool, room)
	if err != nil || count != 0 {
		t.Errorf("no presentations: %d, %v", count, err)
	}
	schedule := w.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, now(), now() + interval '1 day') RETURNING id`, hackathon)
	entry := w.entry(hackathon, "Tide Pool", 3)
	w.exec(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at)
		VALUES ($1, $2, $3, $4, $5, now(), now() + interval '8 minutes', now() + interval '10 minutes')`, schedule, hackathon, entry, challenge, room)
	if count, err := judging.RoomAppointmentCount(ctx, w.pool, room); err != nil || count != 1 {
		t.Errorf("one presentation: %d, %v", count, err)
	}
}

var hall = []judging.Station{
	{Name: "Table 1"},
	{Name: "table  2"},
	{Name: "Table 4"},
	{Name: "Table 9", Archived: true},
	{Name: "Sponsor booth"},
}

func TestTableNumbering(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		in   string
		want int
		ok   bool
	}{
		"Table 12":      {"Table 12", 12, true},
		" table 3 ":     {" table 3 ", 3, true},
		"Table 3B":      {"Table 3B", 0, false},
		"Room 210":      {"Room 210", 0, false},
		"Table 9999":    {"Table 9999", 9999, true},
		"Table 20000":   {"Table 20000", 0, false},
		"leading zeros": {"Table 007", 7, true},
		"no gap":        {"Table7", 0, false},
		"no number":     {"Table ", 0, false},
		"huge number":   {"Table 99999999999999999999999", 0, false},
		"tab gap":       {"TABLE\t5", 5, true},
		"name only":     {"Table", 0, false},
		"a prefix":      {"Tables 4", 0, false},
	} {
		got, ok := judging.TableNumber(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("reads the number out of a table's name only, %s: got %d, %v", name, got, ok)
		}
	}
	if judging.TableName(7) != "Table 7" {
		t.Error("a judging table's name")
	}

	if got := judging.NextTableNumber(hall); got != 10 {
		t.Errorf("goes on from the highest number, archived tables included: got %d", got)
	}
	if got := judging.NextTableNumber(nil); got != 1 {
		t.Errorf("an empty hall starts at 1: got %d", got)
	}
	if got, want := judging.NewTableNumbers(hall, 3, judging.NextTableNumber(hall)), []int{10, 11, 12}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// Skips numbers an active table has, without running past the range.
	if got, want := judging.NewTableNumbers(hall, 5, 1), []int{3, 5}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// An archived table's number is free again.
	if got, want := judging.NewTableNumbers(hall, 2, 9), []int{9, 10}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := judging.NewTableNumbers(hall, 2, 1); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

type station struct {
	id     string
	number *int
}

func TestSlotTables(t *testing.T) {
	t.Parallel()
	at := func(id string, number *int) station { return station{id, number} }
	table := func(id string, number int) station { return station{id, &number} }
	numberOf := func(s station) (int, bool) {
		if s.number == nil {
			return 0, false
		}
		return *s.number, true
	}
	ids := func(list []station) string {
		var out []string
		for _, s := range list {
			out = append(out, s.id)
		}
		return strings.Join(out, ", ")
	}

	order := []station{
		at("Room 210", nil), table("Table 1", 1), table("Table 3", 3),
		// Another hall's table, or a room between the hall's tables.
		at("Table 4 elsewhere", nil), table("Table 5", 5),
	}
	got := judging.SlotTables(order, []station{table("Table 2", 2), table("Table 6", 6)}, numberOf)
	if want := "Room 210, Table 1, Table 2, Table 3, Table 4 elsewhere, Table 5, Table 6"; ids(got) != want {
		t.Errorf("slots new tables in by number among the hall's tables: got %s", ids(got))
	}
	if len(order) != 5 {
		t.Error("the order is not edited in place")
	}

	// Below every table in the hall: ahead of the lowest.
	got = judging.SlotTables([]station{at("Room 210", nil), table("Table 3", 3)}, []station{table("Table 1", 1), table("Table 2", 2)}, numberOf)
	if want := "Room 210, Table 1, Table 2, Table 3"; ids(got) != want {
		t.Errorf("below every table: got %s", ids(got))
	}

	// A hall with no tables yet: at the end.
	got = judging.SlotTables([]station{at("Room 210", nil)}, []station{table("Table 1", 1)}, numberOf)
	if want := "Room 210, Table 1"; ids(got) != want {
		t.Errorf("no tables yet: got %s", ids(got))
	}
}
