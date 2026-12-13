// ports: packages/api/src/.internal-tests/assigned-judge.test.ts
package judgingdesk_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

const (
	asgReserved        = "Another judge is assigned to this presentation. If they have not started 5 minutes in, you can take it."
	asgGradedElsewhere = "Another judge has already graded this project for Best Use of AI. Each project is graded once."
	asgBeingGraded     = "Another judge is grading this project right now. Pick another one."
)

// asgWorld is a table judge seated at the sponsor's table, with a schedule saved, and a
// second judge for presentations to be assigned to. The sponsor's challenge is
// scheduled, so each presentation is timed.
type asgWorld struct {
	*rig
	general, sponsor, item, plan, table, project string
	// me is the desk row of the judge who calls, as the user meUser; other is another judge.
	me, meUser, other string
}

func newAsgWorld(t *testing.T) *asgWorld { return asgBuild(newRig(t)) }

func asgBuild(r *rig) *asgWorld {
	w := &asgWorld{rig: r}
	w.general = r.challenge("General", "unscheduled", true, nil)
	w.sponsor = r.challenge("Best Use of AI", "scheduled", false, nil)
	w.item = r.rubric("rating", "Impact", true, nil, 0)
	w.project = r.entry("Tidewater", w.sponsor)
	w.plan = r.schedule(2, 6)
	w.table = r.room(w.sponsor, "Table 4")
	w.meUser, w.me = r.checkedInJudge("grace")
	_, w.other = r.checkedInJudge("other")
	r.sit(w.me, w.table)
	return w
}

// crowd is the world's project and two more at the sponsor's challenge.
func (w *asgWorld) crowd() []string {
	return []string{w.project, w.entry("Undertow", w.sponsor), w.entry("Riptide", w.sponsor)}
}

// crowdAt is crowd with a presentation for each project, starting at the offset from now.
// who names the judge each is assigned to: "me", "other" or "" for none.
func (w *asgWorld) crowdAt(who [3]string, startsAt [3]time.Duration) []string {
	assigned := map[string]*string{"": nil, "me": &w.me, "other": &w.other}
	entries := w.crowd()
	for i, entry := range entries {
		w.slotAt(entry, assigned[who[i]], asgAt(startsAt[i]))
	}
	return entries
}

// asgAt is a time offset from now, in whole milliseconds as the desk tells them.
func asgAt(offset time.Duration) time.Time { return time.Now().Add(offset).Truncate(time.Millisecond) }

// slotAt is the presentation of the entry at the sponsor's table, assigned to a judge
// (nil for none), which runs for 10 minutes.
func (w *asgWorld) slotAt(entry string, assigned *string, startsAt time.Time) string {
	return w.appointment(w.plan, entry, w.sponsor, w.table, startsAt, startsAt.Add(10*time.Minute), assigned)
}

// slot is slotAt for a presentation that started `started` ago.
func (w *asgWorld) slot(entry string, assigned *string, started time.Duration) string {
	return w.slotAt(entry, assigned, asgAt(-started))
}

func (w *asgWorld) ok(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

// asgMsg is what a call answered, or its error.
func asgMsg[T any](got *connect.Response[T], err error) (*T, error) {
	if err != nil {
		return nil, err
	}
	return got.Msg, nil
}

func (w *asgWorld) save() (*queryv1.JudgingDeskServiceSaveDraftResponse, error) {
	return asgMsg(w.as(w.meUser).SaveDraft(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSaveDraftRequest{
		HackathonId: w.hack, EntryId: w.project, ChallengeId: w.sponsor, Ratings: map[string]int32{w.item: 4},
	})))
}

func (w *asgWorld) start() (*queryv1.JudgingDeskServiceStartGradingResponse, error) {
	return asgMsg(w.as(w.meUser).StartGrading(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceStartGradingRequest{
		HackathonId: w.hack, EntryId: w.project, ChallengeId: &w.sponsor,
	})))
}

func (w *asgWorld) submit() (*queryv1.JudgingDeskServiceSubmitResponse, error) {
	return asgMsg(w.as(w.meUser).Submit(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSubmitRequest{
		HackathonId: w.hack, EntryId: w.project, ChallengeId: w.sponsor, Ratings: map[string]int32{w.item: 4},
	})))
}

func (w *asgWorld) sheet(challenge string) (*queryv1.JudgingDeskServiceProjectResponse, error) {
	return asgMsg(w.as(w.meUser).Project(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectRequest{
		HackathonId: w.hack, EntryId: w.project, ChallengeId: &challenge,
	})))
}

func (w *asgWorld) list() (*queryv1.JudgingDeskServiceProjectsResponse, error) {
	return asgMsg(w.as(w.meUser).Projects(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectsRequest{
		HackathonId: w.hack, ChallengeId: &w.sponsor,
	})))
}

func (w *asgWorld) next(skip ...string) (*queryv1.JudgingDeskServiceNextProjectResponse, error) {
	return asgMsg(w.as(w.meUser).NextProject(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceNextProjectRequest{
		HackathonId: w.hack, ChallengeId: &w.sponsor, Skip: skip,
	})))
}

