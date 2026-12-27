// ports: packages/api/src/.internal-tests/schedule-judges.test.ts (judging.schedule.assignJudges, setAssignedJudge, judgeChoices and move)
package judgingschedule_test

import (
	"slices"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

func (r *rig) assign(t *testing.T, seconds *int32) (*queryv1.JudgingScheduleServiceAssignJudgesResponse, error) {
	t.Helper()
	return call(t, r.as(r.admin).AssignJudges, &queryv1.JudgingScheduleServiceAssignJudgesRequest{HackathonId: r.hack, Seconds: seconds})
}

func (r *rig) mustAssign(t *testing.T) *queryv1.JudgingScheduleServiceAssignJudgesResponse {
	t.Helper()
	res, err := r.assign(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// judges is each appointment's judge, by appointment.
func (r *rig) judges() map[string]string {
	out := map[string]string{}
	for _, p := range []string{r.p1, r.p2, r.p3, r.p4} {
		if j := r.judgeOf(p); j != nil {
			out[p] = *j
		}
	}
	return out
}

// presence is a judge's sitting in a room, seen lastSeen ago, gone left ago if it is.
func (r *rig) presence(judge, room string, lastSeen time.Duration, left *time.Duration) {
	r.sit(judge, room, lastSeen, left)
}

func TestAssignJudgesGivesEveryAppointmentThatHasNotStartedAJudgeWhoMayGradeIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)

	res := r.mustAssign(t)

	if res.Solver != "in-app" || res.Changed != 3 || res.Assigned != 3 || res.Unassigned != 0 || len(res.Warnings) != 0 {
		t.Errorf("result = %v", res)
	}
	got := r.judges()
	// The sponsor presentation goes to the sponsor's own judge.
	if got[r.p4] != r.grace {
		t.Errorf("P4 = %q, want Grace", got[r.p4])
	}
	// The two at 15:30 are in different rooms at once: two judges.
	if pair := []string{got[r.p2], got[r.p3]}; !slices.Contains(pair, r.ada) || !slices.Contains(pair, r.bea) {
		t.Errorf("P2 and P3 = %v, want Ada and Bea", pair)
	}
	// The one that is over is left as it is.
	if _, ok := got[r.p1]; ok {
		t.Errorf("P1 was given %q", got[r.p1])
	}
	rows := r.audits("judging.schedule.assignJudges")
	if len(rows) != 1 || *rows[0]["resourceId"].(*string) != r.hack {
		t.Fatalf("audit = %v", rows)
	}
	m := rows[0]["metadata"].(map[string]any)
	if m["solver"] != "in-app" || m["changed"] != float64(3) || m["unassigned"] != float64(0) {
		t.Errorf("metadata = %v", m)
	}
}

func TestAssignJudgesHandsNothingToAJudgeWhoHasLeftOnceJudgingIsUnderWay(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	gone := 6 * time.Minute
	r.presence(r.ada, r.g1, 7*time.Minute, &gone)
	r.presence(r.bea, r.g1, 30*time.Second, nil)

	r.mustAssign(t)

	got := r.judges()
	for p, judge := range got {
		if judge == r.ada {
			t.Errorf("%s was given to Ada, who left", p)
		}
	}
	if !slices.Contains([]string{got[r.p2], got[r.p3]}, r.bea) {
		t.Errorf("neither of P2 and P3 went to Bea: %v", got)
	}
}

func TestAssignJudgesHandsNothingToAMemberWhoNeverCheckedInOnceJudgingIsUnderWay(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// Ten minutes before P2 and P3: Ada never joined and holds nothing; Bea is here.
	r.now = r.now.Add(20 * time.Minute)
	r.presence(r.bea, r.g1, 30*time.Second, nil)

	r.mustAssign(t)

	got := r.judges()
	for p, judge := range got {
		if judge == r.ada {
			t.Errorf("%s was given to Ada, who never came", p)
		}
	}
	if !slices.Contains([]string{got[r.p2], got[r.p3]}, r.bea) {
		t.Errorf("neither of P2 and P3 went to Bea: %v", got)
	}
}

func TestAssignJudgesKeepsTheJudgeOfAnAppointmentAJudgeHasBegunAndPlansAroundIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.give(r.p2, r.ada)
	// Ada has a draft on P2: it stays hers, so P3 goes to Bea.
	r.begun(r.ada, r.e2, r.general, nil)

	res := r.mustAssign(t)

	if res.Kept != 1 || res.Changed != 2 {
		t.Errorf("result = %v", res)
	}
	got := r.judges()
	if got[r.p2] != r.ada || got[r.p3] != r.bea {
		t.Errorf("judges = %v", got)
	}
}

