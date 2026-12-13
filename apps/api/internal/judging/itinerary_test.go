// ports: packages/api/src/services/judging/itinerary.test.ts
package judging_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

func challenge(id string, edit func(*dbq.JudgingChallenge)) dbq.JudgingChallenge {
	c := dbq.JudgingChallenge{ID: id, Label: id, Mode: "scheduled"}
	if edit != nil {
		edit(&c)
	}
	return c
}

var itineraryChallenges = []dbq.JudgingChallenge{
	challenge("general", func(c *dbq.JudgingChallenge) { c.Label, c.DisplayOrder = "General", 0 }),
	challenge("mlh", func(c *dbq.JudgingChallenge) { c.Label, c.Mode, c.DisplayOrder = "MLH Challenges", "unscheduled", 2 }),
	challenge("mongo", func(c *dbq.JudgingChallenge) { c.Label, c.ParentID = "Best use of MongoDB", ptr("mlh") }),
	challenge("cloud", func(c *dbq.JudgingChallenge) { c.Label, c.ParentID = "Best use of Cloudflare", ptr("mlh") }),
	challenge("sponsor", func(c *dbq.JudgingChallenge) { c.Label, c.DisplayOrder = "Sponsor Prize", 1 }),
	challenge("online", func(c *dbq.JudgingChallenge) { c.Label, c.Mode = "Online Judging", "remote" }),
}

func itineraryRoom(id string, edit func(*judging.ItineraryRoom)) judging.ItineraryRoom {
	r := judging.ItineraryRoom{ID: id, ChallengeID: "general", Name: id, Kind: "room", Building: ptr("Klaus")}
	if edit != nil {
		edit(&r)
	}
	return r
}

func minute(m int) time.Time { return time.Date(2027, 2, 8, 15, m, 0, 0, time.UTC) }

// Grading closes 15s past a deadline.
func closes(m int) time.Time { return minute(m).Add(15 * time.Second) }

func slot(id, challenge, room string, start int) judging.ItineraryAppointment {
	return judging.ItineraryAppointment{ID: id, ChallengeID: challenge, RoomID: room, StartsAt: minute(start), DeadlineAt: minute(start + 8), EndsAt: minute(start + 10)}
}

func rated(judge, challenge string, appointment *string, complete bool) judging.Evaluation {
	return judging.Evaluation{JudgeID: judge, ChallengeID: challenge, AppointmentID: appointment, RatingsComplete: complete}
}