func (w *asgWorld) itinerary() (*queryv1.JudgingDeskServiceItineraryResponse, error) {
	return asgMsg(w.as(w.meUser).Itinerary(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceItineraryRequest{HackathonId: w.hack})))
}

func (w *asgWorld) release(challenge *string) (*queryv1.JudgingDeskServiceReleaseGradingResponse, error) {
	return asgMsg(w.as(w.meUser).ReleaseGrading(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceReleaseGradingRequest{
		HackathonId: w.hack, EntryId: w.project, ChallengeId: challenge,
	})))
}

func (w *asgWorld) mine() (*queryv1.JudgingDeskServiceMyEvaluationsResponse, error) {
	return asgMsg(w.as(w.meUser).MyEvaluations(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceMyEvaluationsRequest{HackathonId: w.hack})))
}

// asgWays are the three ways in to a write on the project.
var asgWays = []struct {
	name string
	do   func(*asgWorld) error
	// table is the one the way leaves a row in.
	table string
}{
	{"save", func(w *asgWorld) error { _, err := w.save(); return err }, "judging_evaluation_draft"},
	{"start", func(w *asgWorld) error { _, err := w.start(); return err }, "judging_evaluation_draft"},
	{"submit", func(w *asgWorld) error { _, err := w.submit(); return err }, "judging_evaluation"},
}

// noWrites fails the test if the judge holds a draft or an evaluation of anything.
func (w *asgWorld) noWrites() {
	w.t.Helper()
	for _, table := range []string{"judging_evaluation_draft", "judging_evaluation"} {
		if n := w.count(`SELECT count(*)::int FROM `+table+` WHERE judge_id = $1`, w.me); n != 0 {
			w.t.Errorf("%s holds %d rows of the judge", table, n)
		}
	}
}

// draftRow is the presentation and deadline the judge's draft carries.
func (w *asgWorld) draftRow() (appointment *string, deadline *time.Time) {
	w.t.Helper()
	w.ok(w.pool.QueryRow(w.t.Context(), `SELECT appointment_id, deadline_at FROM judging_evaluation_draft WHERE judge_id = $1 AND entry_id = $2`,
		w.me, w.project).Scan(&appointment, &deadline))
	return appointment, deadline
}

// saidNothingOf fails the test if the answer names who, a judge the answer never names.
func (w *asgWorld) saidNothingOf(who string, answer proto.Message) {
	w.t.Helper()
	if strings.Contains(protojson.Format(answer), who) {
		w.t.Errorf("the answer names the other judge: %v", answer)
	}
}

// asgFirst is where the first statement holding all the parts is, or -1.
func asgFirst(statements []statement, parts ...string) int {
	return slices.IndexFunc(statements, func(s statement) bool {
		return !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(s.sql, part) })
	})
}