func TestAssignJudgesLeavesAppointmentsAloneThatAlreadyHaveTheJudgeItWouldChoose(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.mustAssign(t)
	first := r.judges()

	again := r.mustAssign(t)

	if again.Changed != 0 || !slices.Equal(mapValues(first), mapValues(r.judges())) {
		t.Errorf("second run changed %d: %v then %v", again.Changed, first, r.judges())
	}
}

func mapValues(m map[string]string) []string {
	var out []string
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	slices.Sort(out)
	return out
}

func TestAssignJudgesRunsCPSATWhenTheServerHasItAndTakesItsAssignments(t *testing.T) {
	t.Parallel()
	r := newRig(t, withCPSAT)
	r.cp.answer = func(problem map[string]any) (int, string) {
		// Bea at 15:30 in G1 and Ada in G2: the in-app order is the other way.
		return 0, solution(problem, "optimal", problem["placements"], map[string]any{"assignments": []map[string]any{
			{"entryId": r.e2, "challengeId": r.general, "judgeId": r.bea},
			{"entryId": r.e3, "challengeId": r.general, "judgeId": r.ada},
			{"entryId": r.e1, "challengeId": r.acme, "judgeId": r.grace},
		}})
	}

	res, err := r.assign(t, new(int32(30)))
	if err != nil {
		t.Fatal(err)
	}

	if res.Solver != "cp-sat" {
		t.Errorf("solver = %q", res.Solver)
	}
	if got := r.judges(); got[r.p2] != r.bea || got[r.p3] != r.ada {
		t.Errorf("judges = %v", got)
	}
	// It was asked for the schedule as it stands, with the judges.
	calls := r.cp.calls()
	if len(calls) != 1 || r.cp.seconds[0] != "30" {
		t.Fatalf("calls = %d, seconds %v", len(calls), r.cp.seconds)
	}
	if n := len(calls[0]["placements"].([]any)); n != 3 {
		t.Errorf("placements = %d", n)
	}
	var ids []string
	for _, j := range calls[0]["judges"].([]any) {
		ids = append(ids, j.(map[string]any)["id"].(string))
	}
	slices.Sort(ids)
	if want := []string{r.ada, r.bea, r.grace}; !slices.Equal(ids, slices.Sorted(slices.Values(want))) {
		t.Errorf("judges = %v", ids)
	}
}

func TestAssignJudgesFallsBackToTheInAppAssignerWhenCPSATFailsOrAnswersAgainstTheRules(t *testing.T) {
	t.Parallel()
	r := newRig(t, withCPSAT)
	if res := r.mustAssign(t); res.Solver != "in-app" {
		t.Errorf("a crash: solver = %q", res.Solver)
	}

	// Ada in two rooms at once.
	r.cp.answer = func(problem map[string]any) (int, string) {
		return 0, solution(problem, "optimal", problem["placements"], map[string]any{"assignments": []map[string]any{
			{"entryId": r.e2, "challengeId": r.general, "judgeId": r.ada},
			{"entryId": r.e3, "challengeId": r.general, "judgeId": r.ada},
		}})
	}
	if res := r.mustAssign(t); res.Solver != "in-app" {
		t.Errorf("against the rules: solver = %q", res.Solver)
	}
}

func TestAssignJudgesUsesTheInAppAssignerWhileACPSATRunForTheEditionIsGoing(t *testing.T) {
	t.Parallel()
	r := newRig(t, withCPSAT)
	r.cp.hold = make(chan struct{})
	first := make(chan error, 1)
	go func() {
		_, err := r.assign(t, nil)
		first <- err
	}()
	<-r.cp.arrived

	// Another organiser, the same edition: no second process.
	if res := r.mustAssign(t); res.Solver != "in-app" {
		t.Errorf("solver = %q", res.Solver)
	}
	if n := len(r.cp.calls()); n != 1 {
		t.Errorf("CP-SAT was started %d times", n)
	}

	close(r.cp.hold)
	// The board changed under it, so the first may be told to try again.
	if err := <-first; err != nil {
		t.Logf("the first run: %v", err)
	}

	// Done: the next one gets CP-SAT again.
	r.mustAssign(t)
	if n := len(r.cp.calls()); n != 2 {
		t.Errorf("CP-SAT was started %d times, want 2", n)
	}
}

