// ports: packages/api/src/routers/judging/results.ts (appointmentResults, evaluationAudit, revisions)
package judgingresults_test

import (
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

// slot is one presentation of one project, with a rubric of two ratings and two written
// questions (one the team may read, one it may not) and four judges.
type slot struct {
	*rig
	h, challenge, entry, appointment, room string
	impact, craft, feedback, notes         string
	ada, bo, cy, di                        string
	admin                                  queryv1connect.JudgingResultsServiceClient
}

var (
	slotStart = time.Date(2027, 2, 6, 10, 0, 0, 0, time.UTC)
	// slotDeadline is long before the clock, so a draft with this deadline is due.
	slotDeadline = slotStart.Add(8 * time.Minute)
)

func newSlot(t *testing.T) *slot {
	t.Helper()
	r := newRig(t)
	s := &slot{rig: r, h: r.hackathon("Hacklytics 2027"), admin: r.organiser("organizer")}
	r.exec(`INSERT INTO judging_config (hackathon_id, state) VALUES ($1, 'open')`, s.h)
	s.challenge = r.challenge(s.h, "General", 0)
	s.entry = r.entry(s.h, "Tidewater")
	r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, s.entry, s.challenge, s.h)
	s.impact, s.craft = r.ratingItem(s.h, "Impact", 0), r.ratingItem(s.h, "Craft", 1)
	s.feedback, s.notes = r.responseItem(s.h, "Feedback", 2), r.responseItem(s.h, "Private notes", 3)
	building := r.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, 'Klaus') RETURNING id`, s.h)
	s.room = r.id(`INSERT INTO judging_room (hackathon_id, challenge_id, building_id, name) VALUES ($1, $2, $3, 'Room 1') RETURNING id`, s.h, s.challenge, building)
	schedule := r.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, $2, $3) RETURNING id`, s.h, slotStart, slotStart.Add(4*time.Hour))
	s.appointment = s.book(schedule, s.entry, s.room)
	s.ada, s.bo, s.cy, s.di = r.judge(s.h, "Ada"), r.judge(s.h, "bo"), r.judge(s.h, "Cy"), r.judge(s.h, "Di")
	return s
}

