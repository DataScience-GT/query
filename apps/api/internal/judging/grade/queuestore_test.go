// ports: packages/api/src/services/judging/queue-store.test.ts
package grade_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

var queueNow = at("2027-02-06T15:00:00Z")

func minutesAgo(n int) time.Time   { return queueNow.Add(-time.Duration(n) * time.Minute) }
func minutesAhead(n int) time.Time { return queueNow.Add(time.Duration(n) * time.Minute) }

// queueWorld is an untimed General challenge, a scheduled sponsor challenge, an MLH
// group with a prize inside it, eight projects, and the judge whose queue is read.
type queueWorld struct {
	*world
	general, sponsor, mlh, mongo dbq.JudgingChallenge
	challenges                   []dbq.JudgingChallenge
	entries                      []string
	judge, other                 string
}

func newQueueWorld(t *testing.T) *queueWorld {
	w := newWorld(t)
	q := &queueWorld{world: w, judge: w.judge("member", "Ada"), other: w.judge("member", "Bo")}
	q.general = dbq.JudgingChallenge{ID: w.challenge("General", "unscheduled", true, nil), Label: "General", IsGeneral: true, Mode: "unscheduled"}
	q.sponsor = dbq.JudgingChallenge{ID: w.challenge("Sponsor", "scheduled", false, nil), Label: "Sponsor", Mode: "scheduled"}
	mlh := w.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, is_group) VALUES ($1, 'MLH', 'unscheduled', true) RETURNING id`, w.hack)
	q.mlh = dbq.JudgingChallenge{ID: mlh, Label: "MLH", Mode: "unscheduled", IsGroup: true}
	q.mongo = dbq.JudgingChallenge{ID: w.challenge("Mongo", "unscheduled", false, &mlh), Label: "Mongo", Mode: "unscheduled", ParentID: &mlh}
	q.challenges = []dbq.JudgingChallenge{q.general, q.sponsor, q.mlh, q.mongo}
	for range 8 {
		q.entries = append(q.entries, w.entry("Project"))
	}
	return q
}

// enter puts the entries in the challenge.
func (q *queueWorld) enterAll(challenge dbq.JudgingChallenge, entries ...string) {
	for _, entry := range entries {
		q.enter(entry, challenge.ID)
	}
}

func (q *queueWorld) load(challenge dbq.JudgingChallenge, seat *grade.Seat, filterID string) (grade.Queue, error) {
	return grade.LoadQueue(q.t.Context(), q.pool, grade.QueueInput{HackathonID: q.hack, JudgeID: q.judge, Challenge: challenge, Seat: seat, FilterID: filterID}, queueNow)
}

func (q *queueWorld) mustLoad(challenge dbq.JudgingChallenge, seat *grade.Seat) grade.Queue {
	q.t.Helper()
	queue, err := q.load(challenge, seat, "")
	if err != nil {
		q.t.Fatal(err)
	}
	return queue
}

func (q *queueWorld) draftBy(judge, entry string, updatedAt time.Time, deadline *time.Time, revision int) {
	q.draft(draftOf{judge: judge, entry: entry, challenge: q.general.ID, updatedAt: updatedAt, deadline: deadline, revision: revision})
}

func states(queue grade.Queue, entries []string) map[int]grade.GradingState {
	out := map[int]grade.GradingState{}
	for _, c := range queue.Candidates {
		out[slices.Index(entries, c.EntryID)] = c.Grading
	}
	return out
}

func TestLoadQueue(t *testing.T) {
	t.Parallel()
	t.Run("says where each project stands for the judge", func(t *testing.T) {
		q := newQueueWorld(t)
		q.enterAll(q.general, q.entries[:5]...)
		q.evaluation(q.judge, q.entries[0], q.general.ID)
		q.evaluation(q.other, q.entries[1], q.general.ID)
		q.draftBy(q.other, q.entries[2], minutesAgo(1), nil, 0)
		q.draftBy(q.other, q.entries[3], minutesAgo(60), nil, 0)

		queue := q.mustLoad(q.general, nil)

		want := map[int]grade.GradingState{0: grade.StateMine, 1: grade.StateGraded, 2: grade.StateInProgress, 3: grade.StateOpen, 4: grade.StateOpen}
		if queue.Timed || queue.NeedsRoom || !maps.Equal(states(queue, q.entries), want) {
			t.Errorf("got %+v", queue)
		}
	})

	t.Run("keeps a project the judge only opened on offer to them", func(t *testing.T) {
		q := newQueueWorld(t)
		q.enterAll(q.general, q.entries[:4]...)
		q.evaluation(q.other, q.entries[2], q.general.ID)
		q.evaluation(q.judge, q.entries[3], q.general.ID)
		q.draftBy(q.judge, q.entries[0], minutesAgo(1), nil, 0)
		q.draftBy(q.judge, q.entries[1], minutesAgo(1), nil, 2)
		q.draftBy(q.judge, q.entries[2], minutesAgo(1), nil, 0)
		q.draftBy(q.judge, q.entries[3], minutesAgo(1), nil, 0)

		want := map[int]grade.GradingState{
			// Opened, nothing saved: still on offer.
			0: grade.StateOpen,
			// Saved to: the judge is grading it.
			1: grade.StateMine,
			// Another judge's grade, or the judge's own, wins over an empty draft.
			2: grade.StateGraded,
			3: grade.StateMine,
		}
		if got := states(q.mustLoad(q.general, nil), q.entries); !maps.Equal(got, want) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("has no candidates, and reads no grades, for a challenge without projects", func(t *testing.T) {
		q := newQueueWorld(t)
		db := newRecordingDB(q.pool)
		queue, err := grade.LoadQueue(t.Context(), db, grade.QueueInput{HackathonID: q.hack, JudgeID: q.judge, Challenge: q.general}, queueNow)
		// The schedule, then the projects: nothing else.
		if err != nil || len(queue.Candidates) != 0 || len(db.r.statements()) != 2 {
			t.Errorf("got %+v, %v after %d statements", queue, err, len(db.r.statements()))
		}
	})

	t.Run("leaves out the judge's own team's project", func(t *testing.T) {
		q := newQueueWorld(t)
		q.enterAll(q.general, q.entries[:3]...)
		q.user("competed")
		q.exec(`INSERT INTO judging_entry_member (entry_id, hackathon_id, name, email, user_id) VALUES ($1, $2, 'Linked', 'linked@example.test', 'competed')`, q.entries[1], q.hack)

		queue, err := grade.LoadQueue(t.Context(), q.pool, grade.QueueInput{HackathonID: q.hack, JudgeID: q.judge, Challenge: q.general, Accounts: []string{"competed"}}, queueNow)
		want := map[int]grade.GradingState{0: grade.StateOpen, 2: grade.StateOpen}
		if err != nil || !maps.Equal(states(queue, q.entries), want) {
			t.Errorf("got %+v, %v", queue, err)
		}
	})

	t.Run("narrows the projects to a prize when asked", func(t *testing.T) {
		q := newQueueWorld(t)
		q.enterAll(q.mlh, q.entries[:4]...)
		q.enterAll(q.mongo, q.entries[1])

		queue, err := q.load(q.mlh, nil, q.mongo.ID)
		if err != nil || len(queue.Candidates) != 1 || queue.Candidates[0].EntryID != q.entries[1] {
			t.Errorf("got %+v, %v", queue, err)
		}
	})

	t.Run("is untimed for a scheduled challenge nobody has scheduled yet", func(t *testing.T) {
		q := newQueueWorld(t)
		q.enterAll(q.sponsor, q.entries[0])
		queue := q.mustLoad(q.sponsor, nil)
		if queue.Timed || len(queue.Candidates) != 1 {
			t.Errorf("got %+v", queue)
		}
	})
}

// scheduledWorld is the sponsor challenge under a saved schedule (two minutes to set
// up, six to judge), with the judge seated in a room that serves it and the first
// three projects entered in it.
type scheduledWorld struct {
	*queueWorld
	seat     *grade.Seat
	schedule string
}

func newScheduledWorld(t *testing.T) *scheduledWorld {
	q := newQueueWorld(t)
	q.enterAll(q.sponsor, q.entries[:3]...)
	room := q.room(q.sponsor.ID, "Table 4")
	return &scheduledWorld{queueWorld: q, schedule: q.schedule(2, 6), seat: &grade.Seat{RoomID: room, RoomName: "Table 4", ChallengeID: q.sponsor.ID}}
}

// slot is a presentation of the project in the judge's room that started startedAgo
// minutes ago and has until eight minutes from now. A second apart, so two share a room.
func (s *scheduledWorld) slot(entry int, assigned *string, startedAgo int) {
	start := minutesAgo(startedAgo).Add(time.Duration(entry) * time.Second)
	s.appointment(s.schedule, s.entries[entry], s.sponsor.ID, s.seat.RoomID, start, minutesAhead(8), assigned)
}

func (s *scheduledWorld) candidates() []grade.Candidate {
	return s.mustLoad(s.sponsor, s.seat).Candidates
}

func ids(q *queueWorld, candidates []grade.Candidate) []int {
	out := make([]int, len(candidates))
	for i, c := range candidates {
		out[i] = slices.Index(q.entries, c.EntryID)
	}
	slices.Sort(out)
	return out
}

func TestLoadQueueAtAScheduledChallenge(t *testing.T) {
	t.Parallel()
	t.Run("is timed, and asks a judge seated elsewhere to join the room", func(t *testing.T) {
		s := newScheduledWorld(t)
		db := newRecordingDB(s.pool)
		in := grade.QueueInput{HackathonID: s.hack, JudgeID: s.judge, Challenge: s.sponsor}
		queue, err := grade.LoadQueue(t.Context(), db, in, queueNow)
		if err != nil || !queue.Timed || !queue.NeedsRoom || len(queue.Candidates) != 0 {
			t.Errorf("got %+v, %v", queue, err)
		}
		in.Seat = &grade.Seat{ChallengeID: s.general.ID}
		elsewhere, err := grade.LoadQueue(t.Context(), db, in, queueNow)
		if err != nil || !elsewhere.NeedsRoom {
			t.Errorf("seated elsewhere: %+v, %v", elsewhere, err)
		}
		// Only the schedule was read, both times: no project, no grade.
		if got := len(db.r.statements()); got != 2 {
			t.Errorf("%d statements", got)
		}
	})

	t.Run("offers only the presentations running now in the judge's room", func(t *testing.T) {
		s := newScheduledWorld(t)
		s.appointment(s.schedule, s.entries[0], s.sponsor.ID, s.seat.RoomID, minutesAgo(30), minutesAgo(20), nil)
		s.appointment(s.schedule, s.entries[1], s.sponsor.ID, s.seat.RoomID, minutesAgo(5), minutesAhead(5), nil)
		s.appointment(s.schedule, s.entries[2], s.sponsor.ID, s.seat.RoomID, minutesAhead(20), minutesAhead(30), nil)

		queue := s.mustLoad(s.sponsor, s.seat)

		if !queue.Timed || queue.NeedsRoom || !slices.Equal(ids(s.queueWorld, queue.Candidates), []int{1}) {
			t.Errorf("got %+v", queue)
		}
	})

	t.Run("leaves out a presentation in another room", func(t *testing.T) {
		s := newScheduledWorld(t)
		s.appointment(s.schedule, s.entries[0], s.sponsor.ID, s.room(s.sponsor.ID, "Table 5"), minutesAgo(5), minutesAhead(5), nil)
		if got := s.candidates(); len(got) != 0 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("with a judge assigned to each presentation", func(t *testing.T) {
		t.Run("leaves out a presentation still reserved for another judge", func(t *testing.T) {
			s := newScheduledWorld(t)
			s.slot(0, &s.other, 2)
			s.slot(1, &s.judge, 2)
			s.slot(2, nil, 2)
			if got := ids(s.queueWorld, s.candidates()); !slices.Equal(got, []int{1, 2}) {
				t.Errorf("got %v", got)
			}
		})

		t.Run("says which presentations are the judge's own", func(t *testing.T) {
			s := newScheduledWorld(t)
			s.slot(0, &s.other, 2)
			s.slot(1, &s.judge, 2)
			s.slot(2, nil, 2)
			assigned := map[int]bool{}
			for _, c := range s.candidates() {
				assigned[slices.Index(s.entries, c.EntryID)] = c.Assigned
			}
			if !maps.Equal(assigned, map[int]bool{1: true, 2: false}) {
				t.Errorf("got %v", assigned)
			}
		})

		t.Run("opens a presentation to the judge once its takeover time has passed", func(t *testing.T) {
			s := newScheduledWorld(t)
			// Six minutes in is past the takeover of a slot with two minutes of setup and six
			// of judging (five minutes in); two minutes in is not.
			s.slot(0, &s.other, 6)
			s.slot(1, &s.other, 2)
			got := s.candidates()
			// Open for takeover, not the judge's own.
			if len(got) != 1 || got[0].EntryID != s.entries[0] || got[0].Assigned {
				t.Errorf("got %+v", got)
			}
		})

		t.Run("offers the judge's own presentation before the ones open to everyone", func(t *testing.T) {
			s := newScheduledWorld(t)
			s.slot(0, nil, 2)
			s.slot(1, nil, 2)
			s.slot(2, &s.judge, 2)
			if got := grade.Window(s.judge, s.sponsor.ID, s.candidates(), grade.Unlimited)[0]; got != s.entries[2] {
				t.Errorf("first offered %d", slices.Index(s.entries, got))
			}
		})

		t.Run("still keeps a presentation another judge holds off the judge", func(t *testing.T) {
			s := newScheduledWorld(t)
			s.slot(0, &s.other, 6)
			deadline := minutesAhead(4)
			s.draft(draftOf{judge: s.other, entry: s.entries[0], challenge: s.sponsor.ID, updatedAt: minutesAgo(1), deadline: &deadline, revision: 1})

			got := s.candidates()

			want := []grade.Candidate{{EntryID: s.entries[0], Grading: grade.StateInProgress}}
			if !slices.Equal(got, want) || len(grade.Window(s.judge, s.sponsor.ID, got, grade.Unlimited)) != 0 {
				t.Errorf("got %+v", got)
			}
		})
	})
}

func TestAssertQueueOffers(t *testing.T) {
	t.Parallel()
	offered := func(q *queueWorld, entry string, challenge dbq.JudgingChallenge) error {
		return grade.AssertQueueOffers(q.t.Context(), q.pool, grade.OfferInput{
			HackathonID: q.hack, JudgeID: q.judge, EntryID: entry, Challenge: challenge, Challenges: q.challenges,
		}, queueNow)
	}
	// every project is entered in General.
	general := func(t *testing.T) (*queueWorld, []string) {
		q := newQueueWorld(t)
		q.enterAll(q.general, q.entries...)
		return q, grade.QueueOrder(q.judge, q.general.ID, q.entries)
	}

	t.Run("lets a judge start any of the first projects their queue offers", func(t *testing.T) {
		q, order := general(t)
		for _, entry := range order[:grade.QueueWindowSize] {
			if err := offered(q, entry, q.general); err != nil {
				t.Error(err)
			}
		}
	})

	t.Run("refuses a project further down their queue", func(t *testing.T) {
		q, order := general(t)
		for _, entry := range order[grade.QueueWindowSize:] {
			refusal(t, offered(q, entry, q.general), connect.CodeFailedPrecondition, grade.QueueRefusal)
		}
	})

	t.Run("slides the window past the projects the judge skipped", func(t *testing.T) {
		q, order := general(t)
		skip := order[:grade.QueueWindowSize]
		queue := q.mustLoad(q.general, nil)
		fourth := order[grade.QueueWindowSize]
		if got := grade.NextToGrade(q.judge, q.general.ID, queue.Candidates, skip, grade.QueueWindowSize); got != fourth {
			t.Errorf("offered %s, want %s", got, fourth)
		}
		start := func(entry string) error {
			return grade.AssertQueueOffers(t.Context(), q.pool, grade.OfferInput{
				HackathonID: q.hack, JudgeID: q.judge, EntryID: entry, Challenge: q.general, Challenges: q.challenges, Skip: skip,
			}, queueNow)
		}
		if err := start(fourth); err != nil {
			t.Error(err)
		}
		refusal(t, start(order[0]), connect.CodeFailedPrecondition, grade.QueueRefusal)
		// Without the skips, as a save or submit asks, it is still refused.
		refusal(t, offered(q, fourth, q.general), connect.CodeFailedPrecondition, grade.QueueRefusal)
	})

	t.Run("says what to do instead", func(t *testing.T) {
		if grade.QueueRefusal != "Grade the projects your queue offers so every judge sees a random mix. Use Grade next project." {
			t.Errorf("got %q", grade.QueueRefusal)
		}
	})

	t.Run("slides the window past projects that are graded or held", func(t *testing.T) {
		q, order := general(t)
		q.evaluation(q.other, order[0], q.general.ID)
		q.draftBy(q.other, order[1], minutesAgo(1), nil, 0)
		q.draftBy(q.other, order[2], minutesAgo(2), nil, 0)
		if err := offered(q, order[grade.QueueWindowSize], q.general); err != nil {
			t.Error(err)
		}
	})

	t.Run("does not slide the window past projects the judge only opened", func(t *testing.T) {
		q, order := general(t)
		for _, entry := range order[:grade.QueueWindowSize] {
			q.draftBy(q.judge, entry, minutesAgo(1), nil, 0)
		}
		refusal(t, offered(q, order[grade.QueueWindowSize], q.general), connect.CodeFailedPrecondition, grade.QueueRefusal)

		// Once they save to one, they are grading it, and the window moves on.
		q.exec(`UPDATE judging_evaluation_draft SET revision = 1 WHERE entry_id = $1`, order[0])
		if err := offered(q, order[grade.QueueWindowSize], q.general); err != nil {
			t.Error(err)
		}
	})

	t.Run("does not count a draft left alone past the hold", func(t *testing.T) {
		q, order := general(t)
		q.draftBy(q.other, order[0], queueNow.Add(-grade.GradingHold-time.Minute), nil, 0)
		if err := offered(q, order[0], q.general); err != nil {
			t.Error(err)
		}
	})

	t.Run("asks nothing of a scheduled challenge: the schedule decides", func(t *testing.T) {
		s := newScheduledWorld(t)
		s.enterAll(s.sponsor, s.entries[3:]...)
		db := newRecordingDB(s.pool)
		err := grade.AssertQueueOffers(t.Context(), db, grade.OfferInput{
			HackathonID: s.hack, JudgeID: s.judge, EntryID: s.entries[7], Challenge: s.sponsor, Challenges: s.challenges,
		}, queueNow)
		// It stopped at the schedule: no project was read.
		if err != nil || len(db.r.statements()) != 1 {
			t.Errorf("got %v after %d statements", err, len(db.r.statements()))
		}
	})

	t.Run("still asks it of a scheduled challenge nobody has scheduled yet", func(t *testing.T) {
		q := newQueueWorld(t)
		q.enterAll(q.sponsor, q.entries...)
		worst := grade.QueueOrder(q.judge, q.sponsor.ID, q.entries)[7]
		refusal(t, offered(q, worst, q.sponsor), connect.CodeFailedPrecondition, grade.QueueRefusal)
	})

	t.Run("under a group, with the list narrowed to one prize", func(t *testing.T) {
		// Every project is entered in the group, and some of them in a prize inside it.
		group := func(t *testing.T, prizeOf func(whole []string) []string) (q *queueWorld, whole []string) {
			q = newQueueWorld(t)
			q.enterAll(q.mlh, q.entries...)
			whole = grade.QueueOrder(q.judge, q.mlh.ID, q.entries)
			q.enterAll(q.mongo, prizeOf(whole)...)
			return q, whole
		}

		t.Run("offers a project that tops its prize's queue though it is far down the group's", func(t *testing.T) {
			q, whole := group(t, func(whole []string) []string { return whole[7:] })
			if err := offered(q, whole[7], q.mlh); err != nil {
				t.Error(err)
			}
		})

		t.Run("refuses a project that is outside the window of the group and of its prize", func(t *testing.T) {
			var prize []string
			q, _ := group(t, func(whole []string) []string { prize = whole[3:8]; return prize })
			prizeOrder := grade.QueueOrder(q.judge, q.mlh.ID, prize)
			refusal(t, offered(q, prizeOrder[grade.QueueWindowSize], q.mlh), connect.CodeFailedPrecondition, grade.QueueRefusal)
		})

		t.Run("checks the group first and stops there when it offers the project", func(t *testing.T) {
			q, whole := group(t, func([]string) []string { return nil })
			db := newRecordingDB(q.pool)
			err := grade.AssertQueueOffers(t.Context(), db, grade.OfferInput{
				HackathonID: q.hack, JudgeID: q.judge, EntryID: whole[0], Challenge: q.mlh, Challenges: q.challenges,
			}, queueNow)
			// One queue read (schedule, projects, evaluations, drafts) and no look at prizes.
			if err != nil || len(db.r.statements()) != 4 {
				t.Errorf("got %v after %d statements", err, len(db.r.statements()))
			}
		})
	})
}