func TestAssignJudgesWarnsOfEachSlotWhereJudgesRunShort(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(`DELETE FROM judging_judge WHERE id = ANY($1)`, []string{r.bea, r.grace, r.nobody})

	res := r.mustAssign(t)

	if res.Unassigned != 1 || len(res.Warnings) != 1 || res.Warnings[0].Message != "Slot 10: 2 presentations in General, only 1 judge free" {
		t.Errorf("result = %v", res)
	}
}

func TestAssignJudgesRefusesWhenNoJudgeCanBeAssignedYet(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(`DELETE FROM judging_judge WHERE id = ANY($1)`, []string{r.ada, r.bea, r.grace})
	_, err := r.assign(t, nil)
	refused(t, err, connect.CodeFailedPrecondition, "No judge can be assigned yet. Judges appear here once they have joined a room or table.")
}

func TestAssignJudgesRefusesWithoutASavedSchedule(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.unsaved()
	_, err := r.assign(t, nil)
	refused(t, err, connect.CodeNotFound, "No schedule is saved for this hackathon. Preview one and save it first.")
}

func TestAssignJudgesRefusesAnyoneButAnAdmin(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, err := call(t, r.stranger().AssignJudges, &queryv1.JudgingScheduleServiceAssignJudgesRequest{HackathonId: r.hack})
	refused(t, err, connect.CodePermissionDenied, "Admin access required")
	if got := r.judges(); len(got) != 0 {
		t.Errorf("judges = %v", got)
	}
}

func TestAssignJudgesRefusesToWriteWhenTheJudgesChangedWhileItWorked(t *testing.T) {
	t.Parallel()
	var r *rig
	var once sync.Once
	r = newRig(t, withDB(func(pool *pgxpool.Pool) judging.DB {
		// Bea leaves between the first read of judges and the one under the lock.
		return hookDB{Pool: pool, before: func() {
			once.Do(func() { r.exec(`DELETE FROM judging_judge WHERE id = $1`, r.bea) })
		}}
	}))
	_, err := r.assign(t, nil)
	refused(t, err, connect.CodeAlreadyExists, "Appointments or judges changed while judges were being assigned. Assign judges again.")
	if got := r.judges(); len(got) != 0 {
		t.Errorf("judges = %v", got)
	}
}

func (r *rig) setJudge(t *testing.T, appointment string, judge *string) (*queryv1.JudgingScheduleServiceSetAssignedJudgeResponse, error) {
	t.Helper()
	return call(t, r.as(r.admin).SetAssignedJudge, &queryv1.JudgingScheduleServiceSetAssignedJudgeRequest{HackathonId: r.hack, AppointmentId: appointment, JudgeId: judge})
}

func TestSetAssignedJudgeSetsTheJudgeOfAnAppointmentThatHasNotStartedAndAuditsIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)

	res, err := r.setJudge(t, r.p2, &r.ada)
	if err != nil {
		t.Fatal(err)
	}

	if res.AppointmentId != r.p2 || res.FromJudgeId != nil || res.GetToJudgeId() != r.ada {
		t.Errorf("result = %v", res)
	}
	if j := r.judgeOf(r.p2); j == nil || *j != r.ada {
		t.Errorf("judge = %v", j)
	}
	rows := r.audits("judging.schedule.setJudge")
	if len(rows) != 1 || *rows[0]["resourceId"].(*string) != r.p2 || rows[0]["metadata"].(map[string]any)["toJudgeId"] != r.ada {
		t.Errorf("audit = %v", rows)
	}
}

func TestSetAssignedJudgeClearsAJudgeWithNone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.give(r.p2, r.ada)
	if _, err := r.setJudge(t, r.p2, nil); err != nil {
		t.Fatal(err)
	}
	if j := r.judgeOf(r.p2); j != nil {
		t.Errorf("judge = %v", *j)
	}
}

func TestSetAssignedJudgeRefusesAJudgeWhoMayNotGradeItAGuestOutsideTheirRoom(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, err := r.setJudge(t, r.p2, &r.grace)
	refused(t, err, connect.CodeInvalidArgument, "Grace cannot grade General at Table G1.")
	// Their own room is fine.
	if res, err := r.setJudge(t, r.p4, &r.grace); err != nil || res.GetToJudgeId() != r.grace {
		t.Errorf("own room: %v, %v", res, err)
	}
}

