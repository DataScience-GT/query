// ports: none. The TypeScript resets (services/judging/resets.ts) had no test; these run each against the real tables.
package intake

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
)

// resetWorld is an edition with something in every table a reset reaches.
type resetWorld struct {
	*world
	h, name                string
	general, mlh           string
	snow                   string
	entry, claimed, portal string
	room                   string
}

func newResetWorld(t *testing.T) *resetWorld {
	w := newWorld(t)
	w.user("claimer")
	r := &resetWorld{world: w, h: w.hackathon()}
	r.name = w.strings(`SELECT name FROM hackathon WHERE id = $1`, r.h)[0]
	if _, err := InitializeGroups(t.Context(), w.pool, r.h, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	r.general = w.id(`SELECT id FROM judging_challenge WHERE hackathon_id = $1 AND label = 'General'`, r.h)
	r.mlh = w.id(`SELECT id FROM judging_challenge WHERE hackathon_id = $1 AND label = 'MLH Challenges'`, r.h)
	r.snow = w.challenge(r.h, "[MLH] Best Use of Snowflake", "scheduled", &r.mlh)
	r.entry = w.entry(r.h, "Devpost project")
	r.portal = w.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories, participant_count)
		VALUES ($1, 'portal', 'Portal project', '{}', '{}', '{}', '{}', 1) RETURNING id`, r.h)
	r.claimed = w.member(r.h, r.entry, "claimer@example.test", new("claimer"))
	w.exec(`UPDATE judging_entry_member SET claimed_at = now() WHERE id = $1`, r.claimed)
	w.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id, is_opt_in) VALUES ($1, $2, $3, true)`, r.entry, r.snow, r.h)
	if err := RebuildDerivedMemberships(t.Context(), w.pool, r.h, nil); err != nil {
		t.Fatal(err)
	}
	w.exec(`INSERT INTO judging_claim_link (member_id, hackathon_id, token, expires_at) VALUES ($1, $2, 'tok', now() + interval '1 day')`, r.claimed, r.h)
	w.exec(`INSERT INTO judging_rubric_item (hackathon_id, kind, label) VALUES ($1, 'rating', 'Impact')`, r.h)
	building := w.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, 'CODA') RETURNING id`, r.h)
	r.room = w.room(r.h, r.general, "Table 1")
	w.exec(`UPDATE judging_room SET building_id = $2 WHERE id = $1`, r.room, building)
	w.exec(`INSERT INTO judging_announcement (hackathon_id, room_id, message) VALUES ($1, $2, 'Hello')`, r.h, r.room)
	w.exec(`UPDATE judging_config SET inventory_locked_at = now(), claims_started_at = now(), itinerary_published = true, emergency_mode = true WHERE hackathon_id = $1`, r.h)
	return r
}

// scored puts an evaluation, a draft and a placing in the edition, and a saved schedule that has a first result.
func (r *resetWorld) scored() {
	judge := r.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', 'Guest') RETURNING id`, r.h)
	r.exec(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id) VALUES ($1, $2, $3, $4)`, r.h, judge, r.entry, r.general)
	r.exec(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, ratings, responses) VALUES ($1, $2, $3, $4, '{}', '{}')`, r.h, judge, r.entry, r.general)
	r.exec(`INSERT INTO judging_placement (hackathon_id, entry_id, placement) VALUES ($1, $2, 1)`, r.h, r.entry)
	r.schedule(true)
}

// scoredWithoutSchedule is scored less the schedule.
func (r *resetWorld) scoredWithoutSchedule() {
	r.scored()
	r.exec(`DELETE FROM judging_schedule`)
}

