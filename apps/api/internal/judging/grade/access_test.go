// ports: none, new in the Go backend (the TypeScript desk tests reached these through the routers)
package grade_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

func TestJudgingSwitchesAndAssertJudgingOpen(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	set := func(state string) {
		w.exec(`UPDATE judging_config SET state = $1, show_all_scores = true WHERE hackathon_id = $2`, state, w.hack)
	}

	t.Run("reads the state and what it shows", func(t *testing.T) {
		set("closed")
		got, err := grade.JudgingSwitches(t.Context(), w.pool, w.hack)
		if err != nil || got.State != "closed" || !got.ShowAllScores {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("calls an edition with no config row a draft", func(t *testing.T) {
		bare := w.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ('Bare', now(), now()) RETURNING id`)
		got, err := grade.JudgingSwitches(t.Context(), w.pool, bare)
		if err != nil || got.State != "draft" || got.ShowAllScores || got.ClosedAt != nil {
			t.Errorf("got %+v, %v", got, err)
		}
		refusal(t, grade.AssertJudgingOpen(t.Context(), w.pool, bare), connect.CodeFailedPrecondition,
			"Judging has not opened yet. Your answers can be saved once organizers open it.")
	})

	for state, want := range map[string]string{
		"open":   "",
		"draft":  "Judging has not opened yet. Your answers can be saved once organizers open it.",
		"closed": "Judging is closed. Your submitted evaluations are read-only now.",
	} {
		t.Run("a write while judging is "+state, func(t *testing.T) {
			set(state)
			err := grade.AssertJudgingOpen(t.Context(), w.pool, w.hack)
			if want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			refusal(t, err, connect.CodeFailedPrecondition, want)
		})
	}

	t.Run("makes an organiser who closes judging wait for a write under way", func(t *testing.T) {
		set("open")
		ctx := t.Context()
		write, err := w.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = write.Rollback(ctx) }()
		if err := grade.AssertJudgingOpen(ctx, write, w.hack); err != nil {
			t.Fatal(err)
		}

		closed := make(chan error, 1)
		go func() {
			_, err := w.pool.Exec(ctx, `UPDATE judging_config SET state = 'closed' WHERE hackathon_id = $1`, w.hack)
			closed <- err
		}()
		select {
		case err := <-closed:
			t.Fatalf("judging closed under a write: %v", err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := write.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-closed; err != nil {
			t.Fatal(err)
		}
	})
}

func TestAssertGuestSeated(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	challenge := w.challenge("General", "unscheduled", true, nil)
	room := w.room(challenge, "Table 1")
	link := w.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, w.hack, room)
	guestJudge := w.judge("guest", "Grace")
	now := time.Now()

	session := func(admitted bool, expires time.Time) *judging.Principal {
		var admittedAt *time.Time
		if admitted {
			admittedAt = &now
		}
		id := w.id(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, judge_id, admitted_at, expires_at)
			VALUES (md5(random()::text), $1, $2, $3, $4, $5, $6) RETURNING id`, link, room, w.hack, guestJudge, admittedAt, expires)
		return &judging.Principal{Kind: judging.KindGuest, SessionID: id}
	}
	live := now.Add(time.Hour)

	t.Run("lets an admitted guest with a live session write", func(t *testing.T) {
		if err := grade.AssertGuestSeated(t.Context(), w.pool, session(true, live), now); err != nil {
			t.Error(err)
		}
	})
	t.Run("lets a member write", func(t *testing.T) {
		if err := grade.AssertGuestSeated(t.Context(), w.pool, &judging.Principal{Kind: judging.KindMember}, now); err != nil {
			t.Error(err)
		}
	})
	t.Run("refuses a guest nobody has let in", func(t *testing.T) {
		refusal(t, grade.AssertGuestSeated(t.Context(), w.pool, session(false, live), now), connect.CodePermissionDenied, judging.GuestNotAdmitted)
	})
	t.Run("ends a session that expired", func(t *testing.T) {
		refusal(t, grade.AssertGuestSeated(t.Context(), w.pool, session(true, now.Add(-time.Minute)), now), connect.CodeUnauthenticated, judging.GuestSessionEnded)
	})
	t.Run("ends a revoked session, a revoked link and an archived room", func(t *testing.T) {
		revoked := session(true, live)
		w.exec(`UPDATE judging_guest_session SET revoked_at = now() WHERE id = $1`, revoked.SessionID)
		refusal(t, grade.AssertGuestSeated(t.Context(), w.pool, revoked, now), connect.CodeUnauthenticated, judging.GuestSessionEnded)

		for _, kill := range []string{
			`UPDATE judging_room_link SET revoked_at = now()`,
			`UPDATE judging_room SET archived_at = now()`,
		} {
			w.exec(kill)
			refusal(t, grade.AssertGuestSeated(t.Context(), w.pool, session(true, live), now), connect.CodeUnauthenticated, judging.GuestSessionEnded)
		}
	})
}

func TestSeatOf(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	group := w.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, is_group) VALUES ($1, 'MLH', 'unscheduled', true) RETURNING id`, w.hack)
	prize := w.challenge("Mongo", "unscheduled", false, &group)
	challenges := []dbq.JudgingChallenge{{ID: group}, {ID: prize, ParentID: &group}}
	judge := w.judge("member", "Ada")
	room := w.room(prize, "Table 9")

	if seat, err := grade.SeatOf(t.Context(), w.pool, judge, challenges); err != nil || seat != nil {
		t.Fatalf("a judge who sits nowhere: %+v, %v", seat, err)
	}

	w.sit(judge, room)
	// The seat names the root of the challenge the room serves.
	seat, err := grade.SeatOf(t.Context(), w.pool, judge, challenges)
	if err != nil || seat == nil || *seat != (grade.Seat{RoomID: room, RoomName: "Table 9", ChallengeID: group}) {
		t.Fatalf("got %+v, %v", seat, err)
	}

	w.exec(`UPDATE judging_room SET archived_at = now()`)
	if seat, err := grade.SeatOf(t.Context(), w.pool, judge, challenges); err != nil || seat != nil {
		t.Errorf("an archived room: %+v, %v", seat, err)
	}
	w.exec(`UPDATE judging_room SET archived_at = NULL`)
	w.exec(`UPDATE judging_presence SET left_at = now()`)
	if seat, err := grade.SeatOf(t.Context(), w.pool, judge, challenges); err != nil || seat != nil {
		t.Errorf("a judge who left: %+v, %v", seat, err)
	}
}

// accessWorld is a scheduled sponsor challenge with one project, one judge and a room.
type accessWorld struct {
	*world
	in   grade.AccessInput
	room string
	me   string
}

func newAccessWorld(t *testing.T) *accessWorld {
	w := newWorld(t)
	challenge := dbq.JudgingChallenge{ID: w.challenge("Sponsor", "scheduled", false, nil), Label: "Sponsor", Mode: "scheduled"}
	judge := w.judge("member", "Ada")
	return &accessWorld{
		world: w, me: judge, room: w.room(challenge.ID, "Table 4"),
		in: grade.AccessInput{
			HackathonID: w.hack, JudgeID: judge, EntryID: w.entry("Tidewater", challenge.ID), Challenge: challenge,
			Challenges: []dbq.JudgingChallenge{challenge}, Grace: judging.DeadlineGrace,
		},
	}
}

func (a *accessWorld) access(now time.Time) grade.Access {
	a.t.Helper()
	got, err := grade.EvaluationAccess(a.t.Context(), a.pool, a.in, now)
	if err != nil {
		a.t.Fatal(err)
	}
	return got
}

func TestEvaluationAccess(t *testing.T) {
	t.Parallel()
	now := time.Now().Truncate(time.Millisecond)
	// The judge sits in the room, and a presentation of the project started two minutes
	// ago and ends in eight.
	seated := func(t *testing.T, assigned func(a *accessWorld) *string) (*accessWorld, string) {
		a := newAccessWorld(t)
		schedule := a.schedule(2, 6)
		a.sit(a.me, a.room)
		var who *string
		if assigned != nil {
			who = assigned(a)
		}
		return a, a.appointment(schedule, a.in.EntryID, a.in.Challenge.ID, a.room, now.Add(-2*time.Minute), now.Add(8*time.Minute), who)
	}

	t.Run("is untimed until organizers save a schedule", func(t *testing.T) {
		a := newAccessWorld(t)
		got := a.access(now)
		if !got.Timing.CanEdit || got.Presentation != nil || got.ReservedUntil != nil {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("lets a seated judge write during the presentation, and says when it ends", func(t *testing.T) {
		a, appointment := seated(t, nil)
		got := a.access(now)
		if !got.Timing.CanEdit || got.Timing.AppointmentID == nil || *got.Timing.AppointmentID != appointment ||
			got.Timing.DeadlineAt == nil || !got.Timing.DeadlineAt.Equal(now.Add(8*time.Minute)) ||
			got.Presentation == nil || got.Presentation.ID != appointment || got.Presentation.RoomID != a.room {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("asks a judge who sits elsewhere to join the room", func(t *testing.T) {
		a, _ := seated(t, nil)
		a.exec(`UPDATE judging_presence SET left_at = now()`)
		if got := a.access(now); got.Timing.CanEdit || got.Timing.Reason != "Join the room or table that judges this challenge to evaluate this project." {
			t.Errorf("got %+v", got.Timing)
		}
	})

	t.Run("keeps a presentation assigned to another judge from this one until its takeover time", func(t *testing.T) {
		a, _ := seated(t, func(a *accessWorld) *string { return ptr(a.judge("member", "Bo")) })
		got := a.access(now)
		// Five minutes in is when a slot with two minutes of setup and six of judging opens.
		if got.Timing.CanEdit || got.ReservedUntil == nil || !got.ReservedUntil.Equal(now.Add(-2*time.Minute).Add(5*time.Minute)) {
			t.Errorf("got %+v", got)
		}
		// A judge's own evaluation is theirs whoever the presentation was assigned to.
		a.in.Evaluation = &judging.TimingEvaluation{}
		if own := a.access(now); !own.Timing.CanEdit || own.ReservedUntil != nil {
			t.Errorf("own evaluation: %+v", own)
		}
	})

	t.Run("refuses once the presentation's deadline and the grace after it have passed", func(t *testing.T) {
		a, _ := seated(t, nil)
		if got := a.access(now.Add(8*time.Minute + judging.DeadlineGrace)); got.Timing.CanEdit || !got.Timing.Ended {
			t.Errorf("got %+v", got.Timing)
		}
	})
}

func TestWriteEvaluation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	challenge := w.challenge("General", "unscheduled", true, nil)
	entry, judge := w.entry("Tidewater", challenge), w.judge("member", "Ada")
	impact, craft := w.rubric("rating", "Impact", true, nil, 0), w.rubric("rating", "Craft", true, nil, 1)
	feedback := w.rubric("response", "Feedback", false, nil, 2)
	at1 := at("2027-02-06T15:00:00Z")
	at2 := at1.Add(time.Hour)

	answers := func(impactValue int32, response string) grade.CheckedAnswers {
		checked := grade.CheckedAnswers{
			Ratings:    []grade.CheckedRating{{ItemID: impact, Value: impactValue}, {ItemID: craft, Value: 3}},
			IsComplete: true,
		}
		if response != "" {
			checked.Responses = []grade.CheckedResponse{{ItemID: feedback, Value: response, IsPublic: true}}
		}
		return checked
	}
	write := func(in grade.WriteInput) grade.Written {
		t.Helper()
		in.HackathonID, in.JudgeID, in.EntryID, in.ChallengeID = w.hack, judge, entry, challenge
		got, err := grade.WriteEvaluation(t.Context(), w.pool, in)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	first := write(grade.WriteInput{Answers: answers(4, "Clear demo."), At: at1})
	if first.Revision != 1 {
		t.Errorf("first revision %d", first.Revision)
	}
	var submittedAt time.Time
	var auto *time.Time
	var complete bool
	if err := w.pool.QueryRow(t.Context(), `SELECT submitted_at, auto_submitted_at, is_complete FROM judging_evaluation WHERE id = $1`, first.EvaluationID).Scan(&submittedAt, &auto, &complete); err != nil {
		t.Fatal(err)
	}
	if !submittedAt.Equal(at1) || auto != nil || !complete {
		t.Errorf("submitted %v, auto %v, complete %v", submittedAt, auto, complete)
	}
	if w.count(`SELECT count(*) FROM judging_evaluation_rating WHERE evaluation_id = $1`, first.EvaluationID) != 2 ||
		w.count(`SELECT count(*) FROM judging_evaluation_response WHERE evaluation_id = $1 AND value = 'Clear demo.' AND is_public`, first.EvaluationID) != 1 {
		t.Error("ratings or response missing")
	}
	// No appointment, so no schedule to stamp, and the snapshot is keyed by item.
	if w.count(`SELECT count(*) FROM judging_evaluation_revision WHERE evaluation_id = $1 AND revision = 1 AND snapshot->'ratings'->>$2 = '4' AND snapshot->>'isComplete' = 'true' AND snapshot->>'auto' = 'false'`, first.EvaluationID, impact) != 1 {
		t.Error("the revision snapshot is wrong")
	}

	// The next revision replaces the ratings and responses, and keeps the history.
	second := write(grade.WriteInput{Answers: answers(2, ""), Existing: &grade.Existing{ID: first.EvaluationID, Revision: first.Revision}, At: at2})
	if second.EvaluationID != first.EvaluationID || second.Revision != 2 {
		t.Errorf("got %+v", second)
	}
	if w.count(`SELECT count(*) FROM judging_evaluation_rating WHERE evaluation_id = $1 AND item_id = $2 AND value = 2`, first.EvaluationID, impact) != 1 ||
		w.count(`SELECT count(*) FROM judging_evaluation_response WHERE evaluation_id = $1`, first.EvaluationID) != 0 ||
		w.count(`SELECT count(*) FROM judging_evaluation_revision WHERE evaluation_id = $1`, first.EvaluationID) != 2 ||
		w.count(`SELECT count(*) FROM judging_evaluation WHERE id = $1 AND revision = 2 AND updated_at = $2 AND submitted_at = $3`, first.EvaluationID, at2, at1) != 1 {
		t.Error("the revision did not replace the answers")
	}
}