func TestAsgClaimingAPresentationAssignedToAJudge(t *testing.T) {
	t.Parallel()
	t.Run("lets the assigned judge claim it as it starts", func(t *testing.T) {
		w := newAsgWorld(t)
		// A second in: the desk's clock is cut to whole milliseconds, so one that starts this
		// instant can lie just ahead of it.
		w.slot(w.project, &w.me, time.Second)
		got, err := w.save()
		w.ok(err)
		if got.Revision != 1 || w.drafts(w.me, w.project) != 1 {
			t.Errorf("revision %d, %d drafts", got.Revision, w.drafts(w.me, w.project))
		}
	})

	t.Run("keeps another judge off until the takeover time, on every way in", func(t *testing.T) {
		for _, way := range asgWays {
			t.Run(way.name, func(t *testing.T) {
				w := newAsgWorld(t)
				w.slot(w.project, &w.other, judging.TakeoverAfter-time.Minute)
				refusal(t, way.do(w), connect.CodeFailedPrecondition, asgReserved)
				w.noWrites()
			})
		}
	})

	t.Run("refuses another judge from the very start of the presentation", func(t *testing.T) {
		w := newAsgWorld(t)
		w.slot(w.project, &w.other, 0)
		_, err := w.save()
		refusal(t, err, connect.CodeFailedPrecondition, asgReserved)
	})

	t.Run("reads the assignment under the grading lock, after the judge's own draft", func(t *testing.T) {
		// Two judges reaching for it at the takeover time queue on the lock, and the second
		// then sees the first one's draft.
		for _, way := range asgWays {
			t.Run(way.name, func(t *testing.T) {
				r, rec := newRecordedRig(t)
				w := asgBuild(r)
				w.slot(w.project, &w.other, time.Minute)
				rec.reset()
				refusal(t, way.do(w), connect.CodeFailedPrecondition, asgReserved)

				statements := rec.statements()
				ownDraft := asgFirst(statements, "FROM judging_evaluation_draft", "FOR UPDATE")
				lock := asgFirst(statements, "pg_advisory_xact_lock")
				assignment := asgFirst(statements, "FROM judging_appointment")
				if ownDraft < 0 || lock <= ownDraft || assignment <= lock {
					t.Errorf("the judge's draft is locked at %d, the grading lock taken at %d, the assignment read at %d", ownDraft, lock, assignment)
				}
			})
		}
	})

	t.Run("lets another judge take it once the takeover time has passed", func(t *testing.T) {
		for _, way := range asgWays {
			t.Run(way.name, func(t *testing.T) {
				w := newAsgWorld(t)
				w.slot(w.project, &w.other, judging.TakeoverAfter+time.Minute)
				w.ok(way.do(w))
				if n := w.count(`SELECT count(*)::int FROM `+way.table+` WHERE judge_id = $1`, w.me); n != 1 {
					t.Errorf("%s holds %d rows of the judge", way.table, n)
				}
			})
		}
	})

	t.Run("refuses a takeover when the assigned judge already holds a draft", func(t *testing.T) {
		// Opened with nothing saved holds until the deadline, as a saved one does.
		held := []struct {
			name      string
			updatedAt time.Time
			deadline  *time.Time
		}{
			{"held to its deadline", time.Now().Add(-judging.TakeoverAfter), ptr(minutesAhead(4))},
			{"saved a minute ago", minutesAgo(1), nil},
		}
		for _, draft := range held {
			for _, way := range asgWays {
				t.Run(draft.name+", "+way.name, func(t *testing.T) {
					w := newAsgWorld(t)
					w.slot(w.project, &w.other, judging.TakeoverAfter+time.Minute)
					w.draft(draftOf{judge: w.other, entry: w.project, challenge: w.sponsor, updatedAt: draft.updatedAt, deadline: draft.deadline})
					refusal(t, way.do(w), connect.CodeAlreadyExists, asgBeingGraded)
					w.noWrites()
				})
			}
		}
	})

	t.Run("refuses a takeover when the assigned judge already graded it", func(t *testing.T) {
		w := newAsgWorld(t)
		w.slot(w.project, &w.other, judging.TakeoverAfter+time.Minute)
		w.evaluation(w.other, w.project, w.sponsor)
		_, err := w.save()
		refusal(t, err, connect.CodeAlreadyExists, asgGradedElsewhere)
		w.noWrites()
	})

	t.Run("leaves a presentation nobody is assigned to open from the start", func(t *testing.T) {
		w := newAsgWorld(t)
		w.slot(w.project, nil, time.Minute)
		got, err := w.save()
		w.ok(err)
		if got.Revision != 1 || w.drafts(w.me, w.project) != 1 {
			t.Errorf("revision %d, %d drafts", got.Revision, w.drafts(w.me, w.project))
		}
	})

	t.Run("leaves a judge editing their own evaluation alone, whoever was assigned", func(t *testing.T) {
		w := newAsgWorld(t)
		slot := w.slot(w.project, &w.other, time.Minute)
		w.exec(`UPDATE judging_evaluation SET appointment_id = $1 WHERE id = $2`, slot, w.evaluation(w.me, w.project, w.sponsor))
		got, err := w.save()
		w.ok(err)
		if got.Revision != 1 {
			t.Errorf("revision %d", got.Revision)
		}
	})

	t.Run("does not care who is assigned at a challenge that is not timed", func(t *testing.T) {
		w := newAsgWorld(t)
		w.exec(`UPDATE judging_challenge SET mode = 'unscheduled' WHERE id = $1`, w.sponsor)
		w.slot(w.project, &w.other, time.Minute)
		got, err := w.save()
		w.ok(err)
		if got.Revision != 1 {
			t.Errorf("revision %d", got.Revision)
		}
	})
}

