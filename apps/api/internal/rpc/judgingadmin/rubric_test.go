// ports: none, new in the Go backend (the rules are packages/api/src/services/judging/checklist.test.ts, ported in internal/judging)
package judgingadmin_test

import (
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

type rubricWorld struct {
	*rig
	admin queryv1connect.JudgingAdminServiceClient
	h     string
}

func newRubricWorld(t *testing.T) *rubricWorld {
	t.Helper()
	r := newRig(t)
	return &rubricWorld{rig: r, admin: r.organiser("organizer"), h: r.hackathon("Rubric")}
}

func (w *rubricWorld) save(items ...*queryv1.JudgingAdminServiceRubricInput) (*queryv1.JudgingAdminServiceSaveRubricResponse, error) {
	w.t.Helper()
	res, err := w.admin.SaveRubric(w.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSaveRubricRequest{HackathonId: w.h, Items: items}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (w *rubricWorld) setState(state string) (*queryv1.JudgingAdminServiceSetStateResponse, error) {
	w.t.Helper()
	res, err := w.admin.SetState(w.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetStateRequest{HackathonId: w.h, State: state}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestSaveRubricStoresRatingsAndResponsesAsTheyAreMeant(t *testing.T) {
	t.Parallel()
	w := newRubricWorld(t)
	saved, err := w.save(
		&queryv1.JudgingAdminServiceRubricInput{Kind: "rating", Label: " Craft ", Description: ptr("  ")},
		&queryv1.JudgingAdminServiceRubricInput{Kind: "response", Label: "What stood out?", Description: ptr(" Be kind "), GuestVisibility: ptr("optional")},
		&queryv1.JudgingAdminServiceRubricInput{Kind: "response", Label: "Private notes", Required: ptr(false), GuestVisibility: ptr("private")},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Items) != 3 {
		t.Fatalf("items = %v", saved.Items)
	}
	rating, response, notes := saved.Items[0], saved.Items[1], saved.Items[2]
	if rating.Label != "Craft" || rating.Description != nil || !rating.Required || rating.MemberVisibility != nil || rating.GuestVisibility != nil || rating.DisplayOrder != 0 {
		t.Errorf("rating = %v", rating)
	}
	// Member judges' feedback is always shown to the team; only guests' is chosen.
	if !response.Required || *response.Description != "Be kind" || *response.MemberVisibility != "public" || *response.GuestVisibility != "optional" || response.DisplayOrder != 1 {
		t.Errorf("response = %v", response)
	}
	if notes.Required || *notes.GuestVisibility != "private" {
		t.Errorf("notes = %v", notes)
	}
	if a := w.audits("judging.saveRubric"); len(a) != 1 || a[0].metadata["ratings"] != 1.0 || a[0].metadata["responses"] != 2.0 {
		t.Errorf("audit = %+v", a)
	}

	got, err := w.admin.GetRubric(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceGetRubricRequest{HackathonId: w.h}))
	if err != nil || len(got.Msg.Items) != 3 || got.Msg.Items[0].Label != "Craft" || got.Msg.LockedBecause != nil {
		t.Fatalf("rubric = %v, %v", got, err)
	}

	// Saving again replaces it, and nothing at all clears it.
	if saved, err = w.save(); err != nil || len(saved.Items) != 0 || w.count(`SELECT count(*) FROM judging_rubric_item`) != 0 {
		t.Errorf("clearing = %v, %v", saved, err)
	}
}

func TestSaveRubricRefusals(t *testing.T) {
	t.Parallel()
	w := newRubricWorld(t)
	_, err := w.save(&queryv1.JudgingAdminServiceRubricInput{Kind: "response", Label: "No visibility"})
	if code(err) != connect.CodeInvalidArgument {
		t.Errorf("a response with no guest visibility: %v", err)
	}
	_, err = w.save(&queryv1.JudgingAdminServiceRubricInput{Kind: "rating", Label: "  "})
	if code(err) != connect.CodeInvalidArgument {
		t.Errorf("a blank label: %v", err)
	}
	var many []*queryv1.JudgingAdminServiceRubricInput
	for range 31 {
		many = append(many, &queryv1.JudgingAdminServiceRubricInput{Kind: "rating", Label: "x"})
	}
	if _, err = w.save(many...); code(err) != connect.CodeInvalidArgument {
		t.Errorf("31 items: %v", err)
	}

	// Once judging opens the rubric is fixed, as the scores are stored against it.
	if _, err := w.save(&queryv1.JudgingAdminServiceRubricInput{Kind: "rating", Label: "Craft"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.setState("open"); err != nil {
		t.Fatal(err)
	}
	locked := judging.RubricLockReason("open", false, false)
	_, err = w.save(&queryv1.JudgingAdminServiceRubricInput{Kind: "rating", Label: "Other"})
	refused(t, "save an open rubric", err, connect.CodeFailedPrecondition, locked)
	got, err := w.admin.GetRubric(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceGetRubricRequest{HackathonId: w.h}))
	if err != nil || got.Msg.LockedBecause == nil || *got.Msg.LockedBecause != locked {
		t.Errorf("locked because = %v, %v", got, err)
	}
}

func TestSetStateMovesJudgingAndRemembersWhenItFirstOpened(t *testing.T) {
	t.Parallel()
	w := newRubricWorld(t)
	_, err := w.setState("open")
	refused(t, "open with no rating", err, connect.CodeFailedPrecondition, judging.StateChangeProblem("draft", "open", 0, false))

	if _, err := w.save(&queryv1.JudgingAdminServiceRubricInput{Kind: "rating", Label: "Craft"}); err != nil {
		t.Fatal(err)
	}
	opened, err := w.setState("open")
	if err != nil || opened.State != "open" || opened.OpenedAt == nil || opened.ClosedAt != nil {
		t.Fatalf("opened = %v, %v", opened, err)
	}
	closed, err := w.setState("closed")
	if err != nil || closed.State != "closed" || closed.ClosedAt == nil || closed.OpenedAt == nil || !closed.OpenedAt.AsTime().Equal(opened.OpenedAt.AsTime()) {
		t.Fatalf("closed = %v, %v", closed, err)
	}
	reopened, err := w.setState("open")
	if err != nil || reopened.ClosedAt != nil || !reopened.OpenedAt.AsTime().Equal(opened.OpenedAt.AsTime()) {
		t.Fatalf("reopened = %v, %v", reopened, err)
	}
	// The same state again changes nothing and is not audited.
	before := len(w.audits("judging.setState"))
	if same, err := w.setState("open"); err != nil || same.State != "open" || len(w.audits("judging.setState")) != before {
		t.Errorf("same state = %v, %v", same, err)
	}
	if a := w.audits("judging.setState"); a[0].severity != "warn" || a[0].metadata["from"] != "draft" || a[0].metadata["to"] != "open" {
		t.Errorf("audit = %+v", a)
	}

	// Back to draft is only for before anyone has scored.
	w.exec(`INSERT INTO "user" (id, email) VALUES ('judge', 'judge@example.test')`)
	w.evaluation(w.h, w.judge(w.h, "judge"), w.entry(w.h, "Scored"), w.challenge(w.h, "General"))
	_, err = w.setState("draft")
	refused(t, "draft after scoring", err, connect.CodeFailedPrecondition, judging.StateChangeProblem("open", "draft", 1, true))
}

func TestSetShowAllScores(t *testing.T) {
	t.Parallel()
	w := newRubricWorld(t)
	set := func(h string, on bool) error {
		_, err := w.admin.SetShowAllScores(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetShowAllScoresRequest{HackathonId: h, ShowAllScores: on}))
		return err
	}
	if err := set(w.h, true); err != nil {
		t.Fatal(err)
	}
	if on := one[bool](w.rig, `SELECT show_all_scores FROM judging_config WHERE hackathon_id = $1`, w.h); !on {
		t.Error("the switch did not turn on")
	}
	if a := w.audits("judging.setShowAllScores"); len(a) != 1 || a[0].metadata["showAllScores"] != true {
		t.Errorf("audit = %+v", a)
	}
	refused(t, "a missing edition", set(uuidOf(404), true), connect.CodeNotFound, "That hackathon does not exist. Pick an edition from the judging page and try again.")
}

func TestSetLaunch(t *testing.T) {
	t.Parallel()
	w := newRubricWorld(t)
	entry := w.entry(w.h, "Tidewater")
	w.member(w.h, entry, "team@example.test", nil)
	room := w.room(w.h, w.challenge(w.h, "General"), "Room 1")
	schedule := w.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, now(), now() + interval '1 day') RETURNING id`, w.h)
	w.exec(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at)
		SELECT $1, $2, $3, challenge_id, $4, now(), now() + interval '10 minutes', now() + interval '10 minutes' FROM judging_room WHERE id = $4`, schedule, w.h, entry, room)
	launch := func(itinerary, emergency *bool) (*queryv1.JudgingAdminServiceSetLaunchResponse, error) {
		res, err := w.admin.SetLaunch(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetLaunchRequest{HackathonId: w.h, ItineraryPublished: itinerary, EmergencyMode: emergency}))
		w.svc.Wait()
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	_, err := launch(nil, nil)
	refusedWith(t, "no switch", err, connect.CodeInvalidArgument, "Say which switch to change.")

	got, err := launch(nil, ptr(true))
	if err != nil || got.ItineraryPublished || !got.EmergencyMode || len(w.outbox.Sent()) != 0 {
		t.Fatalf("emergency only = %v, %v, mail %d", got, err, len(w.outbox.Sent()))
	}
	// Publishing tells the teams their times, once per switch on.
	if got, err = launch(ptr(true), nil); err != nil || !got.ItineraryPublished || !got.EmergencyMode {
		t.Fatalf("publish = %v, %v", got, err)
	}
	sent := w.outbox.Sent()
	if len(sent) != 1 || sent[0].To != "team@example.test" || sent[0].Subject != "Your judging times are posted for Rubric" {
		t.Fatalf("mail = %+v", sent)
	}
	if _, err = launch(ptr(true), nil); err != nil || len(w.outbox.Sent()) != 1 {
		t.Errorf("publishing twice mailed again: %v", len(w.outbox.Sent()))
	}
	if _, err = launch(ptr(false), ptr(false)); err != nil {
		t.Fatal(err)
	}
	if _, err = launch(ptr(true), nil); err != nil || len(w.outbox.Sent()) != 2 {
		t.Errorf("publishing after hiding mailed %d times in all, want 2", len(w.outbox.Sent()))
	}
	if a := w.audits("judging.setLaunch"); len(a) != 5 || a[0].severity != "warn" || a[0].metadata["emergencyMode"] != true || a[0].metadata["itineraryPublished"] != nil {
		t.Errorf("audit = %+v", a)
	}
}