func (s *slot) book(schedule, entry, room string) string {
	return s.id(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $7) RETURNING id`,
		schedule, s.h, entry, s.challenge, room, slotStart, slotDeadline)
}

// respond writes a judge's answer to a written question.
func (s *slot) respond(evaluation, item, value string, public bool) {
	s.exec(`INSERT INTO judging_evaluation_response (evaluation_id, item_id, value, is_public) VALUES ($1, $2, $3, $4)`, evaluation, item, value, public)
}

func (s *slot) results(appointment string) (*queryv1.JudgingResultsServiceAppointmentResultsResponse, error) {
	s.t.Helper()
	res, err := s.admin.AppointmentResults(s.t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceAppointmentResultsRequest{HackathonId: s.h, AppointmentId: appointment}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestAppointmentResultsShowsEachJudgeByNameAndOnlyACountedGradesAnswers(t *testing.T) {
	s := newSlot(t)
	// Ada rated every item and wrote both answers. bo rated one of two and was
	// submitted at the deadline. Cy is still typing. Ada has a stale draft too.
	adaEvaluation := s.evaluation(s.h, s.ada, s.entry, s.challenge, &s.appointment, map[string]int{s.impact: 4, s.craft: 5})
	s.respond(adaEvaluation, s.feedback, "Great demo", true)
	s.respond(adaEvaluation, s.notes, "Weak slides", false)
	boEvaluation := s.evaluation(s.h, s.bo, s.entry, s.challenge, &s.appointment, map[string]int{s.impact: 2})
	s.exec(`UPDATE judging_evaluation SET is_complete = false, auto_submitted_at = $2 WHERE id = $1`, boEvaluation, slotDeadline)
	s.respond(boEvaluation, s.feedback, "Unfinished", true)
	for _, judge := range []string{s.ada, s.cy} {
		s.exec(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses) VALUES ($1, $2, $3, $4, $5, '{}', '{}')`, s.h, judge, s.entry, s.challenge, s.appointment)
	}

	res, err := s.results(s.appointment)
	if err != nil {
		t.Fatal(err)
	}
	a := res.Appointment
	if a.Id != s.appointment || a.EntryId != s.entry || a.ChallengeId != s.challenge || a.Title != "Tidewater" || a.Challenge != "General" ||
		a.Room != "Room 1" || a.Building == nil || *a.Building != "Klaus" || !a.StartsAt.AsTime().Equal(slotStart) || !a.EndsAt.AsTime().Equal(slotDeadline) {
		t.Errorf("appointment = %v", a)
	}
	// By name as localeCompare reads it: Ada, bo, Cy (case does not come first).
	if len(res.Judges) != 3 || res.Judges[0].JudgeName != "Ada" || res.Judges[1].JudgeName != "bo" || res.Judges[2].JudgeName != "Cy" {
		t.Fatalf("judges = %v", res.Judges)
	}

	ada := res.Judges[0]
	if ada.Status != "complete" || !ada.Counted || ada.AutoSubmitted || ada.EvaluationId == nil || *ada.EvaluationId != adaEvaluation || ada.Kind != "guest" ||
		ada.Score == nil || *ada.Score != 4.5 || len(ada.Ratings) != 2 || len(ada.Responses) != 2 {
		t.Fatalf("Ada = %v", ada)
	}
	// In the rubric's order, with the labels.
	if r := ada.Ratings; r[0].Label != "Impact" || r[0].Value != 4 || r[1].Label != "Craft" || r[1].Value != 5 || r[0].ItemId != s.impact {
		t.Errorf("Ada's ratings = %v", r)
	}
	if r := ada.Responses; r[0].Label != "Feedback" || r[0].Value != "Great demo" || !r[0].IsPublic || r[1].Label != "Private notes" || r[1].IsPublic {
		t.Errorf("Ada's responses = %v", r)
	}

	bo := res.Judges[1]
	if bo.Status != "incomplete" || bo.Counted || !bo.AutoSubmitted || bo.Score != nil || len(bo.Ratings) != 0 || len(bo.Responses) != 0 || bo.EvaluationId == nil {
		t.Errorf("bo = %v, want an uncounted grade with nothing shown", bo)
	}
	cy := res.Judges[2]
	if cy.Status != "drafting" || cy.Counted || cy.EvaluationId != nil || cy.Score != nil || cy.AutoSubmitted || cy.UpdatedAt == nil {
		t.Errorf("Cy = %v", cy)
	}

	if res.Average == nil || *res.Average != 4.5 || res.CountedCount != 1 || res.HasResultsElsewhere {
		t.Errorf("average %v of %d counted, elsewhere %v", res.Average, res.CountedCount, res.HasResultsElsewhere)
	}
}

func TestAppointmentResultsAveragesTheCountedJudgesAndFindsGradesOutsideTheSlot(t *testing.T) {
	s := newSlot(t)
	s.evaluation(s.h, s.ada, s.entry, s.challenge, &s.appointment, map[string]int{s.impact: 4, s.craft: 5})
	s.evaluation(s.h, s.bo, s.entry, s.challenge, &s.appointment, map[string]int{s.impact: 2, s.craft: 3})

	res, err := s.results(s.appointment)
	if err != nil {
		t.Fatal(err)
	}
	if res.Average == nil || *res.Average != 3.5 || res.CountedCount != 2 || res.HasResultsElsewhere {
		t.Errorf("average %v of %d counted, elsewhere %v; want (4.5 + 2.5) / 2 = 3.5", res.Average, res.CountedCount, res.HasResultsElsewhere)
	}

	// An untimed visit of the same project and challenge is results elsewhere. Another
	// project's grade is not.
	s.evaluation(s.h, s.cy, s.entry, s.challenge, nil, map[string]int{s.impact: 3})
	if res, _ = s.results(s.appointment); !res.HasResultsElsewhere {
		t.Error("an untimed grade of the project is not results elsewhere")
	}
	s.exec(`DELETE FROM judging_evaluation WHERE judge_id = $1`, s.cy)
	other := s.entry2("Other")
	s.evaluation(s.h, s.cy, other, s.challenge, nil, map[string]int{s.impact: 3})
	if res, _ = s.results(s.appointment); res.HasResultsElsewhere {
		t.Error("another project's grade is results elsewhere")
	}
}