// The deadline passed five seconds ago, inside the write grace, so a write still lands.
// The draft has to carry the deadline, or nothing ever submits it for the judge.
func TestAsgAFirstSaveInTheWriteGraceWindow(t *testing.T) {
	t.Parallel()
	late := func(t *testing.T) (*asgWorld, time.Time, string) {
		w := newAsgWorld(t)
		deadline := asgAt(-5 * time.Second)
		return w, deadline, w.appointment(w.plan, w.project, w.sponsor, w.table, asgAt(-8*time.Minute), deadline, &w.me)
	}
	carries := func(t *testing.T, w *asgWorld, deadline time.Time, slot string) {
		t.Helper()
		appointment, stamped := w.draftRow()
		if appointment == nil || *appointment != slot || stamped == nil || !stamped.Equal(deadline) {
			t.Errorf("the draft carries presentation %v and deadline %v, want %s and %v", appointment, stamped, slot, deadline)
		}
	}

	t.Run("stamps the presentation's deadline on the draft", func(t *testing.T) {
		w, deadline, slot := late(t)
		got, err := w.save()
		w.ok(err)
		if got.Revision != 1 || !got.DeadlineAt.AsTime().Equal(deadline) {
			t.Errorf("got %v, want revision 1 and deadline %v", got, deadline)
		}
		carries(t, w, deadline, slot)
	})

	t.Run("stamps it when the judge opens the project", func(t *testing.T) {
		w, deadline, slot := late(t)
		got, err := w.start()
		w.ok(err)
		if !got.Held || !got.DeadlineAt.AsTime().Equal(deadline) {
			t.Errorf("got %v, want held with deadline %v", got, deadline)
		}
		carries(t, w, deadline, slot)
	})

	t.Run("is submitted for the judge as of the deadline", func(t *testing.T) {
		w, deadline, slot := late(t)
		_, err := w.save()
		w.ok(err)

		w.ok(grade.ReconcileDueDrafts(t.Context(), w.pool, w.hack, deadline.Add(judging.DeadlineGrace)))

		var appointment *string
		var submittedAt, autoSubmittedAt *time.Time
		w.ok(w.pool.QueryRow(t.Context(), `SELECT appointment_id, submitted_at, auto_submitted_at FROM judging_evaluation WHERE judge_id = $1`,
			w.me).Scan(&appointment, &submittedAt, &autoSubmittedAt))
		if appointment == nil || *appointment != slot || submittedAt == nil || !submittedAt.Equal(deadline) || autoSubmittedAt == nil || !autoSubmittedAt.Equal(deadline) {
			t.Errorf("evaluation of presentation %v, submitted at %v, auto-submitted at %v, want %s and %v", appointment, submittedAt, autoSubmittedAt, slot, deadline)
		}
		if n := w.drafts(w.me, w.project); n != 0 {
			t.Errorf("%d drafts left", n)
		}
	})

	t.Run("still never times an edit of a submitted evaluation", func(t *testing.T) {
		w, _, slot := late(t)
		w.exec(`UPDATE judging_evaluation SET appointment_id = $1 WHERE id = $2`, slot, w.evaluation(w.me, w.project, w.sponsor))
		got, err := w.save()
		w.ok(err)
		_, stamped := w.draftRow()
		if got.Revision != 1 || got.DeadlineAt != nil || stamped != nil {
			t.Errorf("got %v, and the draft carries deadline %v", got, stamped)
		}
	})
}

func TestAsgDeskProjectForAPresentationAssignedToAJudge(t *testing.T) {
	t.Parallel()
	t.Run("is reserved for another judge, with when it opens and no name", func(t *testing.T) {
		w := newAsgWorld(t)
		startsAt := asgAt(-2 * time.Minute)
		w.slotAt(w.project, &w.other, startsAt)
		got, err := w.sheet(w.sponsor)
		w.ok(err)

		a := got.Access
		if got.Grading != "reserved" || a.CanEdit || a.GetReason() != asgReserved || a.GradedElsewhere || a.NeedsRoom || a.Ended || a.DeadlineAt != nil {
			t.Errorf("got %v, access %v", got.Grading, a)
		}
		if !a.OpensAt.AsTime().Equal(startsAt.Add(judging.TakeoverAfter)) {
			t.Errorf("opens at %v, want %v", a.OpensAt.AsTime(), startsAt.Add(judging.TakeoverAfter))
		}
		// Still there to read.
		if got.Entry.Title != "Tidewater" {
			t.Errorf("title %q", got.Entry.Title)
		}
		w.saidNothingOf(w.other, got)
	})

	t.Run("is open once the takeover time has passed", func(t *testing.T) {
		w := newAsgWorld(t)
		w.slot(w.project, &w.other, judging.TakeoverAfter+time.Minute)
		got, err := w.sheet(w.sponsor)
		w.ok(err)
		if got.Grading != "open" || !got.Access.CanEdit || got.Access.Reason != nil {
			t.Errorf("got %v, access %v", got.Grading, got.Access)
		}
		w.saidNothingOf(w.other, got)
	})

	t.Run("is being graded, not reserved, once the assigned judge has started", func(t *testing.T) {
		w := newAsgWorld(t)
		w.slot(w.project, &w.other, 2*time.Minute)
		w.draft(draftOf{judge: w.other, entry: w.project, challenge: w.sponsor, updatedAt: minutesAgo(1)})
		got, err := w.sheet(w.sponsor)
		w.ok(err)
		if got.Grading != "in_progress" || got.Access.CanEdit || got.Access.GetReason() != asgBeingGraded || !got.Access.GradedElsewhere {
			t.Errorf("got %v, access %v", got.Grading, got.Access)
		}
		w.saidNothingOf(w.other, got)
	})

	t.Run("shows the assigned judge nothing new: it is theirs to write", func(t *testing.T) {
		w := newAsgWorld(t)
		w.slot(w.project, &w.me, 2*time.Minute)
		got, err := w.sheet(w.sponsor)
		w.ok(err)
		a := got.Access
		if got.Grading != "open" || !a.CanEdit || a.Reason != nil || a.OpensAt != nil || a.GradedElsewhere {
			t.Errorf("got %v, access %v", got.Grading, a)
		}
	})

	t.Run("is open as before where nobody is assigned", func(t *testing.T) {
		w := newAsgWorld(t)
		w.slot(w.project, nil, 2*time.Minute)
		got, err := w.sheet(w.sponsor)
		w.ok(err)
		if got.Grading != "open" || !got.Access.CanEdit {
			t.Errorf("got %v, access %v", got.Grading, got.Access)
		}
	})
}

