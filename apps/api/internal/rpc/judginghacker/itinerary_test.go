// ports: packages/api/src/routers/judging/hacker.ts (itinerary, feedback, searchProjects), packages/api/src/.internal-tests/evaluation-counts.test.ts (the hacker cases)
package judginghacker_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

func (r *rig) challenge(label, mode string, parent *string) string {
	return r.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, parent_id) VALUES ($1, $2, $3, $4) RETURNING id`, r.hack, label, mode, parent)
}

func (r *rig) enter(entry, challenge string) {
	r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, entry, challenge, r.hack)
}

func (r *rig) room(challenge, name string, building *string) string {
	return r.id(`INSERT INTO judging_room (hackathon_id, challenge_id, name, building_id) VALUES ($1, $2, $3, $4) RETURNING id`, r.hack, challenge, name, building)
}

func (r *rig) building(name string) *string {
	id := r.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, $2) RETURNING id`, r.hack, name)
	return &id
}

func (r *rig) appointment(schedule, entry, challenge, room string, startsAt, deadlineAt time.Time) string {
	return r.id(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7) RETURNING id`, schedule, r.hack, entry, challenge, room, startsAt, deadlineAt)
}

func (r *rig) schedule() string {
	return r.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, now() - interval '1 day', now() + interval '1 day') RETURNING id`, r.hack)
}

func (r *rig) rubric(kind, label string, order int) string {
	return r.id(`INSERT INTO judging_rubric_item (hackathon_id, kind, label, display_order) VALUES ($1, $2, $3, $4) RETURNING id`, r.hack, kind, label, order)
}