func (s *slot) entry2(title string) string {
	id := s.rig.entry(s.h, title)
	s.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, id, s.challenge, s.h)
	return id
}

func TestAppointmentResultsOfASlotNobodyGradedHasNoAverage(t *testing.T) {
	s := newSlot(t)
	res, err := s.results(s.appointment)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Judges) != 0 || res.Average != nil || res.CountedCount != 0 || res.HasResultsElsewhere || res.Appointment == nil {
		t.Errorf("res = %v", res)
	}
	// A room outside any building has none to name.
	s.exec(`UPDATE judging_room SET building_id = NULL WHERE id = $1`, s.room)
	if res, _ = s.results(s.appointment); res.Appointment.Building != nil {
		t.Errorf("building = %q", *res.Appointment.Building)
	}
}

func TestAppointmentResultsSubmitsADraftPastItsDeadlineBeforeReading(t *testing.T) {
	s := newSlot(t)
	rpctest.User(t, s.pool, "eve")
	eve := s.id(`INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', 'eve', 'Eve') RETURNING id`, s.h)
	s.exec(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses, deadline_at) VALUES ($1, $2, $3, $4, $5, $6::jsonb, '{}', $7)`,
		s.h, eve, s.entry, s.challenge, s.appointment, fmt.Sprintf(`{%q: 5, %q: 3}`, s.impact, s.craft), slotDeadline)

	res, err := s.results(s.appointment)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Judges) != 1 || res.Judges[0].JudgeName != "Eve" {
		t.Fatalf("judges = %v", res.Judges)
	}
	if j := res.Judges[0]; !j.AutoSubmitted || !j.Counted || j.EvaluationId == nil || j.Score == nil || *j.Score != 4 || j.Status == "drafting" {
		t.Errorf("Eve = %v, want her draft submitted at the deadline and counted", j)
	}
	if n := s.count(`SELECT count(*) FROM judging_evaluation_draft`); n != 0 {
		t.Errorf("%d drafts left", n)
	}
}

func TestAppointmentResultsOfASlotThatIsNotInTheEdition(t *testing.T) {
	s := newSlot(t)
	const message = "That appointment is not in the saved schedule any more."
	_, err := s.results(uuidOf(9))
	refused(t, "an unknown appointment", err, connect.CodeNotFound, message)

	// Another edition's appointment is not this one's.
	other := s.hackathon("Hacklytics 2026")
	_, err = s.admin.AppointmentResults(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceAppointmentResultsRequest{HackathonId: other, AppointmentId: s.appointment}))
	refused(t, "another edition's appointment", err, connect.CodeNotFound, message)
}

func audit(t *testing.T, c queryv1connect.JudgingResultsServiceClient, hackathon string, entry *string) []*queryv1.JudgingResultsServiceAuditedEvaluation {
	t.Helper()
	res, err := c.EvaluationAudit(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceEvaluationAuditRequest{HackathonId: hackathon, EntryId: entry}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

func TestEvaluationAuditListsEveryEvaluationNewestFirstWithItsScore(t *testing.T) {
	s := newSlot(t)
	second := s.entry2("Second")
	first := s.evaluation(s.h, s.ada, s.entry, s.challenge, &s.appointment, map[string]int{s.impact: 4, s.craft: 5})
	short := s.evaluation(s.h, s.bo, s.entry, s.challenge, nil, map[string]int{s.impact: 2})
	last := s.evaluation(s.h, s.cy, second, s.challenge, nil, map[string]int{s.impact: 1, s.craft: 2})
	s.exec(`UPDATE judging_evaluation SET updated_at = $2, revision = 3 WHERE id = $1`, first, slotStart.Add(time.Hour))
	s.exec(`UPDATE judging_evaluation SET updated_at = $2, is_complete = false, auto_submitted_at = $2 WHERE id = $1`, short, slotStart.Add(2*time.Hour))
	s.exec(`UPDATE judging_evaluation SET updated_at = $2 WHERE id = $1`, last, slotStart.Add(3*time.Hour))
	// Another edition's evaluation is not listed.
	other := s.hackathon("Hacklytics 2026")
	otherChallenge := s.rig.challenge(other, "General", 0)
	s.evaluation(other, s.judge(other, "Zed"), s.rig.entry(other, "Elsewhere"), otherChallenge, nil, nil)

	items := audit(t, s.admin, s.h, nil)
	if len(items) != 3 || items[0].Id != last || items[1].Id != short || items[2].Id != first {
		t.Fatalf("items = %v, want newest first", items)
	}
	l := items[0]
	if l.EntryId != second || l.Title != "Second" || l.ChallengeId != s.challenge || l.Challenge != "General" || l.JudgeId != s.cy || l.JudgeName != "Cy" || l.Kind != "guest" ||
		l.Score == nil || *l.Score != 1.5 || !l.Counted || l.AutoSubmitted || l.AutoSubmittedAt != nil || l.AppointmentId != nil || !l.IsComplete || l.Revision != 1 {
		t.Errorf("newest = %v", l)
	}
	// One rating of two: a score from what it holds, but placings do not count it.
	if sh := items[1]; sh.Score == nil || *sh.Score != 2 || sh.Counted || !sh.AutoSubmitted || sh.AutoSubmittedAt == nil || sh.IsComplete {
		t.Errorf("short = %v", sh)
	}
	if f := items[2]; f.AppointmentId == nil || *f.AppointmentId != s.appointment || f.Revision != 3 || !f.UpdatedAt.AsTime().Equal(slotStart.Add(time.Hour)) || f.SubmittedAt == nil {
		t.Errorf("first = %v", f)
	}

	// One project's, when asked.
	if items := audit(t, s.admin, s.h, &second); len(items) != 1 || items[0].Id != last {
		t.Errorf("filtered = %v", items)
	}
	if items := audit(t, s.admin, uuidOf(5), nil); len(items) != 0 {
		t.Errorf("an unknown edition has %d evaluations", len(items))
	}
}

func TestEvaluationAuditStopsAtFiveHundredAndAnEvaluationWithNoRatingsHasNoScore(t *testing.T) {
	s := newSlot(t)
	s.exec(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories, participant_count)
		SELECT $1, 'devpost', 'P' || n, '{}', '{}', '{}', '{}', 1 FROM generate_series(1, 502) AS n`, s.h)
	s.exec(`INSERT INTO judging_evaluation (hackathon_id, judge_id, entry_id, challenge_id) SELECT $1, $2, id, $3 FROM judging_entry WHERE hackathon_id = $1`, s.h, s.ada, s.challenge)

	items := audit(t, s.admin, s.h, nil)
	if len(items) != 500 {
		t.Fatalf("%d items, want the 500 newest", len(items))
	}
	if items[0].Score != nil || items[0].Counted {
		t.Errorf("an evaluation holding no rating = %v", items[0])
	}
}