// asgListed is one project of the list, as the tests compare it.
type asgListed struct {
	id, grading   string
	assignedToYou bool
}

func asgRows(list *queryv1.JudgingDeskServiceProjectsResponse) []asgListed {
	var rows []asgListed
	for _, p := range list.Projects {
		rows = append(rows, asgListed{p.Id, p.Grading, p.AssignedToYou})
	}
	return rows
}

func asgItem(t *testing.T, list *queryv1.JudgingDeskServiceProjectsResponse, id string) *queryv1.JudgingDeskServiceProjectItem {
	t.Helper()
	i := slices.IndexFunc(list.Projects, func(p *queryv1.JudgingDeskServiceProjectItem) bool { return p.Id == id })
	if i < 0 {
		t.Fatalf("%s is not listed: %v", id, list)
	}
	return list.Projects[i]
}

func TestAsgDeskProjectsWithAssignedPresentations(t *testing.T) {
	t.Parallel()
	t.Run("puts the judge's assigned presentations first, in start order, marked", func(t *testing.T) {
		w := newAsgWorld(t)
		e := w.crowdAt([3]string{"", "me", "me"}, [3]time.Duration{10 * time.Minute, 40 * time.Minute, 20 * time.Minute})
		got, err := w.list()
		w.ok(err)

		want := []asgListed{{e[2], "open", true}, {e[1], "open", true}, {e[0], "open", false}}
		if rows := asgRows(got); !slices.Equal(rows, want) {
			t.Errorf("got %v, want %v", rows, want)
		}
	})

	t.Run("lists the rest in start order as before", func(t *testing.T) {
		w := newAsgWorld(t)
		e := w.crowdAt([3]string{}, [3]time.Duration{30 * time.Minute, 10 * time.Minute, 20 * time.Minute})
		got, err := w.list()
		w.ok(err)

		want := []asgListed{{e[1], "open", false}, {e[2], "open", false}, {e[0], "open", false}}
		if rows := asgRows(got); !slices.Equal(rows, want) {
			t.Errorf("got %v, want %v", rows, want)
		}
	})

	t.Run("shows a presentation kept for another judge as reserved, after the open ones", func(t *testing.T) {
		w := newAsgWorld(t)
		e := w.crowd()
		started := asgAt(-2 * time.Minute)
		w.slotAt(e[0], &w.other, started)
		w.slotAt(e[1], nil, asgAt(40*time.Minute))
		w.slotAt(e[2], &w.me, asgAt(20*time.Minute))
		got, err := w.list()
		w.ok(err)

		want := []asgListed{{e[2], "open", true}, {e[1], "open", false}, {e[0], "reserved", false}}
		if rows := asgRows(got); !slices.Equal(rows, want) {
			t.Errorf("got %v, want %v", rows, want)
		}
		if until := asgItem(t, got, e[0]).ReservedUntil; !until.AsTime().Equal(started.Add(judging.TakeoverAfter)) {
			t.Errorf("reserved until %v, want %v", until.AsTime(), started.Add(judging.TakeoverAfter))
		}
		if until := asgItem(t, got, e[1]).ReservedUntil; until != nil {
			t.Errorf("an open project is reserved until %v", until.AsTime())
		}
	})

	t.Run("opens it to the judge once the takeover time has passed", func(t *testing.T) {
		w := newAsgWorld(t)
		e := w.crowdAt([3]string{"other", "me", "me"}, [3]time.Duration{-judging.TakeoverAfter - time.Minute, 40 * time.Minute, 20 * time.Minute})
		got, err := w.list()
		w.ok(err)

		if p := asgItem(t, got, e[0]); p.Grading != "open" || p.ReservedUntil != nil || p.AssignedToYou {
			t.Errorf("got %v", p)
		}
	})

	t.Run("never says which judge", func(t *testing.T) {
		w := newAsgWorld(t)
		w.crowdAt([3]string{"other", "other", "me"}, [3]time.Duration{-2 * time.Minute, -judging.TakeoverAfter - time.Minute, 20 * time.Minute})
		got, err := w.list()
		w.ok(err)
		w.saidNothingOf(w.other, got)
	})
}