// evaluation is a judge's evaluation of the project, with a rating for each item.
func (r *rig) evaluation(entry, challenge string, rated ...string) string {
	judge := r.id(`INSERT INTO judging_judge (hackathon_id, kind, display_name) VALUES ($1, 'guest', $2) RETURNING id`, r.hack, fmt.Sprint("Judge ", counter.Add(1)))
	id := r.id(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id) VALUES ($1, $2, $3, $4) RETURNING id`, r.hack, judge, entry, challenge)
	for _, item := range rated {
		r.exec(`INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, 4)`, id, item)
	}
	return id
}

func (r *rig) respond(evaluation, item, value string, public bool) {
	r.exec(`INSERT INTO judging_evaluation_response (evaluation_id, item_id, value, is_public) VALUES ($1, $2, $3, $4)`, evaluation, item, value, public)
}

func (r *rig) itinerary(user string, entry *string) (*queryv1.JudgingHackerServiceItineraryResponse, error) {
	res, err := r.as(user).Itinerary(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceItineraryRequest{HackathonId: r.hack, EntryId: entry}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestItinerary(t *testing.T) {
	t.Parallel()
	t.Run("refuses a hacker who is not checked in", func(t *testing.T) {
		r := newRig(t)
		r.user("ada")
		_, err := r.itinerary("ada", nil)
		refused(t, "itinerary", err, connect.CodePermissionDenied, notCheckedIn)
	})

	t.Run("shows nothing for a hacker with no project", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		r.config("itinerary_published = true")
		got, err := r.itinerary("ada", nil)
		if err != nil || got.Entry != nil || !got.Published || got.Emergency || got.ServerNow == nil || len(got.Challenges)+len(got.Appointments)+len(got.Unscheduled) != 0 {
			t.Errorf("got %v, %v", got, err)
		}
	})

	// ada's project is in a scheduled challenge (with a sub-prize) and an unscheduled
	// one with two tables, one of them archived.
	setup := func(t *testing.T) (r *rig, entry, scheduled string) {
		t.Helper()
		r = newRig(t)
		r.hacker("ada")
		entry, _ = r.holds("ada", "Tide Pool")
		scheduled = r.challenge("General", "scheduled", nil)
		sub := r.challenge("Best Hack", "scheduled", &scheduled)
		walkup := r.challenge("Sponsor", "unscheduled", nil)
		remote := r.challenge("Remote", "remote", nil)
		for _, c := range []string{sub, walkup, remote} {
			r.enter(entry, c)
		}
		r.room(walkup, "Table 2", nil)
		r.room(walkup, "Table 1", r.building("Klaus"))
		r.exec(`UPDATE judging_room SET archived_at = now() WHERE name = 'Table 2'`)
		return r, entry, scheduled
	}

	t.Run("shows the challenges before the itinerary is published, and no times", func(t *testing.T) {
		r, entry, scheduled := setup(t)
		r.appointment(r.schedule(), entry, scheduled, r.room(scheduled, "Room A", nil), time.Now().Add(-time.Minute), time.Now().Add(time.Hour))
		got, err := r.itinerary("ada", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got.Published || got.Entry.GetId() != entry || got.Entry.GetTitle() != "Tide Pool" || len(got.Appointments) != 0 || len(got.Unscheduled) != 0 {
			t.Fatalf("got %v", got)
		}
		if len(got.Challenges) != 2 || got.Challenges[0].Label != "General" || got.Challenges[0].Children[0] != "Best Hack" || got.Challenges[1].Label != "Sponsor" {
			t.Errorf("the challenges, a remote one left out: %v", got.Challenges)
		}
	})

	t.Run("shows rooms, times and where each stands once published", func(t *testing.T) {
		r, entry, scheduled := setup(t)
		r.config("itinerary_published = true")
		schedule := r.schedule()
		starts, closes := time.Now().Add(-5*time.Minute), time.Now().Add(20*time.Minute)
		r.appointment(schedule, entry, scheduled, r.room(scheduled, "Room A", r.building("CULC")), starts, closes)
		got, err := r.itinerary("ada", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Appointments) != 1 {
			t.Fatalf("got %v", got)
		}
		a := got.Appointments[0]
		if a.Challenge != "General" || a.GetRoom() != "Room A" || a.GetBuilding() != "CULC" || a.Status != "pending" || a.StartsAt.AsTime().Sub(starts.UTC()).Abs() > time.Millisecond {
			t.Errorf("the appointment: %v", a)
		}
		if got.NextEndsAt == nil || !got.NextEndsAt.AsTime().After(closes) || got.Missed {
			t.Errorf("when grading next closes: %v, missed %v", got.NextEndsAt, got.Missed)
		}
		if len(got.Unscheduled) != 1 || len(got.Unscheduled[0].Rooms) != 1 || got.Unscheduled[0].Rooms[0].Name != "Table 1" || got.Unscheduled[0].Rooms[0].GetBuilding() != "Klaus" || got.Unscheduled[0].Judged {
			t.Errorf("the unscheduled challenge lists its live tables: %v", got.Unscheduled)
		}
	})

	t.Run("calls a presentation judged only once an evaluation holds every rating", func(t *testing.T) {
		r, entry, scheduled := setup(t)
		r.config("itinerary_published = true")
		impact, polish := r.rubric("rating", "Impact", 0), r.rubric("rating", "Polish", 1)
		r.appointment(r.schedule(), entry, scheduled, r.room(scheduled, "Room A", nil), time.Now().Add(-time.Hour), time.Now().Add(-30*time.Minute))

		got, err := r.itinerary("ada", nil)
		if err != nil || got.Appointments[0].Status != "missed" || !got.Missed {
			t.Fatalf("nobody judged it, and grading closed: %v, %v", got, err)
		}
		evaluation := r.evaluation(entry, scheduled, impact)
		if got, _ = r.itinerary("ada", nil); got.Appointments[0].Status != "incomplete" {
			t.Errorf("short of a rating: %v", got.Appointments[0].Status)
		}
		r.exec(`INSERT INTO judging_evaluation_rating (evaluation_id, item_id, value) VALUES ($1, $2, 5)`, evaluation, polish)
		if got, _ = r.itinerary("ada", nil); got.Appointments[0].Status != "complete" || got.Missed {
			t.Errorf("every rating in: %v", got.Appointments[0].Status)
		}
	})

	t.Run("lets a hacker look up only their own project, until emergency mode opens the lookup", func(t *testing.T) {
		r, _, _ := setup(t)
		r.hacker("grace")
		other := r.entry("Reef", 1)
		const own = "You can only see your own project's judging schedule."
		_, err := r.itinerary("grace", &other)
		refused(t, "no project of their own", err, connect.CodePermissionDenied, own)

		r.config("emergency_mode = true")
		_, err = r.itinerary("grace", &other)
		refused(t, "emergency, itinerary not published", err, connect.CodePermissionDenied, own)

		r.exec(`UPDATE judging_config SET itinerary_published = true WHERE hackathon_id = $1`, r.hack)
		got, err := r.itinerary("grace", &other)
		if err != nil || got.Entry.GetTitle() != "Reef" {
			t.Errorf("emergency lookup: %v, %v", got, err)
		}

		r.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, other)
		_, err = r.itinerary("grace", &other)
		refused(t, "a pulled project", err, connect.CodeNotFound, "That project is no longer in judging.")
	})
}

func TestFeedback(t *testing.T) {
	t.Parallel()
	feedback := func(r *rig, user string) (*queryv1.JudgingHackerServiceFeedbackResponse, error) {
		res, err := r.as(user).Feedback(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceFeedbackRequest{HackathonId: r.hack}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	t.Run("refuses a hacker who is not checked in, and offers nothing without a project", func(t *testing.T) {
		r := newRig(t)
		r.user("ada")
		_, err := feedback(r, "ada")
		refused(t, "not checked in", err, connect.CodePermissionDenied, notCheckedIn)
		r.hacker("grace")
		got, err := feedback(r, "grace")
		if err != nil || !got.Available || len(got.Items) != 0 {
			t.Errorf("got %v, %v", got, err)
		}
	})

	t.Run("shares only public answers from evaluations that hold every rating", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		entry, _ := r.holds("ada", "Tide Pool")
		general := r.challenge("General", "scheduled", nil)
		impact, polish := r.rubric("rating", "Impact", 0), r.rubric("rating", "Polish", 1)
		why, demo, blank := r.rubric("response", "Why", 2), r.rubric("response", "Demo", 3), r.rubric("response", "Notes", 4)

		whole := r.evaluation(entry, general, impact, polish)
		r.respond(whole, why, "  because  ", true)
		r.respond(whole, demo, "private to the judges", false)
		r.respond(whole, blank, "   ", true)
		short := r.evaluation(entry, general, impact)
		r.respond(short, why, "from an evaluation that placings do not count", true)
		r.evaluation(r.entry("Reef", 1), general, impact, polish)

		got, err := feedback(r, "ada")
		if err != nil || !got.Available || len(got.Items) != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
		item := got.Items[0]
		if item.Challenge != "General" || len(item.Responses) != 1 || item.Responses[0].Label != "Why" || item.Responses[0].Value != "because" {
			t.Errorf("the item: %v", item)
		}
		if strings.Contains(got.String(), "private") || strings.Contains(got.String(), "placings") {
			t.Errorf("a hidden answer leaked: %v", got)
		}
	})

	t.Run("is hidden in emergency mode", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		entry, _ := r.holds("ada", "Tide Pool")
		item := r.rubric("rating", "Impact", 0)
		whole := r.evaluation(entry, r.challenge("General", "scheduled", nil), item)
		r.respond(whole, r.rubric("response", "Why", 1), "because", true)
		r.config("emergency_mode = true")
		got, err := feedback(r, "ada")
		if err != nil || got.Available || len(got.Items) != 0 {
			t.Errorf("got %v, %v", got, err)
		}
	})
}

func TestSearchProjects(t *testing.T) {
	t.Parallel()
	search := func(r *rig, user, query string) (*queryv1.JudgingHackerServiceSearchProjectsResponse, error) {
		res, err := r.as(user).SearchProjects(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceSearchProjectsRequest{HackathonId: r.hack, Query: query}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	titles := func(res *queryv1.JudgingHackerServiceSearchProjectsResponse) []string {
		var out []string
		for _, p := range res.Items {
			out = append(out, p.Title)
		}
		return out
	}

	t.Run("opens only in emergency mode with the itinerary published", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		r.entry("Tide Pool", 1)
		const closed = "Project search opens only if organizers switch judging to emergency mode."
		_, err := search(r, "ada", "tide")
		refused(t, "normal mode", err, connect.CodePermissionDenied, closed)
		r.config("emergency_mode = true")
		_, err = search(r, "ada", "tide")
		refused(t, "itinerary not published", err, connect.CodePermissionDenied, closed)
		r.user("grace")
		_, err = search(r, "grace", "tide")
		refused(t, "not checked in", err, connect.CodePermissionDenied, notCheckedIn)
	})

	t.Run("finds live projects by title, whatever the case, and takes % and _ as text", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		r.config("emergency_mode = true, itinerary_published = true")
		r.entry("Tide Pool", 1)
		r.entry("100% Tidy", 1)
		r.entry("100x Tidy", 1)
		r.entry("Snake_case", 1)
		r.entry("Snakecase", 1)
		pulled := r.entry("Tidal Wave", 1)
		r.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, pulled)

		for query, want := range map[string][]string{
			"  TID ":       {"100% Tidy", "100x Tidy", "Tide Pool"},
			"0% t":         {"100% Tidy"},
			"snake_":       {"Snake_case"},
			"nothing like": nil,
		} {
			got, err := search(r, "ada", query)
			if err != nil || strings.Join(titles(got), "|") != strings.Join(want, "|") {
				t.Errorf("%q: got %v, %v, want %v", query, titles(got), err, want)
			}
		}
	})

	t.Run("returns at most 25, by title, and wants two characters", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		r.config("emergency_mode = true, itinerary_published = true")
		for i := range 30 {
			r.entry(fmt.Sprintf("Pool %02d", i), 1)
		}
		got, err := search(r, "ada", "pool")
		if err != nil || len(got.Items) != 25 || got.Items[0].Title != "Pool 00" || got.Items[24].Title != "Pool 24" {
			t.Errorf("got %v, %v", titles(got), err)
		}
		for _, bad := range []string{"p", " p ", strings.Repeat("p", 101)} {
			_, err = search(r, "ada", bad)
			refusedWith(t, "query "+bad, err, connect.CodeInvalidArgument)
		}
	})
}