func TestVisibleChallenges(t *testing.T) {
	t.Parallel()
	got := judging.VisibleChallenges(itineraryChallenges, []string{"online", "mongo", "mlh", "general", "sponsor", "general"})
	want := []judging.VisibleChallenge{
		{ID: "general", Label: "General", Mode: "scheduled", Children: []string{}},
		{ID: "sponsor", Label: "Sponsor Prize", Mode: "scheduled", Children: []string{}},
		// A child is judged the way its root is.
		{ID: "mlh", Label: "MLH Challenges", Mode: "unscheduled", Children: []string{"Best use of MongoDB"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("groups under roots, drops remote, keeps display order:\n got %+v\nwant %+v", got, want)
	}

	got = judging.VisibleChallenges(itineraryChallenges, []string{"cloud"})
	want = []judging.VisibleChallenge{{ID: "mlh", Label: "MLH Challenges", Mode: "unscheduled", Children: []string{"Best use of Cloudflare"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("shows a root reached only through a child:\n got %+v\nwant %+v", got, want)
	}
}

func TestEvaluationsForAppointment(t *testing.T) {
	t.Parallel()
	evaluations := []judging.Evaluation{
		rated("a", "general", ptr("s1"), true),
		rated("b", "general", nil, true),
		rated("c", "general", ptr("s9"), true),
		rated("d", "sponsor", nil, true),
	}
	var judges []string
	for _, e := range judging.EvaluationsForAppointment("s1", "general", evaluations, itineraryChallenges) {
		judges = append(judges, e.JudgeID)
	}
	if want := []string{"a", "b"}; !slices.Equal(judges, want) {
		t.Errorf("takes evaluations of the slot and untimed ones in its challenge tree: got %v", judges)
	}
}

func TestBuildItinerary(t *testing.T) {
	t.Parallel()
	rooms := []judging.ItineraryRoom{
		itineraryRoom("r1", func(r *judging.ItineraryRoom) { r.Name = "Room 1" }),
		itineraryRoom("r2", func(r *judging.ItineraryRoom) { r.Name, r.ChallengeID, r.Building = "Room 2", "sponsor", ptr("CULC") }),
		itineraryRoom("m1", func(r *judging.ItineraryRoom) {
			r.Name, r.Kind, r.ChallengeID, r.DisplayOrder = "MLH Table", "table", "mlh", 1
		}),
		itineraryRoom("m0", func(r *judging.ItineraryRoom) { r.Name, r.ChallengeID, r.Building = "MLH Booth", "mlh", nil }),
		itineraryRoom("m9", func(r *judging.ItineraryRoom) { r.Name, r.ChallengeID, r.Archived = "Old Table", "mlh", true }),
	}
	build := func(now time.Time, evaluations ...judging.Evaluation) judging.Itinerary {
		return judging.BuildItinerary(judging.ItineraryInput{
			Challenges:        itineraryChallenges,
			EntryChallengeIDs: []string{"general", "sponsor", "mlh", "mongo", "online"},
			Rooms:             rooms,
			Appointments:      []judging.ItineraryAppointment{slot("s2", "sponsor", "r2", 30), slot("s1", "general", "r1", 0), slot("s3", "online", "r1", 60)},
			Evaluations:       evaluations,
			Now:               now,
		})
	}

	t.Run("lists appointments in time order with room, building and status", func(t *testing.T) {
		it := build(minute(5))
		if len(it.Appointments) != 2 {
			t.Fatalf("appointments: %+v", it.Appointments)
		}
		first, second := it.Appointments[0], it.Appointments[1]
		if first.ID != "s1" || first.Challenge != "General" || *first.Room != "Room 1" || *first.Building != "Klaus" || first.Status != judging.StatusPending {
			t.Errorf("first: %+v", first)
		}
		if second.ID != "s2" || second.Challenge != "Sponsor Prize" || *second.Room != "Room 2" || *second.Building != "CULC" || second.Status != judging.StatusFuture {
			t.Errorf("second: %+v", second)
		}
		// Remote judging never reaches hackers.
		if it.Missed || it.NextEndsAt == nil || !it.NextEndsAt.Equal(closes(8)) {
			t.Errorf("missed %v, next ends %v", it.Missed, it.NextEndsAt)
		}
	})

	t.Run("flags a missed slot and points the refetch at the next close", func(t *testing.T) {
		it := build(minute(9))
		if it.Appointments[0].Status != judging.StatusMissed || !it.Missed || it.NextEndsAt == nil || !it.NextEndsAt.Equal(closes(38)) {
			t.Errorf("got %+v", it)
		}
		if got := build(minute(45)).NextEndsAt; got != nil {
			t.Errorf("nothing left to close: %v", got)
		}
	})

	t.Run("marks a slot complete once its judges submit", func(t *testing.T) {
		it := build(minute(12), rated("j1", "general", ptr("s1"), true))
		if it.Appointments[0].Status != judging.StatusComplete || it.Missed {
			t.Errorf("got %+v", it)
		}
	})

	t.Run("keeps a slot incomplete while an evaluation lacks a rating", func(t *testing.T) {
		it := build(minute(12), rated("j1", "general", ptr("s1"), false))
		if it.Appointments[0].Status != judging.StatusIncomplete {
			t.Errorf("got %+v", it)
		}
	})

	t.Run("lists unscheduled challenges with their live rooms and whether judged", func(t *testing.T) {
		pending := build(minute(5))
		want := []judging.UnscheduledChallengeView{{
			ChallengeID: "mlh", Challenge: "MLH Challenges", Children: []string{"Best use of MongoDB"},
			Rooms: []judging.ItineraryRoomView{{Name: "MLH Booth", Kind: "room"}, {Name: "MLH Table", Kind: "table", Building: ptr("Klaus")}},
		}}
		if !reflect.DeepEqual(pending.Unscheduled, want) {
			t.Errorf("got %+v\nwant %+v", pending.Unscheduled, want)
		}
		if judged := build(minute(5), rated("j1", "mlh", nil, true)); !judged.Unscheduled[0].Judged {
			t.Error("judged")
		}
		if unrated := build(minute(5), rated("j1", "mlh", nil, false)); unrated.Unscheduled[0].Judged {
			t.Error("an evaluation short of a rating is not judged")
		}
	})
}

func TestGroupFeedback(t *testing.T) {
	t.Parallel()
	got := judging.GroupFeedback(
		[]judging.FeedbackEvaluation{
			{ID: "e2", ChallengeID: "sponsor", SubmittedAt: minute(40)},
			{ID: "e1", ChallengeID: "general", SubmittedAt: minute(30)},
			{ID: "e3", ChallengeID: "general", SubmittedAt: minute(5)},
			{ID: "e4", ChallengeID: "general", SubmittedAt: minute(50)},
			{ID: "e5", ChallengeID: "gone", SubmittedAt: minute(55)},
		},
		[]judging.FeedbackResponse{
			{EvaluationID: "e1", Label: "Next steps", DisplayOrder: 2, Value: " Ship it "},
			{EvaluationID: "e1", Label: "Strengths", DisplayOrder: 1, Value: "Clear demo"},
			{EvaluationID: "e2", Label: "Strengths", DisplayOrder: 1, Value: "Great API use"},
			{EvaluationID: "e3", Label: "Strengths", DisplayOrder: 1, Value: "Bold idea"},
			{EvaluationID: "e4", Label: "Strengths", DisplayOrder: 1, Value: "   "},
			{EvaluationID: "e5", Label: "Strengths", DisplayOrder: 1, Value: "From a challenge that is gone"},
		},
		itineraryChallenges,
	)
	want := []judging.FeedbackItem{
		// A challenge no longer in the list sorts as order 0 with no label, and reads
		// "Judging", ahead of General by label.
		{Challenge: "Judging", Responses: []judging.FeedbackAnswer{{Label: "Strengths", Value: "From a challenge that is gone"}}},
		{Challenge: "General", Responses: []judging.FeedbackAnswer{{Label: "Strengths", Value: "Bold idea"}}},
		{Challenge: "General", Responses: []judging.FeedbackAnswer{{Label: "Strengths", Value: "Clear demo"}, {Label: "Next steps", Value: "Ship it"}}},
		{Challenge: "Sponsor Prize", Responses: []judging.FeedbackAnswer{{Label: "Strengths", Value: "Great API use"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("orders by challenge then arrival, and drops blank answers:\n got %+v\nwant %+v", got, want)
	}
}
