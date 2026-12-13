// ports: packages/api/src/services/judging/timing.test.ts
package judging_test

import (
	"strings"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

var (
	afterDeadline = at("2027-02-08T15:09:00Z")
	appt          = judging.TimingAppointment{ID: "appt-1", StartsAt: startsAt, DeadlineAt: deadlineAt}
)

func scheduled(edit func(*judging.TimingInput)) judging.TimingInput {
	in := judging.TimingInput{
		JudgeID: "judge-a", HasSchedule: true, Mode: judging.ModeScheduled, ChallengeID: "general",
		Appointment: &appt, PresenceChallengeID: ptr("general"),
	}
	if edit != nil {
		edit(&in)
	}
	return in
}

func evaluationOf(appointmentID *string) *judging.TimingEvaluation {
	return &judging.TimingEvaluation{AppointmentID: appointmentID}
}

// untimed is canEdit with no deadline and no appointment.
func untimed(t *testing.T, got judging.EvaluationTiming, name string) {
	t.Helper()
	if !got.CanEdit || got.DeadlineAt != nil || got.AppointmentID != nil {
		t.Errorf("%s: got %+v, want untimed canEdit", name, got)
	}
}

// editable is canEdit against the saved deadline and appointment.
func editable(t *testing.T, got judging.EvaluationTiming, name string) {
	t.Helper()
	if !got.CanEdit || got.DeadlineAt == nil || !got.DeadlineAt.Equal(deadlineAt) || got.AppointmentID == nil || *got.AppointmentID != "appt-1" {
		t.Errorf("%s: got %+v, want canEdit until %v on appt-1", name, got, deadlineAt)
	}
}

func shut(t *testing.T, got judging.EvaluationTiming, name string, ended bool, opensAt *time.Time) {
	t.Helper()
	if got.CanEdit || got.Ended != ended || (got.OpensAt == nil) != (opensAt == nil) || (opensAt != nil && !got.OpensAt.Equal(*opensAt)) {
		t.Errorf("%s: got %+v, want shut ended=%v opensAt=%v", name, got, ended, opensAt)
	}
}

func TestEvaluationTiming(t *testing.T) {
	t.Parallel()
	check := judging.CheckTiming

	untimed(t, check(scheduled(func(in *judging.TimingInput) {
		in.HasSchedule, in.Appointment, in.PresenceChallengeID = false, nil, nil
	}), before), "is untimed before any schedule is saved")

	for _, mode := range []string{judging.ModeUnscheduled, judging.ModeRemote} {
		untimed(t, check(scheduled(func(in *judging.TimingInput) {
			in.Mode, in.Appointment, in.PresenceChallengeID = mode, nil, nil
		}), before), "is untimed for "+mode)
	}

	for name, now := range map[string]time.Time{"before": before, "during": during} {
		editable(t, check(scheduled(func(in *judging.TimingInput) {
			in.Evaluation, in.PresenceChallengeID = evaluationOf(ptr("appt-1")), nil
		}), now), "keeps a submitted evaluation editable until the deadline, "+name)
	}

	inGrace := deadlineAt.Add(judging.DeadlineGrace - time.Millisecond)
	pastGrace := deadlineAt.Add(judging.DeadlineGrace)
	for name, evaluation := range map[string]*judging.TimingEvaluation{"first": nil, "edit": evaluationOf(ptr("appt-1"))} {
		write := scheduled(func(in *judging.TimingInput) { in.Evaluation, in.Grace = evaluation, judging.DeadlineGrace })
		if got := check(write, inGrace); !got.CanEdit {
			t.Errorf("a write gets DeadlineGrace past the deadline, %s: got %+v", name, got)
		}
		shut(t, check(write, pastGrace), "a write past the grace, "+name, true, nil)
		shut(t, check(scheduled(func(in *judging.TimingInput) { in.Evaluation = evaluation }), inGrace), "a read gets no grace, "+name, true, nil)

		// The deadline is already past, but a draft first saved now still has to
		// carry it, or nothing submits the draft for the judge.
		editable(t, check(write, inGrace), "still reports the deadline to a write in the grace window, "+name)
	}

	for _, now := range []time.Time{deadlineAt, afterDeadline} {
		got := check(scheduled(func(in *judging.TimingInput) { in.Evaluation = evaluationOf(ptr("appt-1")) }), now)
		shut(t, got, "locks a submitted evaluation once the deadline passes", true, nil)
		if !strings.Contains(got.Reason, "final") {
			t.Errorf("reason: %q", got.Reason)
		}
	}

	untimed(t, check(scheduled(func(in *judging.TimingInput) {
		in.Mode, in.Evaluation = judging.ModeRemote, evaluationOf(nil)
	}), afterDeadline), "keeps an untimed evaluation editable after any clock")

	editable(t, check(scheduled(nil), during), "runs against the deadline during the presentation")
	if got := check(scheduled(nil), startsAt); !got.CanEdit || !got.DeadlineAt.Equal(deadlineAt) {
		t.Errorf("at the start: got %+v", got)
	}

	for _, now := range []time.Time{deadlineAt, afterDeadline} {
		shut(t, check(scheduled(nil), now), "refuses a first evaluation once the deadline passes", true, nil)
	}
	// The deadline wins over the room: there is nothing left to join.
	shut(t, check(scheduled(func(in *judging.TimingInput) { in.PresenceChallengeID = nil }), afterDeadline), "the deadline wins over the room", true, nil)

	shut(t, check(scheduled(nil), before), "waits for the presentation to start", false, &startsAt)

	for name, presence := range map[string]*string{"no room": nil, "another challenge's room": ptr("mlh")} {
		shut(t, check(scheduled(func(in *judging.TimingInput) { in.PresenceChallengeID = presence }), during), "needs the judge in a room serving the challenge, "+name, false, nil)
	}

	got := check(scheduled(func(in *judging.TimingInput) { in.Appointment = nil }), during)
	if got.CanEdit || !strings.Contains(got.Reason, "no presentation slot") {
		t.Errorf("refuses a project the schedule has no slot for: got %+v", got)
	}
}

func TestTakeoverAfter(t *testing.T) {
	t.Parallel()
	if judging.TakeoverAfter != 5*time.Minute {
		t.Errorf("TakeoverAfter is five minutes: %v", judging.TakeoverAfter)
	}
	if got, want := judging.TakeoverAt(startsAt, nil), at("2027-02-08T15:05:00Z"); !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// Capped by setup plus half the judging time in a short slot.
	if got, want := judging.TakeoverAt(startsAt, &judging.SlotMinutes{SetupMinutes: 2, JudgingMinutes: 6}), at("2027-02-08T15:05:00Z"); !got.Equal(want) {
		t.Errorf("default slot: got %v, want %v", got, want)
	}
	// 2 + 3 minutes: the deadline is 5 minutes in, so a fixed 5 never opens.
	short := &judging.SlotMinutes{SetupMinutes: 2, JudgingMinutes: 3}
	if got, want := judging.TakeoverAt(startsAt, short), at("2027-02-08T15:03:30Z"); !got.Equal(want) {
		t.Errorf("short slot: got %v, want %v", got, want)
	}
	assigned := &judging.TimingAppointment{StartsAt: startsAt, AssignedJudgeID: ptr("judge-b"), Slot: short}
	if got := judging.ReservedUntil(assigned, "judge-a", at("2027-02-08T15:03:30Z")); got != nil {
		t.Errorf("a short slot opens at its takeover time: got %v", got)
	}
}

func TestReservedUntil(t *testing.T) {
	t.Parallel()
	assigned := &judging.TimingAppointment{StartsAt: startsAt, AssignedJudgeID: ptr("judge-b")}
	takeover := judging.TakeoverAt(startsAt, nil)

	for name, now := range map[string]time.Time{"before": before, "start": startsAt, "during": during} {
		if got := judging.ReservedUntil(assigned, "judge-a", now); got == nil || !got.Equal(takeover) {
			t.Errorf("the takeover time while a presentation is kept for another judge, %s: got %v", name, got)
		}
	}

	if got := judging.ReservedUntil(assigned, "judge-a", takeover.Add(-time.Millisecond)); got == nil || !got.Equal(takeover) {
		t.Errorf("1 ms before takeover: got %v", got)
	}
	if got := judging.ReservedUntil(assigned, "judge-a", takeover); got != nil {
		t.Errorf("over from the takeover time on: got %v", got)
	}
	if got := judging.ReservedUntil(assigned, "judge-a", afterDeadline); got != nil {
		t.Errorf("over after the deadline: got %v", got)
	}

	if got := judging.ReservedUntil(assigned, "judge-b", during); got != nil {
		t.Errorf("keeps nothing from the judge it is assigned to: got %v", got)
	}

	if got := judging.ReservedUntil(&judging.TimingAppointment{StartsAt: startsAt}, "judge-a", during); got != nil {
		t.Errorf("nobody assigned (absent): got %v", got)
	}
	if got := judging.ReservedUntil(&judging.TimingAppointment{StartsAt: startsAt, AssignedJudgeID: nil}, "judge-a", during); got != nil {
		t.Errorf("nobody assigned (null): got %v", got)
	}
	if got := judging.ReservedUntil(nil, "judge-a", during); got != nil {
		t.Errorf("no appointment: got %v", got)
	}
}

func TestEvaluationTimingForAnAssignedPresentation(t *testing.T) {
	t.Parallel()
	check := judging.CheckTiming
	assign := func(judge *string) judging.TimingInput {
		a := appt
		a.AssignedJudgeID = judge
		return scheduled(func(in *judging.TimingInput) { in.Appointment = &a })
	}
	mine, theirs := assign(ptr("judge-a")), assign(ptr("judge-b"))
	takeover := judging.TakeoverAt(startsAt, nil)

	editable(t, check(mine, startsAt), "is the assigned judge's from the start")
	shut(t, check(mine, before), "the assigned judge still waits for the start", false, &startsAt)

	for name, now := range map[string]time.Time{"before": before, "start": startsAt, "during": during} {
		shut(t, check(theirs, now), "keeps another judge out until the takeover time, "+name, false, &takeover)
	}

	got := check(theirs, during)
	if want := "Another judge is assigned to this presentation. If they have not started 5 minutes in, you can take it."; got.Reason != want {
		t.Errorf("tells another judge why without saying who: got %q", got.Reason)
	}
	if strings.Contains(got.Reason, "judge-b") {
		t.Error("the reason names the judge")
	}

	editable(t, check(theirs, takeover), "lets another judge take it from the takeover time")
	shut(t, check(theirs, takeover.Add(-time.Millisecond)), "1 ms before takeover", false, &takeover)

	other := theirs
	other.PresenceChallengeID = ptr("mlh")
	shut(t, check(other, takeover), "still needs the judge who takes over in a room serving the challenge", false, nil)

	noRoom := theirs
	noRoom.PresenceChallengeID = nil
	shut(t, check(noRoom, during), "names the reservation before the room: joining one does not help yet", false, &takeover)

	if got := check(assign(nil), startsAt); !got.CanEdit {
		t.Errorf("a first-come presentation when nobody is assigned: got %+v", got)
	}

	shortAppt := judging.TimingAppointment{ID: "appt-1", StartsAt: startsAt, DeadlineAt: at("2027-02-08T15:03:00Z"), AssignedJudgeID: ptr("judge-b")}
	shut(t, check(scheduled(func(in *judging.TimingInput) { in.Appointment = &shortAppt }), at("2027-02-08T15:04:00Z")), "lets the end win over the reservation", true, nil)

	own := theirs
	own.Evaluation = evaluationOf(ptr("appt-1"))
	editable(t, check(own, during), "leaves a judge's own evaluation theirs, whoever it was assigned to")

	for name, edit := range map[string]func(*judging.TimingInput){
		"remote":      func(in *judging.TimingInput) { in.Mode = judging.ModeRemote },
		"unscheduled": func(in *judging.TimingInput) { in.Mode = judging.ModeUnscheduled },
		"no schedule": func(in *judging.TimingInput) { in.HasSchedule = false },
	} {
		in := theirs
		edit(&in)
		if got := check(in, during); !got.CanEdit || got.DeadlineAt != nil {
			t.Errorf("ignores an assignment where nothing is timed, %s: got %+v", name, got)
		}
	}
}

func TestReservedReasonHalfMinute(t *testing.T) {
	t.Parallel()
	// A short slot's takeover can fall on a half minute; the reason prints it as
	// JavaScript prints the number.
	in := scheduled(func(in *judging.TimingInput) {
		a := appt
		a.AssignedJudgeID = ptr("judge-b")
		a.Slot = &judging.SlotMinutes{SetupMinutes: 2, JudgingMinutes: 3}
		in.Appointment = &a
	})
	got := judging.CheckTiming(in, during.Add(-3*time.Minute))
	if want := "Another judge is assigned to this presentation. If they have not started 3.5 minutes in, you can take it."; got.Reason != want {
		t.Errorf("got %q", got.Reason)
	}
}