func TestRevisionsListsEverySavedVersionNewestFirstWithTheRubricThatLabelsThem(t *testing.T) {
	s := newSlot(t)
	evaluation := s.evaluation(s.h, s.ada, s.entry, s.challenge, &s.appointment, map[string]int{s.impact: 4, s.craft: 5})
	s.exec(`UPDATE judging_evaluation SET revision = 2, is_complete = true, auto_submitted_at = $2, updated_at = $2 WHERE id = $1`, evaluation, slotStart)
	first := fmt.Sprintf(`{"ratings":{%q:3},"responses":{},"isComplete":false,"auto":false}`, s.impact)
	second := fmt.Sprintf(`{"ratings":{%q:4,%q:5},"responses":{%q:{"value":"Great demo","isPublic":true},%q:{"value":"","isPublic":false}},"isComplete":true,"auto":true}`, s.impact, s.craft, s.feedback, s.notes)
	s.exec(`INSERT INTO judging_evaluation_revision (evaluation_id, revision, snapshot, created_at) VALUES ($1, 1, $2::jsonb, $4), ($1, 2, $3::jsonb, $5)`, evaluation, first, second, slotStart, slotStart.Add(time.Minute))
	// Another evaluation's version is not this one's.
	other := s.evaluation(s.h, s.bo, s.entry, s.challenge, nil, nil)
	s.exec(`INSERT INTO judging_evaluation_revision (evaluation_id, revision, snapshot) VALUES ($1, 1, '{}')`, other)

	res, err := s.admin.Revisions(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceRevisionsRequest{HackathonId: s.h, EvaluationId: evaluation}))
	if err != nil {
		t.Fatal(err)
	}
	e := res.Msg.Evaluation
	if e.Id != evaluation || e.Title != "Tidewater" || e.Challenge != "General" || e.JudgeName != "Ada" || e.Kind != "guest" || e.Revision != 2 || !e.IsComplete ||
		e.AutoSubmittedAt == nil || !e.AutoSubmittedAt.AsTime().Equal(slotStart) || !e.UpdatedAt.AsTime().Equal(slotStart) {
		t.Errorf("evaluation = %v", e)
	}

	revisions := res.Msg.Revisions
	if len(revisions) != 2 || revisions[0].Revision != 2 || revisions[1].Revision != 1 {
		t.Fatalf("revisions = %v, want 2 then 1", revisions)
	}
	if snap := revisions[0].Snapshot; !snap.IsComplete || !snap.Auto || len(snap.Ratings) != 2 || snap.Ratings[s.impact] != 4 || snap.Ratings[s.craft] != 5 ||
		len(snap.Responses) != 2 || snap.Responses[s.feedback].Value != "Great demo" || !snap.Responses[s.feedback].IsPublic || snap.Responses[s.notes].IsPublic {
		t.Errorf("snapshot 2 = %v", snap)
	}
	if snap := revisions[1].Snapshot; snap.IsComplete || snap.Auto || len(snap.Ratings) != 1 || snap.Ratings[s.impact] != 3 || len(snap.Responses) != 0 {
		t.Errorf("snapshot 1 = %v", snap)
	}
	if !revisions[0].CreatedAt.AsTime().Equal(slotStart.Add(time.Minute)) {
		t.Errorf("created at = %v", revisions[0].CreatedAt)
	}

	// Every item of the edition's rubric, in order, so the item ids can be labelled.
	rubric := res.Msg.Rubric
	if len(rubric) != 4 || rubric[0].Label != "Impact" || rubric[0].Kind != "rating" || rubric[0].Id != s.impact || rubric[2].Label != "Feedback" || rubric[2].Kind != "response" || rubric[3].Label != "Private notes" {
		t.Errorf("rubric = %v", rubric)
	}
}

func TestRevisionsOfAnEvaluationThatIsGoneOrNotInTheEdition(t *testing.T) {
	s := newSlot(t)
	evaluation := s.evaluation(s.h, s.ada, s.entry, s.challenge, nil, nil)
	const message = "That evaluation no longer exists."
	ask := func(hackathon, id string) error {
		_, err := s.admin.Revisions(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceRevisionsRequest{HackathonId: hackathon, EvaluationId: id}))
		return err
	}
	refused(t, "an unknown evaluation", ask(s.h, uuidOf(9)), connect.CodeNotFound, message)
	refused(t, "another edition's evaluation", ask(s.hackathon("Hacklytics 2026"), evaluation), connect.CodeNotFound, message)

	// With no version saved there is nothing to list, and the rubric is still sent.
	res, err := s.admin.Revisions(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceRevisionsRequest{HackathonId: s.h, EvaluationId: evaluation}))
	if err != nil || len(res.Msg.Revisions) != 0 || len(res.Msg.Rubric) != 4 {
		t.Errorf("revisions = %v, %v", res, err)
	}
}