func TestSetAssignedJudgeRefusesAJudgeWhoIsAlreadyGradingSomethingElseThen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.give(r.p3, r.ada)
	_, err := r.setJudge(t, r.p2, &r.ada)
	refused(t, err, connect.CodeAlreadyExists, "Ada is already grading Project 3 at that time.")
	if res, err := r.setJudge(t, r.p2, &r.bea); err != nil || res.GetToJudgeId() != r.bea {
		t.Errorf("another judge: %v, %v", res, err)
	}
}

func TestSetAssignedJudgeRefusesAJudgeWhoIsNotOneOfTheEditionsOrAGuestWithNoRoom(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, judge := range []string{r.missing(), r.nobody} {
		_, err := r.setJudge(t, r.p2, &judge)
		refused(t, err, connect.CodeNotFound, "That judge cannot be assigned. A guest judge needs a room or table of their own.")
	}
}

func TestSetAssignedJudgeRefusesOnceThePresentationHasStartedOrAJudgeHasBegunOnIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	const stays = "This presentation has started, or a judge has begun on it, so its judge stays."
	_, err := r.setJudge(t, r.p1, &r.ada)
	refused(t, err, connect.CodeFailedPrecondition, stays)

	r.begun(r.bea, r.e2, r.general, &r.p2)
	_, err = r.setJudge(t, r.p2, &r.ada)
	refused(t, err, connect.CodeFailedPrecondition, stays)
	if got := r.judges(); len(got) != 0 {
		t.Errorf("judges = %v", got)
	}
}

func TestAMovedPresentationCanGetANewJudgeAndKeepsTheOldDraft(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	// Bea's draft ran out of time unsubmitted, and P2 has since moved to a later slot.
	r.begun(r.bea, r.e2, r.general, &r.p2)
	r.exec(`UPDATE judging_evaluation_draft SET deadline_at = NULL`)

	if _, err := r.setJudge(t, r.p2, &r.ada); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FROM judging_evaluation_draft`); n != 1 {
		t.Errorf("%d drafts, want Bea's kept", n)
	}
}

func TestNoJudgeIsOfferedTheirOwnTeamsProject(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, id := range []string{"ada", "bea", "grace"} {
		r.exec(`INSERT INTO "user" (id, email) VALUES ($1, $1 || '@example.com')`, id)
	}
	r.exec(`UPDATE judging_judge SET user_id = 'ada' WHERE id = $1`, r.ada)
	r.exec(`UPDATE judging_judge SET user_id = 'bea' WHERE id = $1`, r.bea)
	r.exec(`UPDATE judging_guest_session SET user_id = 'grace' WHERE id = $1`, r.graceSession)

	// Ada is listed on Project 2 by email, typed with capitals.
	r.exec(`INSERT INTO judging_entry_member (entry_id, hackathon_id, name, email) VALUES ($1, $2, 'Ada', 'ADA@Example.com')`, r.e2, r.hack)
	// Bea is on the portal team that submitted Project 3.
	team := r.id(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'Tide', 'bea') RETURNING id`, r.hack)
	participant := r.id(`INSERT INTO hackathon_participant (hackathon_id, user_id, team_id) VALUES ($1, 'bea', $2) RETURNING id`, r.hack, team)
	project := r.id(`INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description) VALUES ($1, $2, $3, 'Project 3', '') RETURNING id`, r.hack, team, participant)
	r.exec(`UPDATE judging_entry SET source_project_id = $1 WHERE id = $2`, project, r.e3)
	// Grace scanned the room's code with the account linked to Project 1.
	r.exec(`INSERT INTO judging_entry_member (entry_id, hackathon_id, name, email, user_id) VALUES ($1, $2, 'Grace', 'other@example.com', 'grace')`, r.e1, r.hack)

	for appointment, own := range map[string]string{r.p2: r.ada, r.p3: r.bea, r.p4: r.grace} {
		for _, choice := range r.judgeChoices(t, appointment).Choices {
			if choice.JudgeId == own {
				t.Errorf("appointment %s offers %s their own team's project", appointment, choice.Name)
			}
		}
	}
}

func TestSetAssignedJudgeRefusesAnAppointmentThatDoesNotExist(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, err := r.setJudge(t, r.missing(), &r.ada)
	refused(t, err, connect.CodeNotFound, "That appointment no longer exists. Reload the board.")
}