func TestAsgDeskNextProjectWithAssignedPresentations(t *testing.T) {
	t.Parallel()
	offered := func(t *testing.T, w *asgWorld, want string, skip ...string) {
		t.Helper()
		got, err := w.next(skip...)
		w.ok(err)
		if got.GetEntryId() != want {
			t.Errorf("sent to %q, want %q", got.GetEntryId(), want)
		}
	}

	t.Run("sends the judge to their own assigned presentation first", func(t *testing.T) {
		// Whatever place the queue would give each, the assigned one leads.
		w := newAsgWorld(t)
		pool := w.crowdAt([3]string{}, [3]time.Duration{-2 * time.Minute, -3 * time.Minute, -4 * time.Minute})
		for _, mine := range pool {
			w.exec(`UPDATE judging_appointment SET assigned_judge_id = CASE WHEN entry_id = $1 THEN $2::uuid END`, mine, w.me)
			offered(t, w, mine)
		}
	})

	t.Run("then offers one open for takeover, never one still reserved", func(t *testing.T) {
		w := newAsgWorld(t)
		pool := w.crowdAt([3]string{"other", "other", "other"}, [3]time.Duration{-2 * time.Minute, -judging.TakeoverAfter - time.Minute, -time.Minute})
		offered(t, w, pool[1])
	})

	t.Run("is nothing when every running presentation is reserved for others", func(t *testing.T) {
		w := newAsgWorld(t)
		pool := w.crowd()
		w.slot(pool[0], &w.other, 2*time.Minute)
		w.slot(pool[1], &w.other, time.Minute)
		got, err := w.next()
		w.ok(err)
		if got.EntryId != nil || got.NeedsRoom {
			t.Errorf("got %v", got)
		}
	})

	t.Run("passes over an assigned presentation the judge skipped", func(t *testing.T) {
		w := newAsgWorld(t)
		pool := w.crowdAt([3]string{"me", "", "other"}, [3]time.Duration{-2 * time.Minute, -3 * time.Minute, -time.Minute})
		offered(t, w, pool[1], pool[0])
	})

	t.Run("leaves an untimed challenge to its queue window", func(t *testing.T) {
		w := newAsgWorld(t)
		w.exec(`UPDATE judging_challenge SET mode = 'unscheduled' WHERE id = $1`, w.sponsor)
		// Assignments mean nothing where nothing is timed.
		pool := w.crowdAt([3]string{"other", "other", "other"}, [3]time.Duration{-time.Minute, -2 * time.Minute, -3 * time.Minute})
		got, err := w.next()
		w.ok(err)
		if !slices.Contains(pool, got.GetEntryId()) {
			t.Errorf("sent to %q, want one of %v", got.GetEntryId(), pool)
		}
	})
}

