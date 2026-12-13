// ports: packages/api/src/.internal-tests/archive-rooms.test.ts
package intake

import (
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"
)

// archiveWorld is an edition with the rooms an archive meets.
type archiveWorld struct {
	*world
	h, other                        string
	t1, t2, t3, busy, foreign, done string
}

func newArchiveWorld(t *testing.T) *archiveWorld {
	w := newWorld(t)
	w.user("admin_user")
	a := &archiveWorld{world: w, h: w.hackathon(), other: w.hackathon()}
	general := w.challenge(a.h, "General", "scheduled", nil)
	elsewhere := w.challenge(a.other, "General", "scheduled", nil)
	a.t1, a.t2, a.t3 = w.room(a.h, general, "Table 1"), w.room(a.h, general, "Table 2"), w.room(a.h, general, "Table 3")
	a.busy = w.room(a.h, general, "Table 4")
	a.foreign = w.room(a.other, elsewhere, "Table 9")
	a.done = w.room(a.h, general, "Table 5")
	w.exec(`UPDATE judging_room SET archived_at = '2027-01-01T00:00:00Z' WHERE id = $1`, a.done)

	// Table 4 has a presentation scheduled.
	entry := w.entry(a.h, "Project")
	schedule := w.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end, setup_minutes, judging_minutes, teardown_minutes)
		VALUES ($1, now(), now() + interval '1 day', 5, 10, 5) RETURNING id`, a.h)
	w.exec(`INSERT INTO judging_appointment (schedule_id, hackathon_id, room_id, entry_id, challenge_id, starts_at, deadline_at, ends_at)
		VALUES ($1, $2, $3, $4, $5, now(), now() + interval '10 minutes', now() + interval '15 minutes')`, schedule, a.h, a.busy, entry, general)
	return a
}

func (a *archiveWorld) archived() []string {
	a.t.Helper()
	return a.strings(`SELECT id FROM judging_room WHERE archived_at IS NOT NULL ORDER BY id`)
}

func sorted(ids ...string) []string {
	slices.Sort(ids)
	return ids
}

func TestArchiveRooms(t *testing.T) {
	t.Parallel()
	t.Run("archives every room and retires its access", func(t *testing.T) {
		a := newArchiveWorld(t)
		for _, room := range []string{a.t1, a.t2, a.t3} {
			a.link(a.h, room)
			a.exec(`INSERT INTO judging_announcement (hackathon_id, room_id, message) VALUES ($1, $2, 'Hello')`, a.h, room)
		}
		got, err := ArchiveRooms(t.Context(), a.pool, a.h, []string{a.t1, a.t2, a.t3}, "admin_user", time.Now())
		if err != nil || len(got) != 3 {
			t.Fatalf("got %d rooms, %v", len(got), err)
		}
		if want := sorted(a.t1, a.t2, a.t3, a.done); !slices.Equal(a.archived(), want) {
			t.Errorf("archived = %q, want %q", a.archived(), want)
		}
		if n := a.count(`SELECT count(*) FROM judging_room_link WHERE hackathon_id = $1 AND revoked_at IS NULL`, a.h); n != 0 {
			t.Errorf("%d links still live", n)
		}
		if n := a.count(`SELECT count(*) FROM judging_announcement WHERE hackathon_id = $1 AND cleared_at IS NULL`, a.h); n != 0 {
			t.Errorf("%d announcements still showing", n)
		}
		if want := sorted(a.t1, a.t2, a.t3); !slices.Equal(roomIDs(got), want) {
			t.Errorf("returned %q, want %q", roomIDs(got), want)
		}
	})

	t.Run("leaves an archived room and repeated ids alone", func(t *testing.T) {
		a := newArchiveWorld(t)
		got, err := ArchiveRooms(t.Context(), a.pool, a.h, []string{a.t1, a.t1, a.done}, "admin_user", time.Now())
		if err != nil || len(got) != 1 || got[0].Room.ID != a.t1 {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("refuses the whole call when one room has presentations, and changes nothing", func(t *testing.T) {
		a := newArchiveWorld(t)
		a.link(a.h, a.t1)
		_, err := ArchiveRooms(t.Context(), a.pool, a.h, []string{a.t1, a.busy, a.t2}, "admin_user", time.Now())
		ce := refusal(err)
		if ce == nil || ce.Code() != connect.CodeFailedPrecondition || ce.Message() != "Table 4 has 1 scheduled presentation. Move them or drop the schedule before archiving it." {
			t.Fatalf("err = %v", err)
		}
		if !slices.Equal(a.archived(), []string{a.done}) {
			t.Errorf("archived = %q, want only the one archived before", a.archived())
		}
		if n := a.count(`SELECT count(*) FROM judging_room_link WHERE revoked_at IS NOT NULL`); n != 0 {
			t.Errorf("a refused call retired %d links", n)
		}
	})

	t.Run("refuses a room from another edition", func(t *testing.T) {
		a := newArchiveWorld(t)
		_, err := ArchiveRooms(t.Context(), a.pool, a.h, []string{a.t1, a.foreign}, "admin_user", time.Now())
		if ce := refusal(err); ce == nil || ce.Code() != connect.CodeNotFound {
			t.Errorf("err = %v", err)
		}
		if !slices.Equal(a.archived(), []string{a.done}) {
			t.Errorf("archived = %q", a.archived())
		}
	})
}

func roomIDs(rooms []ArchivedRoom) []string {
	out := make([]string, len(rooms))
	for i, r := range rooms {
		out[i] = r.Room.ID
	}
	return out
}

func (w *world) link(hackathon, room string) string {
	return w.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, hackathon, room)
}

func TestArchiveLockedRoomCountsTheGuestsItSignsOut(t *testing.T) {
	t.Parallel()
	a := newArchiveWorld(t)
	link := a.link(a.h, a.t1)
	judge := a.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', 'Guest') RETURNING id`, a.h)
	a.exec(`INSERT INTO judging_guest_session (hackathon_id, room_id, link_id, judge_id, token_hash, expires_at) VALUES ($1, $2, $3, $4, 'hash', now() + interval '1 day')`, a.h, a.t1, link, judge)
	a.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3)`, judge, a.t1, a.h)

	got, err := ArchiveRooms(t.Context(), a.pool, a.h, []string{a.t1}, "admin_user", time.Now())
	if err != nil || len(got) != 1 || got[0].SignedOut != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if n := a.count(`SELECT count(*) FROM judging_presence WHERE left_at IS NULL`); n != 0 {
		t.Errorf("%d judges still seated", n)
	}
}
