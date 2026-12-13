// ports: packages/api/src/services/judging/checklist.test.ts
package judging_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

func room(name, kind string, hasBuilding, hasLink bool) judging.ChecklistRoom {
	return judging.ChecklistRoom{Name: name, Kind: kind, HasBuilding: hasBuilding, HasLink: hasLink}
}

func ready() judging.ChecklistFacts {
	return judging.ChecklistFacts{
		DevpostEntries: 180, PortalEntries: 12, RatingItems: 4, GroupsInitialized: true,
		ScheduledRoots: []judging.ScheduledRoot{{Label: "General", Rooms: []judging.ChecklistRoom{
			room("Klaus 1116", "room", true, true), room("Klaus 1447", "room", true, true),
		}}},
		ScheduleSaved: true, State: "open", ClaimsStarted: true, ItineraryPublished: true,
	}
}

func item(t *testing.T, facts judging.ChecklistFacts, key string) judging.ChecklistItem {
	t.Helper()
	for _, i := range judging.BuildChecklist(facts) {
		if i.Key == key {
			return i
		}
	}
	t.Fatalf("no item %s", key)
	return judging.ChecklistItem{}
}

func TestBuildChecklist(t *testing.T) {
	t.Parallel()
	t.Run("lists every step, in order, done when everything is in place", func(t *testing.T) {
		items := judging.BuildChecklist(ready())
		var keys []string
		for _, i := range items {
			keys = append(keys, i.Key)
			if !i.Done {
				t.Errorf("%s is not done", i.Key)
			}
		}
		if want := []string{"projects", "rubric", "rooms", "schedule", "open", "claims", "itinerary"}; !slices.Equal(keys, want) {
			t.Errorf("keys: %v", keys)
		}
		if got, want := item(t, ready(), "projects").Hint, "192 projects: 180 from Devpost, 12 from portal submissions."; got != want {
			t.Errorf("got %q", got)
		}
		if got, want := item(t, ready(), "rooms").Hint, "2 rooms across 1 scheduled challenge, each with a building and a QR link."; got != want {
			t.Errorf("got %q", got)
		}
	})

	t.Run("counts tables apart from rooms", func(t *testing.T) {
		facts := ready()
		sponsor := ready().ScheduledRoots[0]
		sponsor.Label = "Sponsor"
		facts.ScheduledRoots = []judging.ScheduledRoot{
			{Label: "General", Rooms: []judging.ChecklistRoom{room("Table 1", "table", true, true), room("Table 2", "table", true, true), room("Table 3", "table", true, true)}},
			sponsor,
		}
		if got, want := item(t, facts, "rooms").Hint, "2 rooms and 3 tables across 2 scheduled challenges, each with a building and a QR link."; got != want {
			t.Errorf("got %q", got)
		}
	})

	t.Run("starts with nothing done on a new edition", func(t *testing.T) {
		fresh := judging.ChecklistFacts{State: "draft"}
		for _, i := range judging.BuildChecklist(fresh) {
			// Rooms and claims are vacuously satisfied with no projects, but an empty
			// edition is not partly ready: they wait for projects like everything else.
			if i.Done {
				t.Errorf("%s is done on an empty edition", i.Key)
			}
		}
		if !strings.Contains(item(t, fresh, "rubric").Hint, "starter groups") ||
			!strings.HasPrefix(item(t, fresh, "rooms").Hint, "Waits for projects") ||
			!strings.HasPrefix(item(t, fresh, "claims").Hint, "Waits for projects") {
			t.Errorf("hints: %+v", judging.BuildChecklist(fresh))
		}
	})

	t.Run("asks for a rating once the groups exist", func(t *testing.T) {
		facts := ready()
		facts.RatingItems = 0
		if got := item(t, facts, "rubric"); got.Done || got.Hint != "Add at least one rating question to the rubric." {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("names the first scheduled challenge or room that is not ready", func(t *testing.T) {
		noRoom := ready()
		noRoom.ScheduledRoots = append(noRoom.ScheduledRoots, judging.ScheduledRoot{Label: "Best Use of Snowflake"})
		if got := item(t, noRoom, "rooms"); got.Done || got.Hint != "Best Use of Snowflake has no room or table. Add one on the Rooms tab." {
			t.Errorf("got %+v", got)
		}

		noBuilding := ready()
		noBuilding.ScheduledRoots = []judging.ScheduledRoot{{Label: "General", Rooms: []judging.ChecklistRoom{room("Klaus 1116", "room", true, false), room("Annex", "room", false, true)}}}
		// A missing building comes first: the schedule cannot be built without it.
		if got := item(t, noBuilding, "rooms").Hint; !strings.HasPrefix(got, "Annex has no building") {
			t.Errorf("got %q", got)
		}

		noLink := ready()
		noLink.ScheduledRoots = []judging.ScheduledRoot{{Label: "General", Rooms: []judging.ChecklistRoom{room("Klaus 1116", "room", true, false)}}}
		if got, want := item(t, noLink, "rooms").Hint, "Klaus 1116 has no QR link. Generate one on the Rooms tab."; got != want {
			t.Errorf("got %q", got)
		}
	})

	t.Run("treats claims as done when every project came from the portal", func(t *testing.T) {
		portalOnly := ready()
		portalOnly.DevpostEntries, portalOnly.PortalEntries, portalOnly.ClaimsStarted = 0, 40, false
		if !item(t, portalOnly, "claims").Done {
			t.Error("claims are done")
		}
		// With projects but none scheduled yet, rooms are genuinely not needed.
		portalOnly.ScheduledRoots = nil
		if got := item(t, portalOnly, "rooms"); !got.Done || !strings.Contains(got.Hint, "no room or table is needed") {
			t.Errorf("got %+v", got)
		}
		notStarted := ready()
		notStarted.ClaimsStarted = false
		if got := item(t, notStarted, "claims"); got.Done || !strings.Contains(got.Hint, "claim links") {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("says when judging was closed rather than never opened", func(t *testing.T) {
		facts := ready()
		facts.State = "closed"
		if got := item(t, facts, "open"); got.Done || !strings.Contains(got.Hint, "closed. Reopen") {
			t.Errorf("got %+v", got)
		}
	})
}

func TestStateChangeProblem(t *testing.T) {
	t.Parallel()
	problem := func(from, to string, ratings int32, evaluations bool) string {
		return judging.StateChangeProblem(from, to, ratings, evaluations)
	}

	for _, c := range [][2]string{{"draft", "open"}, {"open", "closed"}, {"closed", "open"}, {"open", "open"}} {
		if got := problem(c[0], c[1], 3, false); got != "" {
			t.Errorf("allows %s to %s: %q", c[0], c[1], got)
		}
	}
	if got := problem("draft", "open", 0, false); !strings.Contains(got, "rating question") {
		t.Errorf("needs a rating question to open: %q", got)
	}
	if got := problem("draft", "closed", 3, false); !strings.Contains(got, "not been opened") {
		t.Errorf("cannot close what was never opened: %q", got)
	}
	if problem("open", "draft", 3, false) != "" || problem("closed", "draft", 3, false) != "" {
		t.Error("goes back to draft before anyone scores")
	}
	if got := problem("closed", "draft", 3, true); !strings.Contains(got, "cannot go back to draft") {
		t.Errorf("goes back to draft only before anyone scores: %q", got)
	}
}

func TestRubricLockReason(t *testing.T) {
	t.Parallel()
	if got := judging.RubricLockReason("draft", false, false); got != "" {
		t.Errorf("editable in draft with nothing saved: %q", got)
	}
	if got := judging.RubricLockReason("open", false, false); !strings.Contains(got, "opened") {
		t.Errorf("locks once judging opens: %q", got)
	}
	if got := judging.RubricLockReason("draft", false, true); !strings.Contains(got, "scored") {
		t.Errorf("locks once scores exist: %q", got)
	}
	if got := judging.RubricLockReason("draft", true, false); !strings.Contains(got, "schedule is saved") {
		t.Errorf("locks once a schedule is saved: %q", got)
	}
}

func TestReadChecklistFacts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	hackathon := w.hackathon()

	// An empty edition: the config is made, and nothing is there.
	got, err := judging.ReadChecklistFacts(ctx, w.pool, hackathon)
	if want := (judging.ChecklistFacts{State: "draft"}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, %v\nwant %+v", got, err, want)
	}

	mongo := w.challenge(hackathon, "Best use of MongoDB", "scheduled", nil)
	general := w.challenge(hackathon, "General", "scheduled", nil)
	child := w.challenge(hackathon, "Atlas bonus", "scheduled", &mongo)
	remote := w.challenge(hackathon, "Online", "remote", nil)
	empty := w.challenge(hackathon, "Nobody entered", "scheduled", nil)
	_ = empty

	devpost, portal, pulled := w.entry(hackathon, "A", 2), w.entry(hackathon, "B", 2), w.entry(hackathon, "C", 2)
	w.exec(`UPDATE judging_entry SET source = 'portal' WHERE id = $1`, portal)
	w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, pulled)
	for _, e := range []struct{ entry, challenge string }{{devpost, general}, {devpost, mongo}, {portal, general}, {pulled, mongo}, {devpost, child}, {devpost, remote}} {
		w.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, e.entry, e.challenge, hackathon)
	}

	building := w.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, 'Klaus') RETURNING id`, hackathon)
	klaus := w.room(hackathon, general, "Klaus 1116")
	w.exec(`UPDATE judging_room SET building_id = $2 WHERE id = $1`, klaus, building)
	w.link(hackathon, klaus)
	w.exec(`INSERT INTO judging_room_link (hackathon_id, room_id, revoked_at) VALUES ($1, $2, now())`, hackathon, klaus)
	table := w.room(hackathon, general, "Table 1")
	w.exec(`UPDATE judging_room SET kind = 'table', display_order = 1 WHERE id = $1`, table)
	archived := w.room(hackathon, general, "Old room")
	w.exec(`UPDATE judging_room SET archived_at = now() WHERE id = $1`, archived)

	w.exec(`INSERT INTO judging_rubric_item (hackathon_id, kind, label) VALUES ($1, 'rating', 'Impact'), ($1, 'rating', 'Craft'), ($1, 'text', 'Notes')`, hackathon)
	w.exec(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, now(), now() + interval '1 day')`, hackathon)
	w.exec(`UPDATE judging_config SET state = 'open', groups_initialized_at = now(), claims_started_at = now(), itinerary_published = true WHERE hackathon_id = $1`, hackathon)

	got, err = judging.ReadChecklistFacts(ctx, w.pool, hackathon)
	want := judging.ChecklistFacts{
		DevpostEntries: 1, PortalEntries: 1, RatingItems: 2, GroupsInitialized: true,
		// By label, a challenge needs a live project in it, and the archived room and
		// the other challenges' rooms are left out.
		ScheduledRoots: []judging.ScheduledRoot{
			{Label: "Best use of MongoDB", Rooms: []judging.ChecklistRoom{}},
			{Label: "General", Rooms: []judging.ChecklistRoom{room("Klaus 1116", "room", true, true), room("Table 1", "table", false, false)}},
		},
		ScheduleSaved: true, State: "open", ClaimsStarted: true, ItineraryPublished: true,
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v\nwant %+v", got, err, want)
	}
}