func TestAsgDeskItinerary(t *testing.T) {
	t.Parallel()
	// seen is each presentation of the answer, as the tests compare it.
	type seen struct {
		entry             string
		graded, takenOver bool
	}

	t.Run("lists the judge's own presentations with where, when and what challenge", func(t *testing.T) {
		w := newAsgWorld(t)
		undertow := w.entry("Undertow", w.general)
		building := w.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, 'Klaus') RETURNING id`, w.hack)
		w.exec(`UPDATE judging_room SET kind = 'table', building_id = $2 WHERE id = $1`, w.table, building)
		hall := w.room(w.general, "1116")
		w.slotAt(w.project, &w.me, asgAt(10*time.Minute))
		w.appointment(w.plan, undertow, w.general, hall, asgAt(11*time.Minute), asgAt(21*time.Minute), &w.me)
		got, err := w.itinerary()
		w.ok(err)

		if len(got.Presentations) != 2 {
			t.Fatalf("got %v", got)
		}
		first, second := got.Presentations[0], got.Presentations[1]
		if first.EntryId != w.project || first.Title != "Tidewater" || first.RoomId != w.table || first.RoomName != "Table 4" || first.RoomKind != "table" ||
			first.GetBuildingName() != "Klaus" || first.ChallengeId != w.sponsor || first.ChallengeLabel != "Best Use of AI" ||
			first.Graded || first.TakenOver || !first.InRoom || first.StartsAt == nil || first.DeadlineAt == nil {
			t.Errorf("got %v", first)
		}
		// Seated at the sponsor's table: the other is in a room the judge is not in.
		if second.ChallengeLabel != "General" || second.InRoom {
			t.Errorf("got %v", second)
		}
		if !slices.Equal(*w.rebalanced, []string{w.hack}) {
			t.Errorf("re-balanced %v", *w.rebalanced)
		}
	})

	t.Run("asks only for the judge's own presentations that have not ended", func(t *testing.T) {
		w := newAsgWorld(t)
		ended, withdrawn, taken := w.entry("Riptide", w.sponsor), w.entry("Withdrawn", w.sponsor), w.entry("Undertow", w.sponsor)
		w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, withdrawn)
		w.slotAt(w.project, &w.me, asgAt(10*time.Minute))
		w.slotAt(taken, &w.other, asgAt(11*time.Minute))
		w.slotAt(withdrawn, &w.me, asgAt(12*time.Minute))
		w.appointment(w.plan, ended, w.sponsor, w.table, asgAt(-30*time.Minute), asgAt(-10*time.Minute), &w.me)
		got, err := w.itinerary()
		w.ok(err)

		if len(got.Presentations) != 1 || got.Presentations[0].EntryId != w.project {
			t.Errorf("got %v", got)
		}
	})

	t.Run("says a presentation is graded, or that another judge has taken it, without who", func(t *testing.T) {
		w := newAsgWorld(t)
		e := w.crowdAt([3]string{"me", "me", "me"}, [3]time.Duration{10 * time.Minute, 11 * time.Minute, 12 * time.Minute})
		w.evaluation(w.other, e[0], w.sponsor)
		w.draft(draftOf{judge: w.other, entry: e[1], challenge: w.sponsor, updatedAt: minutesAgo(1), deadline: ptr(minutesAhead(5))})
		// A stale draft holds nothing.
		w.draft(draftOf{judge: w.other, entry: e[2], challenge: w.sponsor, updatedAt: time.Now().Add(-grade.GradingHold - time.Minute)})
		got, err := w.itinerary()
		w.ok(err)

		var rows []seen
		for _, p := range got.Presentations {
			rows = append(rows, seen{p.EntryId, p.Graded, p.TakenOver})
		}
		want := []seen{{e[0], true, false}, {e[1], false, true}, {e[2], false, false}}
		if !slices.Equal(rows, want) {
			t.Errorf("got %v, want %v", rows, want)
		}
		w.saidNothingOf(w.other, got)
	})

	t.Run("is empty when the judge has nothing assigned, and before a schedule is saved", func(t *testing.T) {
		w := newAsgWorld(t)
		none, err := w.itinerary()
		w.ok(err)
		if len(none.Presentations) != 0 {
			t.Errorf("got %v", none)
		}

		w.slotAt(w.project, &w.me, asgAt(10*time.Minute))
		some, err := w.itinerary()
		w.ok(err)
		if len(some.Presentations) != 1 {
			t.Fatalf("got %v", some)
		}
		// The presentations go with the schedule they were made for.
		w.exec(`DELETE FROM judging_schedule WHERE id = $1`, w.plan)
		unscheduled, err := w.itinerary()
		w.ok(err)
		if len(unscheduled.Presentations) != 0 {
			t.Errorf("got %v", unscheduled)
		}
	})
}

func TestAsgDeskReleaseGrading(t *testing.T) {
	t.Parallel()
	// opened is a draft the judge opened and never saved to.
	opened := func(w *asgWorld) string {
		return w.draft(draftOf{judge: w.me, entry: w.project, challenge: w.sponsor})
	}
	released := func(t *testing.T, w *asgWorld, challenge *string, want bool) {
		t.Helper()
		got, err := w.release(challenge)
		w.ok(err)
		if got.Released != want {
			t.Errorf("released %v, want %v", got.Released, want)
		}
	}
	kept := func(t *testing.T, w *asgWorld) {
		t.Helper()
		if n := w.drafts(w.me, w.project); n != 1 {
			t.Errorf("%d drafts kept", n)
		}
	}

	t.Run("deletes a draft the judge opened and never saved, locking it first", func(t *testing.T) {
		r, rec := newRecordedRig(t)
		w := asgBuild(r)
		opened(w)
		rec.reset()
		released(t, w, &w.sponsor, true)

		if n := w.drafts(w.me, w.project); n != 0 {
			t.Errorf("%d drafts left", n)
		}
		statements := rec.statements()
		read, gone := asgFirst(statements, "FROM judging_evaluation_draft", "FOR UPDATE"), asgFirst(statements, "DELETE FROM judging_evaluation_draft")
		if read < 0 || gone <= read {
			t.Errorf("the draft is read under lock at %d, deleted at %d", read, gone)
		}
	})

	t.Run("only touches the judge's own draft", func(t *testing.T) {
		w := newAsgWorld(t)
		other := w.entry("Undertow", w.sponsor)
		opened(w)
		w.draft(draftOf{judge: w.other, entry: w.project, challenge: w.sponsor})
		w.draft(draftOf{judge: w.me, entry: other, challenge: w.sponsor})
		released(t, w, &w.sponsor, true)

		if mine, theirs, elsewhere := w.drafts(w.me, w.project), w.drafts(w.other, w.project), w.drafts(w.me, other); mine != 0 || theirs != 1 || elsewhere != 1 {
			t.Errorf("drafts left: the judge's of the project %d, another judge's %d, the judge's of another project %d", mine, theirs, elsewhere)
		}
	})

	t.Run("keeps a draft the judge has saved to", func(t *testing.T) {
		w := newAsgWorld(t)
		w.draft(draftOf{judge: w.me, entry: w.project, challenge: w.sponsor, revision: 1})
		released(t, w, &w.sponsor, false)
		kept(t, w)
	})

	t.Run("keeps a draft of a project the judge has graded", func(t *testing.T) {
		w := newAsgWorld(t)
		opened(w)
		w.evaluation(w.me, w.project, w.sponsor)
		released(t, w, &w.sponsor, false)
		kept(t, w)
	})

	t.Run("is nothing when the judge holds no draft", func(t *testing.T) {
		w := newAsgWorld(t)
		released(t, w, &w.sponsor, false)
	})

	t.Run("gives back a sponsor's project from a judge who has left its room", func(t *testing.T) {
		w := newAsgWorld(t)
		opened(w)
		w.exec(`UPDATE judging_presence SET left_at = now() WHERE judge_id = $1`, w.me)
		released(t, w, &w.sponsor, true)
	})

	t.Run("finds the challenge by the judge's seat when none is passed", func(t *testing.T) {
		w := newAsgWorld(t)
		opened(w)
		released(t, w, nil, true)
	})

	t.Run("leaves a challenge of another edition alone", func(t *testing.T) {
		w := newAsgWorld(t)
		opened(w)
		released(t, w, ptr("0c4a8e99-2b3d-4c5e-9f60-7a8b9c0d1e2f"), false)
		kept(t, w)
	})

	t.Run("takes only the draft's row lock, never the grading lock", func(t *testing.T) {
		// A save racing it waits on the same row: one that lands first leaves a saved draft
		// this keeps, and one that lands after starts a new draft. With no grading lock, it
		// cannot deadlock with a judge's claim.
		r, rec := newRecordedRig(t)
		w := asgBuild(r)
		opened(w)
		rec.reset()
		released(t, w, &w.sponsor, true)

		if keys := rec.lockKeys(); len(keys) != 0 {
			t.Errorf("took the grading locks %v", keys)
		}
		var locking []string
		for _, s := range rec.statements() {
			if strings.Contains(s.sql, "FOR UPDATE") || strings.Contains(s.sql, "FOR SHARE") {
				locking = append(locking, s.sql)
			}
		}
		if len(locking) != 1 || !strings.Contains(locking[0], "FROM judging_evaluation_draft") {
			t.Errorf("took the row locks of %v", locking)
		}
	})
}

// The score of an evaluation counts once it rated every rating item, as placings count
// it, whether or not a response was left empty.
func TestAsgTheScoresTheDeskShowsCountWhatPlacingsCount(t *testing.T) {
	t.Parallel()
	// scored is the judge's evaluation of the project at General, which rated the first
	// `rated` items of a rubric of `items` rating items.
	scored := func(t *testing.T, items, rated int, complete bool) *asgWorld {
		w := newAsgWorld(t)
		w.enter(w.project, w.general)
		rubric := []string{w.item}
		if items == 2 {
			rubric = append(rubric, w.rubric("rating", "Polish", true, nil, 1))
		}
		w.exec(`UPDATE judging_evaluation SET is_complete = $2 WHERE id = $1`, w.evaluation(w.me, w.project, w.general, rubric[:rated]...), complete)
		return w
	}
	is := func(t *testing.T, got *queryv1.JudgingDeskServiceScore, score *float64, count int32) {
		t.Helper()
		if got == nil || (got.Score == nil) != (score == nil) || (score != nil && *got.Score != *score) || got.Count != count {
			t.Errorf("got %v, want %v of %d", got, score, count)
		}
	}

	t.Run("scores an evaluation that rated every item though a response was left empty", func(t *testing.T) {
		w := scored(t, 2, 2, false)
		got, err := w.sheet(w.general)
		w.ok(err)
		if got.Evaluation.IsComplete || got.Evaluation.Score == nil || *got.Evaluation.Score != 4 {
			t.Errorf("got %v", got.Evaluation)
		}
		is(t, got.Scores.Challenge, ptr(4.0), 1)
		is(t, got.Scores.Overall, ptr(4.0), 1)
	})

	t.Run("leaves out an evaluation that is missing a rating", func(t *testing.T) {
		w := scored(t, 2, 1, false)
		got, err := w.sheet(w.general)
		w.ok(err)
		if got.Evaluation.Score != nil {
			t.Errorf("scored %v", *got.Evaluation.Score)
		}
		is(t, got.Scores.Challenge, nil, 0)
	})

	t.Run("scores a whole evaluation as before", func(t *testing.T) {
		w := scored(t, 1, 1, true)
		got, err := w.sheet(w.general)
		w.ok(err)
		if got.Evaluation.Score == nil || *got.Evaluation.Score != 4 {
			t.Errorf("got %v", got.Evaluation)
		}
		is(t, got.Scores.Challenge, ptr(4.0), 1)
	})

	t.Run("scores the same in the judge's submitted list", func(t *testing.T) {
		w := scored(t, 2, 2, false)
		score := func() *float64 {
			got, err := w.mine()
			w.ok(err)
			if len(got.Items) != 1 {
				t.Fatalf("got %v", got)
			}
			return got.Items[0].Score
		}
		if got := score(); got == nil || *got != 4 {
			t.Errorf("rated every item: %v", got)
		}
		w.exec(`DELETE FROM judging_evaluation_rating WHERE item_id <> $1`, w.item)
		if got := score(); got != nil {
			t.Errorf("missing a rating: %v", *got)
		}
	})
}