func (r *resetWorld) schedule(firstResult bool) {
	r.exec(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end, first_result_at) VALUES ($1, now(), now() + interval '1 day', CASE WHEN $2 THEN now() END)`, r.h, firstResult)
}

func (r *resetWorld) n(table string) int {
	return r.count(`SELECT count(*) FROM `+table+` WHERE hackathon_id = $1`, r.h)
}

func TestResetsNeedTheEditionsName(t *testing.T) {
	t.Parallel()
	r := newResetWorld(t)
	ctx, now := t.Context(), time.Now()
	resets := map[string]func(confirmation string) error{
		"DropEvaluations": func(c string) error { _, err := DropEvaluations(ctx, r.pool, r.h, c); return err },
		"ResetProjects":   func(c string) error { _, err := ResetProjects(ctx, r.pool, r.h, c, now); return err },
		"DropRooms":       func(c string) error { _, err := DropRooms(ctx, r.pool, r.h, c); return err },
		"ResetSetup":      func(c string) error { _, err := ResetSetup(ctx, r.pool, r.h, c, now); return err },
		"ResetLaunch":     func(c string) error { _, err := ResetLaunch(ctx, r.pool, r.h, c, now); return err },
		"ResetAll":        func(c string) error { _, err := ResetAll(ctx, r.pool, r.h, c, now); return err },
	}
	for name, reset := range resets {
		t.Run(name, func(t *testing.T) {
			err := reset("something else")
			ce := refusal(err)
			if ce == nil || ce.Code() != connect.CodeInvalidArgument || ce.Message() != "That is not the hackathon's name. Type "+r.name+" exactly to confirm." {
				t.Errorf("err = %v", err)
			}
			if r.n("judging_entry") != 2 || r.n("judging_room") != 1 {
				t.Error("a refused reset removed something")
			}
		})
	}
	// Blank space around the name does not count.
	if _, err := DropEvaluations(ctx, r.pool, r.h, "  "+r.name+" "); err != nil {
		t.Errorf("the name with spaces around it: %v", err)
	}
	// An edition that is gone is not found.
	if _, err := DropEvaluations(ctx, r.pool, "00000000-0000-4000-8000-000000000000", r.name); refusal(err) == nil || refusal(err).Code() != connect.CodeNotFound {
		t.Errorf("an edition that is gone: err = %v", err)
	}
}

func TestDropEvaluations(t *testing.T) {
	t.Parallel()
	r := newResetWorld(t)
	r.scored()
	got, err := DropEvaluations(t.Context(), r.pool, r.h, r.name)
	if err != nil || got != (DroppedEvaluations{Evaluations: 1, Drafts: 1, Placements: 1}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if r.n("judging_schedule") != 1 {
		t.Error("the schedule went with the evaluations")
	}
	if n := r.count(`SELECT count(*) FROM judging_schedule WHERE hackathon_id = $1 AND first_result_at IS NULL`, r.h); n != 1 {
		t.Error("the schedule still has a first result")
	}
}

func TestResetProjects(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		why   string
		setup func(r *resetWorld)
		want  string
	}{
		{"a saved schedule", func(r *resetWorld) { r.schedule(false) }, "Drop the saved schedule before resetting projects."},
		{"evaluations", func(r *resetWorld) { r.exec(`DELETE FROM judging_schedule`); r.scoredWithoutSchedule() }, "Drop evaluations before resetting projects."},
		{"rooms", func(r *resetWorld) {}, "Drop rooms before resetting projects."},
	} {
		t.Run("is refused with "+c.why, func(t *testing.T) {
			r := newResetWorld(t)
			c.setup(r)
			_, err := ResetProjects(t.Context(), r.pool, r.h, r.name, time.Now())
			if ce := refusal(err); ce == nil || ce.Code() != connect.CodeFailedPrecondition || ce.Message() != c.want {
				t.Errorf("err = %v, want %q", err, c.want)
			}
			if r.n("judging_entry") != 2 {
				t.Error("a refused reset removed projects")
			}
		})
	}

	t.Run("removes every project and the challenges they brought", func(t *testing.T) {
		r := newResetWorld(t)
		if _, err := DropRooms(t.Context(), r.pool, r.h, r.name); err != nil {
			t.Fatal(err)
		}
		got, err := ResetProjects(t.Context(), r.pool, r.h, r.name, time.Now())
		if err != nil || got != (ProjectsReset{Entries: 2, Challenges: 1}) {
			t.Fatalf("got %+v, %v", got, err)
		}
		// The groups stay, and the room link lock is open again.
		if labels := r.challengeLabels(r.h); len(labels) != 2 {
			t.Errorf("challenges = %q, want the two groups", labels)
		}
		if n := r.count(`SELECT count(*) FROM judging_config WHERE hackathon_id = $1 AND inventory_locked_at IS NULL AND claims_started_at IS NULL AND inventory_locked_by_id IS NULL`, r.h); n != 1 {
			t.Error("the inventory is still locked")
		}
	})
}

func TestDropRooms(t *testing.T) {
	t.Parallel()
	r := newResetWorld(t)
	r.schedule(false)
	_, err := DropRooms(t.Context(), r.pool, r.h, r.name)
	if ce := refusal(err); ce == nil || ce.Code() != connect.CodeFailedPrecondition || !strings.HasPrefix(ce.Message(), "The saved schedule seats projects in these rooms.") {
		t.Fatalf("with a saved schedule: err = %v", err)
	}
	r.exec(`DELETE FROM judging_schedule`)
	got, err := DropRooms(t.Context(), r.pool, r.h, r.name)
	if err != nil || got != (DroppedRooms{Rooms: 1, Announcements: 1}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if r.n("judging_building") != 1 {
		t.Error("the building went with the rooms")
	}
}

func TestResetSetup(t *testing.T) {
	t.Parallel()
	r := newResetWorld(t)
	_, err := ResetSetup(t.Context(), r.pool, r.h, r.name, time.Now())
	if ce := refusal(err); ce == nil || ce.Message() != "Rooms are tied to these challenges. Drop rooms before resetting setup." {
		t.Fatalf("with rooms: err = %v", err)
	}
	if _, err := DropRooms(t.Context(), r.pool, r.h, r.name); err != nil {
		t.Fatal(err)
	}
	r.exec(`UPDATE judging_challenge SET mode = 'remote', is_general = true, import_label_match = 'x' WHERE id = $1`, r.snow)

	got, err := ResetSetup(t.Context(), r.pool, r.h, r.name, time.Now())
	if err != nil || got != (SetupReset{Groups: 2, RubricItems: 1}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	// The plain challenge is at the top, scheduled and plain; the groups are new.
	var parent *string
	var mode string
	var general bool
	var match *string
	if err := r.pool.QueryRow(t.Context(), `SELECT parent_id, mode, is_general, import_label_match FROM judging_challenge WHERE id = $1`, r.snow).Scan(&parent, &mode, &general, &match); err != nil {
		t.Fatal(err)
	}
	if parent != nil || mode != "scheduled" || general || match != nil {
		t.Errorf("the challenge is %v %s %v %v", parent, mode, general, match)
	}
	if n := r.count(`SELECT count(*) FROM judging_challenge WHERE hackathon_id = $1 AND is_group AND id NOT IN ($2, $3)`, r.h, r.general, r.mlh); n != 2 {
		t.Errorf("%d new groups, want 2", n)
	}
	// Projects keep their opt-in, and every project is in the new General again.
	if n := r.count(`SELECT count(*) FROM judging_entry_challenge ec JOIN judging_challenge c ON c.id = ec.challenge_id WHERE ec.hackathon_id = $1 AND c.label = 'General'`, r.h); n != 2 {
		t.Errorf("%d projects in General, want 2", n)
	}
	if n := r.count(`SELECT count(*) FROM judging_entry_challenge WHERE hackathon_id = $1 AND challenge_id = $2 AND is_opt_in`, r.h, r.snow); n != 1 {
		t.Error("the opt-in was lost")
	}
	if r.n("judging_rubric_item") != 0 {
		t.Error("the rubric stayed")
	}
}

func TestResetLaunch(t *testing.T) {
	t.Parallel()
	r := newResetWorld(t)
	r.user("claimer2")
	r.member(r.h, r.portal, "p@example.test", new("claimer2"))
	got, err := ResetLaunch(t.Context(), r.pool, r.h, r.name, time.Now())
	if err != nil || got != (LaunchReset{ClaimLinks: 1, UnclaimedMembers: 1}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if n := r.count(`SELECT count(*) FROM judging_entry_member WHERE id = $1 AND user_id IS NULL AND claimed_at IS NULL`, r.claimed); n != 1 {
		t.Error("the Devpost claim stayed")
	}
	if n := r.count(`SELECT count(*) FROM judging_entry_member WHERE entry_id = $1 AND user_id IS NOT NULL`, r.portal); n != 1 {
		t.Error("a portal project's link was undone")
	}
	if n := r.count(`SELECT count(*) FROM judging_config WHERE hackathon_id = $1 AND NOT itinerary_published AND NOT emergency_mode AND claims_started_at IS NULL AND inventory_locked_at IS NOT NULL`, r.h); n != 1 {
		t.Error("the config was not put back, or lost its inventory lock")
	}
}

func TestResetAll(t *testing.T) {
	t.Parallel()
	r := newResetWorld(t)
	r.scored()
	r.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', 'Another') RETURNING id`, r.h)
	got, err := ResetAll(t.Context(), r.pool, r.h, r.name, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := (EverythingReset{Entries: 2, Challenges: 3, Rooms: 1, Judges: 2, Evaluations: 1, Drafts: 1, ScheduleDropped: true}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
	for _, table := range []string{"judging_entry", "judging_room", "judging_building", "judging_judge", "judging_schedule", "judging_rubric_item", "judging_announcement", "judging_placement"} {
		if n := r.n(table); n != 0 {
			t.Errorf("%s still has %d rows", table, n)
		}
	}
	// A new edition's state: the starter groups and a default config.
	if labels := r.challengeLabels(r.h); len(labels) != 2 {
		t.Errorf("challenges = %q, want the starter groups", labels)
	}
	if n := r.count(`SELECT count(*) FROM judging_config WHERE hackathon_id = $1 AND state = 'draft' AND inventory_locked_at IS NULL AND groups_initialized_at IS NOT NULL`, r.h); n != 1 {
		t.Error("the config is not a new edition's")
	}
	if n := r.count(`SELECT count(*) FROM hackathon WHERE id = $1`, r.h); n != 1 {
		t.Error("the edition itself went")
	}
}