func TestSetAssignedJudgeRefusesAnyoneButAnAdmin(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	_, err := call(t, r.stranger().SetAssignedJudge, &queryv1.JudgingScheduleServiceSetAssignedJudgeRequest{HackathonId: r.hack, AppointmentId: r.p2, JudgeId: &r.ada})
	refused(t, err, connect.CodePermissionDenied, "Admin access required")
	if got := r.judges(); len(got) != 0 {
		t.Errorf("judges = %v", got)
	}
}

func (r *rig) judgeChoices(t *testing.T, appointment string) *queryv1.JudgingScheduleServiceJudgeChoicesResponse {
	t.Helper()
	return mustCall(t, r.as(r.admin).JudgeChoices, &queryv1.JudgingScheduleServiceJudgeChoicesRequest{HackathonId: r.hack, AppointmentId: appointment})
}

func TestJudgeChoicesListsTheJudgesWhoMayGradeItFreeOnesFirstWithThoseBookedMarked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.give(r.p3, r.ada)
	r.give(r.p4, r.bea)

	res := r.judgeChoices(t, r.p2)

	a := res.Appointment
	if a.Id != r.p2 || a.ChallengeLabel != "General" || a.RoomName != "Table G1" || !a.CanAssignJudge {
		t.Errorf("appointment = %v", a)
	}
	if len(res.Choices) != 2 {
		t.Fatalf("choices = %v", res.Choices)
	}
	if c := res.Choices[0]; c.JudgeId != r.bea || c.Name != "Bea" || c.Load != 1 || c.Booked {
		t.Errorf("first = %v", c)
	}
	if c := res.Choices[1]; c.JudgeId != r.ada || c.Name != "Ada" || c.Load != 1 || !c.Booked || c.GetBookedWith() != "Project 3" {
		t.Errorf("second = %v", c)
	}
}

func TestJudgeChoicesOffersASponsorPresentationToTheSponsorsJudgeAndTheMembers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	var got []string
	for _, c := range r.judgeChoices(t, r.p4).Choices {
		got = append(got, c.JudgeId)
	}
	slices.Sort(got)
	if want := slices.Sorted(slices.Values([]string{r.grace, r.ada, r.bea})); !slices.Equal(got, want) {
		t.Errorf("choices = %v, want %v", got, want)
	}
}

func (r *rig) move(t *testing.T, appointment, room string, start time.Time) (*queryv1.JudgingScheduleServiceMoveResponse, error) {
	t.Helper()
	return call(t, r.as(r.admin).Move, &queryv1.JudgingScheduleServiceMoveRequest{
		HackathonId: r.hack, AppointmentId: appointment, RoomId: room, StartsAt: tsOf(start),
	})
}

func TestMoveClearsAGuestsAssignmentWhenThePresentationMovesToAnotherRoom(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staffed()
	r.give(r.p4, r.grace)

	res, err := r.move(t, r.p4, r.a2, at("16:00"))
	if err != nil {
		t.Fatal(err)
	}

	if res.GetClearedJudgeId() != r.grace {
		t.Errorf("cleared = %v", res.ClearedJudgeId)
	}
	if j := r.judgeOf(r.p4); j != nil {
		t.Errorf("judge = %v", *j)
	}
	if room := one[string](t, r, `SELECT room_id::text FROM judging_appointment WHERE id = $1`, r.p4); room != r.a2 {
		t.Errorf("room = %s", room)
	}
}

func TestMoveClearsAMembersAssignmentWhenTheyWouldBeInTwoPlacesAtTheNewTime(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staffed()
	r.give(r.p2, r.ada)
	r.give(r.p4, r.ada)

	// P4 is at 16:00; moving P2 there puts Ada in two rooms at once.
	res, err := r.move(t, r.p2, r.g2, at("16:00"))
	if err != nil {
		t.Fatal(err)
	}
	if res.GetClearedJudgeId() != r.ada {
		t.Errorf("cleared = %v", res.ClearedJudgeId)
	}
	if j := r.judgeOf(r.p2); j != nil {
		t.Errorf("judge = %v", *j)
	}
}

func TestMoveKeepsTheJudgeWhenTheyCanStillGradeItAtTheNewTime(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staffed()
	r.give(r.p2, r.ada)

	res, err := r.move(t, r.p2, r.g2, at("15:40"))
	if err != nil {
		t.Fatal(err)
	}
	if res.ClearedJudgeId != nil {
		t.Errorf("cleared = %v", *res.ClearedJudgeId)
	}
	if j := r.judgeOf(r.p2); j == nil || *j != r.ada {
		t.Errorf("judge = %v", j)
	}
}
