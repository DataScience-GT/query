// ports: packages/api/src/.internal-tests/graded-once.test.ts (lines 1179-1898)
package judgingdesk_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

const (
	qwinQueueRefusal    = "Grade the projects your queue offers so every judge sees a random mix. Use Grade next project."
	qwinGradedElsewhere = "Another judge has already graded this project for General. Each project is graded once."
	qwinBeingGraded     = "Another judge is grading this project right now. Pick another one."
	qwinNotOpenYet      = "Judging has not opened yet. Your answers can be saved once organizers open it."
	qwinNotPresented    = "This project has not presented yet. You can judge it once its presentation starts."
	// qwinQueueRead starts the statement that reads a challenge's projects for a
	// queue. The check that a project is entered reads more columns.
	qwinQueueRead     = "SELECT e.id FROM judging_entry e JOIN judging_entry_challenge"
	qwinEvaluationsOf = `SELECT count(*)::int FROM judging_evaluation WHERE judge_id = $1`
)

// qwinOpenTitles are the titles of the open projects of the listing, in title order.
var qwinOpenTitles = []string{"Delta", "Echo", "Foxtrot", "Golf", "Hotel"}

type qwinClient = queryv1connect.JudgingDeskServiceClient

// qwinMsg is the message of a response, or its error.
func qwinMsg[T any](res *connect.Response[T], err error) (*T, error) {
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// qwinWorld is an edition with a General challenge, one rating item, a member judge
// who is checked in, and projects entered in General.
type qwinWorld struct {
	*rig
	me, judge, general, item string
	caller                   qwinClient
	projects                 []string
	// order is the projects in the judge's queue order at General.
	order []string
	// sponsor, table and plan are set by atSponsor.
	sponsor, table, plan string
}

func newQwinWorld(t *testing.T, projects int) *qwinWorld { return qwinWorldOn(newRig(t), projects) }

func qwinWorldOn(r *rig, projects int) *qwinWorld {
	w := &qwinWorld{rig: r}
	w.me, w.judge = r.checkedInJudge("grace")
	w.caller = r.as(w.me)
	w.general = r.challenge("General", "unscheduled", true, nil)
	w.item = r.rubric("rating", "Impact", true, nil, 0)
	for range projects {
		w.projects = append(w.projects, r.entry("Project", w.general))
	}
	w.order = grade.QueueOrder(w.judge, w.general, w.projects)
	return w
}

// atSponsor seats the judge at a table of a scheduled challenge, under a saved
// schedule when saved.
func (w *qwinWorld) atSponsor(saved bool) {
	w.sponsor = w.challenge("Best Use of AI", "scheduled", false, nil)
	w.table = w.room(w.sponsor, "Table 4")
	w.sit(w.judge, w.table)
	if saved {
		w.plan = w.schedule(2, 6)
	}
}

// slot is a presentation of the project at the judge's table.
func (w *qwinWorld) slot(entry string, startsAt, deadlineAt time.Time) string {
	return w.appointment(w.plan, entry, w.sponsor, w.table, startsAt, deadlineAt, nil)
}

// running enters the projects in the sponsor's challenge, all presenting now. A table
// has one slot per start, so each starts a second after the one before.
func (w *qwinWorld) running(entries ...string) {
	for i, entry := range entries {
		w.enter(entry, w.sponsor)
		w.slot(entry, minutesAgo(5).Add(time.Duration(i)*time.Second), minutesAhead(5))
	}
}

func (w *qwinWorld) saveAt(c qwinClient, entry, challenge string) (*queryv1.JudgingDeskServiceSaveDraftResponse, error) {
	return qwinMsg(c.SaveDraft(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSaveDraftRequest{
		HackathonId: w.hack, EntryId: entry, ChallengeId: challenge, Ratings: map[string]int32{w.item: 4},
	})))
}

// save is the judge's first save of the project at General.
func (w *qwinWorld) save(entry string) (*queryv1.JudgingDeskServiceSaveDraftResponse, error) {
	return w.saveAt(w.caller, entry, w.general)
}

func (w *qwinWorld) submit(entry string) (*queryv1.JudgingDeskServiceSubmitResponse, error) {
	return qwinMsg(w.caller.Submit(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSubmitRequest{
		HackathonId: w.hack, EntryId: entry, ChallengeId: w.general, Ratings: map[string]int32{w.item: 4},
	})))
}

func (w *qwinWorld) startAt(c qwinClient, entry string, challenge *string) (*queryv1.JudgingDeskServiceStartGradingResponse, error) {
	return qwinMsg(c.StartGrading(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceStartGradingRequest{
		HackathonId: w.hack, EntryId: entry, ChallengeId: challenge,
	})))
}

// start opens the project at General as the judge.
func (w *qwinWorld) start(entry string) (*queryv1.JudgingDeskServiceStartGradingResponse, error) {
	return w.startAt(w.caller, entry, &w.general)
}

func (w *qwinWorld) nextProject(challenge *string, skip ...string) (*queryv1.JudgingDeskServiceNextProjectResponse, error) {
	return qwinMsg(w.caller.NextProject(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceNextProjectRequest{
		HackathonId: w.hack, ChallengeId: challenge, Skip: skip,
	})))
}

// expect checks the project NextProject sent the judge to ("" for none), and whether
// it said everything on offer was skipped.
func (w *qwinWorld) expect(got *queryv1.JudgingDeskServiceNextProjectResponse, entry string, allSkipped bool) {
	w.t.Helper()
	if got.GetEntryId() != entry || (got.EntryId == nil) != (entry == "") || got.AllSkipped != allSkipped || got.NeedsRoom {
		w.t.Errorf("got entry %q, allSkipped %v, needsRoom %v; want %q, allSkipped %v", got.GetEntryId(), got.AllSkipped, got.NeedsRoom, entry, allSkipped)
	}
}

// offers asks for the next project with the skips, and checks the answer.
func (w *qwinWorld) offers(entry string, allSkipped bool, skip ...string) {
	w.t.Helper()
	got, err := w.nextProject(nil, skip...)
	if err != nil {
		w.t.Fatal(err)
	}
	w.expect(got, entry, allSkipped)
}

// qwinDraft is a draft as stored.
type qwinDraft struct {
	hackathon, challenge, ratings, responses string
	revision                                 int
	appointment                              *string
	deadline                                 *time.Time
	updatedAt                                time.Time
}

func (w *qwinWorld) stored(judge, entry string) qwinDraft {
	w.t.Helper()
	var d qwinDraft
	err := w.pool.QueryRow(w.t.Context(), `SELECT hackathon_id, challenge_id, ratings::text, responses::text, revision, appointment_id, deadline_at, updated_at
		FROM judging_evaluation_draft WHERE judge_id = $1 AND entry_id = $2`, judge, entry).
		Scan(&d.hackathon, &d.challenge, &d.ratings, &d.responses, &d.revision, &d.appointment, &d.deadline, &d.updatedAt)
	if err != nil {
		w.t.Fatal(err)
	}
	return d
}

// qwinWrites are the statements that changed data.
func qwinWrites(rec *recorder) []string {
	var writes []string
	for _, s := range rec.statements() {
		switch verb, _, _ := strings.Cut(s.sql, " "); strings.ToUpper(verb) {
		case "INSERT", "UPDATE", "DELETE":
			writes = append(writes, s.sql)
		}
	}
	return writes
}

// qwinFirst is the place of the first statement that contains text, or -1.
func qwinFirst(rec *recorder, text string) int {
	return slices.IndexFunc(rec.statements(), func(s statement) bool { return strings.Contains(s.sql, text) })
}

func TestQwinAJudgesFirstClaimIsLimitedToTheirQueueWindow(t *testing.T) {
	t.Parallel()
	t.Run("saves a draft of any of the first projects the queue offers", func(t *testing.T) {
		for i := range grade.QueueWindowSize {
			w := newQwinWorld(t, 8)
			got, err := w.save(w.order[i])
			if err != nil || got.Revision != 1 || w.drafts(w.judge, w.order[i]) != 1 {
				t.Errorf("project %d of the queue: got %v, %v", i+1, got, err)
			}
		}
	})

	t.Run("refuses a first save of a project further down, after the grading lock and before any write", func(t *testing.T) {
		r, rec := newRecordedRig(t)
		w := qwinWorldOn(r, 8)

		_, err := w.save(w.order[grade.QueueWindowSize])

		refusal(t, err, connect.CodeFailedPrecondition, qwinQueueRefusal)
		if len(rec.lockKeys()) == 0 {
			t.Error("took no grading lock")
		}
		if writes := qwinWrites(rec); len(writes) != 0 {
			t.Errorf("wrote %v", writes)
		}
	})

	t.Run("refuses a first submission of a project further down", func(t *testing.T) {
		w := newQwinWorld(t, 8)

		_, err := w.submit(w.order[grade.QueueWindowSize])

		refusal(t, err, connect.CodeFailedPrecondition, qwinQueueRefusal)
		if n := w.count(qwinEvaluationsOf, w.judge); n != 0 {
			t.Errorf("%d evaluations", n)
		}
	})

	t.Run("lets a judge submit a project in the window without ever saving a draft", func(t *testing.T) {
		w := newQwinWorld(t, 8)

		got, err := w.submit(w.order[0])

		if err != nil || !got.IsComplete {
			t.Errorf("got %v, %v", got, err)
		}
		if n, drafts := w.count(qwinEvaluationsOf, w.judge), w.drafts(w.judge, w.order[0]); n != 1 || drafts != 0 {
			t.Errorf("%d evaluations, %d drafts", n, drafts)
		}
	})

	t.Run("slides the window past projects that are graded or held", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		_, other := w.checkedInJudge("alan")
		w.evaluation(other, w.order[0], w.general)
		w.draft(draftOf{judge: other, entry: w.order[1], challenge: w.general, updatedAt: minutesAgo(1)})
		w.draft(draftOf{judge: other, entry: w.order[2], challenge: w.general, updatedAt: minutesAgo(2)})

		got, err := w.save(w.order[grade.QueueWindowSize])

		if err != nil || got.Revision != 1 {
			t.Errorf("got %v, %v", got, err)
		}
	})

	t.Run("leaves a project the judge already holds alone, however far down", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		w.draft(draftOf{judge: w.judge, entry: w.order[7], challenge: w.general})

		got, err := w.save(w.order[7])

		if err != nil || got.Revision != 1 || w.drafts(w.judge, w.order[7]) != 1 {
			t.Errorf("got %v, %v", got, err)
		}
	})

	t.Run("leaves a project the judge already graded alone, however far down", func(t *testing.T) {
		r, rec := newRecordedRig(t)
		w := qwinWorldOn(r, 8)
		w.evaluation(w.judge, w.order[7], w.general)

		got, err := w.save(w.order[7])

		if err != nil || got.Revision != 1 {
			t.Errorf("got %v, %v", got, err)
		}
		if keys := rec.lockKeys(); len(keys) != 0 {
			t.Errorf("took grading locks %v", keys)
		}
	})

	t.Run("asks nothing of a scheduled challenge: the schedule decides", func(t *testing.T) {
		r, rec := newRecordedRig(t)
		w := qwinWorldOn(r, 8)
		w.atSponsor(true)
		w.running(w.projects...)
		last := grade.QueueOrder(w.judge, w.sponsor, w.projects)[7]

		got, err := w.saveAt(w.caller, last, w.sponsor)

		if err != nil || got.Revision != 1 {
			t.Errorf("got %v, %v", got, err)
		}
		if n := rec.ran(qwinQueueRead); n != 0 {
			t.Errorf("the queue's projects were read %d times", n)
		}
	})
}

func TestQwinNextProjectTheQueueWindowAndSkips(t *testing.T) {
	t.Parallel()
	t.Run("offers the first project of the judge's queue", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		w.offers(w.order[0], false)
	})

	t.Run("passes over skipped projects, one at a time, within the window", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		w.offers(w.order[1], false, w.order[0])
		w.offers(w.order[2], false, w.order[:2]...)
	})

	t.Run("slides past a skipped window, and says so once every project is skipped", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		w.offers(w.order[grade.QueueWindowSize], false, w.order[:grade.QueueWindowSize]...)
		w.offers("", true, w.order...)
	})

	t.Run("ignores a skip outside the window", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		w.offers(w.order[0], false, w.order[6])
	})

	t.Run("does not call a challenge with nothing open skipped", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		_, other := w.checkedInJudge("alan")
		for _, entry := range w.projects {
			w.draft(draftOf{judge: other, entry: entry, challenge: w.general, updatedAt: minutesAgo(1)})
		}
		w.offers("", false, w.order[0])
	})

	t.Run("slides the window as other judges grade projects", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		_, other := w.checkedInJudge("alan")
		w.evaluation(other, w.order[0], w.general)

		// order[0] is graded, so the window is order[1..3]; skipping order[0] and
		// order[1] leaves order[2], and skipping all three moves on to order[4].
		w.offers(w.order[2], false, w.order[:grade.QueueWindowSize-1]...)
		w.offers(w.order[grade.QueueWindowSize+1], false, w.order[1:grade.QueueWindowSize+1]...)
	})

	t.Run("moves past projects the judge opened and then skipped", func(t *testing.T) {
		// Opening a project holds it for the judge (an empty draft); skipping it
		// still sends it to the back.
		w := newQwinWorld(t, 8)
		opened := func(entries ...string) {
			for _, entry := range entries {
				w.draft(draftOf{judge: w.judge, entry: entry, challenge: w.general, updatedAt: minutesAgo(1)})
			}
		}

		opened(w.order[0])
		w.offers(w.order[0], false)
		w.offers(w.order[1], false, w.order[0])

		opened(w.order[1:grade.QueueWindowSize]...)
		w.offers(w.order[grade.QueueWindowSize], false, w.order[:grade.QueueWindowSize]...)
	})

	t.Run("takes at most 20 skips, and only project ids", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		many := make([]string, 21)
		for i := range many {
			many[i] = fmt.Sprintf("40e8c254-6f71-4092-9da3-1e2f3a4b5c%02d", i+30)
		}

		_, err := w.nextProject(nil, many...)
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("21 skips: got %v", err)
		}
		_, err = w.nextProject(nil, "not-an-id")
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("not an id: got %v", err)
		}
		w.offers(w.order[0], false, many[:20]...)
	})

	t.Run("offers every running presentation at a scheduled challenge, not just a window", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		w.atSponsor(true)
		presenting := w.projects[:5]
		w.running(presenting...)
		queue := grade.QueueOrder(w.judge, w.sponsor, presenting)

		got, err := w.nextProject(&w.sponsor, queue[:4]...)

		if err != nil {
			t.Fatal(err)
		}
		w.expect(got, queue[4], false)
	})
}

// qwinListing is eight projects: Alpha is the judge's own, Bravo is held by another
// judge, Charlie was graded by another judge, and the rest are open.
type qwinListing struct {
	*qwinWorld
	mine, held, graded string
	// open is the open projects in title order, queue the same in the judge's queue
	// order.
	open, queue []string
}

func newQwinListing(t *testing.T) *qwinListing {
	w := newQwinWorld(t, 8)
	l := &qwinListing{qwinWorld: w, mine: w.projects[0], held: w.projects[1], graded: w.projects[2]}
	for i, entry := range []string{l.mine, l.held, l.graded} {
		w.exec(`UPDATE judging_entry SET title = $2 WHERE id = $1`, entry, []string{"Alpha", "Bravo", "Charlie"}[i])
	}
	// The titles run against the queue, so a list in queue order cannot pass for one
	// in title order.
	l.queue = grade.QueueOrder(w.judge, w.general, w.projects[3:])
	l.open = slices.Clone(l.queue)
	slices.Reverse(l.open)
	for i, entry := range l.open {
		w.exec(`UPDATE judging_entry SET title = $2 WHERE id = $1`, entry, qwinOpenTitles[i])
	}
	return l
}

// seed gives the projects their standing at the challenge.
func (l *qwinListing) seed(challenge string) {
	_, other := l.checkedInJudge("alan")
	l.draft(draftOf{judge: l.judge, entry: l.mine, challenge: challenge, revision: 1, updatedAt: minutesAgo(1)})
	l.draft(draftOf{judge: other, entry: l.held, challenge: challenge, updatedAt: minutesAgo(1)})
	l.evaluation(other, l.graded, challenge, l.item)
}

// list is the projects the judge sees with nothing hidden or filtered to their room.
func (w *qwinWorld) list(req *queryv1.JudgingDeskServiceProjectsRequest) []*queryv1.JudgingDeskServiceProjectItem {
	w.t.Helper()
	req.HackathonId, req.InMyRoomOnly, req.HideJudged = w.hack, new(false), new(false)
	got, err := qwinMsg(w.caller.Projects(w.t.Context(), connect.NewRequest(req)))
	if err != nil {
		w.t.Fatal(err)
	}
	return got.Projects
}

func qwinOf[T any](items []*queryv1.JudgingDeskServiceProjectItem, field func(*queryv1.JudgingDeskServiceProjectItem) T) []T {
	out := make([]T, len(items))
	for i, item := range items {
		out[i] = field(item)
	}
	return out
}

func qwinID(p *queryv1.JudgingDeskServiceProjectItem) string      { return p.Id }
func qwinGrading(p *queryv1.JudgingDeskServiceProjectItem) string { return p.Grading }
func qwinTitle(p *queryv1.JudgingDeskServiceProjectItem) string   { return p.Title }

func qwinOpen(items []*queryv1.JudgingDeskServiceProjectItem) []*queryv1.JudgingDeskServiceProjectItem {
	return slices.DeleteFunc(slices.Clone(items), func(p *queryv1.JudgingDeskServiceProjectItem) bool { return p.Grading != "open" })
}

func TestQwinProjectsOpenProjectsInTheJudgesQueueOrder(t *testing.T) {
	t.Parallel()
	t.Run("lists the judge's own first, then open projects in their queue order", func(t *testing.T) {
		l := newQwinListing(t)
		l.seed(l.general)

		got := l.list(&queryv1.JudgingDeskServiceProjectsRequest{})

		wantIDs := append(append([]string{l.mine}, l.queue...), l.held, l.graded)
		if ids := qwinOf(got, qwinID); !slices.Equal(ids, wantIDs) {
			t.Errorf("ids: got %v, want %v", ids, wantIDs)
		}
		wantGrading := []string{"mine", "open", "open", "open", "open", "open", "in_progress", "graded"}
		if grading := qwinOf(got, qwinGrading); !slices.Equal(grading, wantGrading) {
			t.Errorf("grading: got %v, want %v", grading, wantGrading)
		}
	})

	t.Run("puts first the open project that Grade next project goes to", func(t *testing.T) {
		l := newQwinListing(t)
		l.seed(l.general)

		first := qwinOpen(l.list(&queryv1.JudgingDeskServiceProjectsRequest{}))[0].Id
		next, err := l.nextProject(nil)

		if err != nil || next.GetEntryId() != first {
			t.Errorf("list leads with %s, next project is %v, %v", first, next.GetEntryId(), err)
		}
	})

	t.Run("keeps title order when the judge asks for it", func(t *testing.T) {
		l := newQwinListing(t)
		l.seed(l.general)

		got := l.list(&queryv1.JudgingDeskServiceProjectsRequest{Sort: new("title")})

		if titles := qwinOf(qwinOpen(got), qwinTitle); !slices.Equal(titles, qwinOpenTitles) {
			t.Errorf("got %v", titles)
		}
	})

	t.Run("keeps presentation order at a scheduled challenge", func(t *testing.T) {
		l := newQwinListing(t)
		l.atSponsor(true)
		for _, entry := range l.projects {
			l.enter(entry, l.sponsor)
		}
		l.seed(l.sponsor)
		delta, echo, foxtrot := l.open[0], l.open[1], l.open[2]
		l.slot(foxtrot, minutesAhead(10), minutesAhead(20))
		l.slot(echo, minutesAhead(20), minutesAhead(30))
		l.slot(delta, minutesAhead(30), minutesAhead(40))

		got := l.list(&queryv1.JudgingDeskServiceProjectsRequest{ChallengeId: &l.sponsor})

		want := []string{"Foxtrot", "Echo", "Delta", "Alpha", "Golf", "Hotel", "Bravo", "Charlie"}
		if titles := qwinOf(got, qwinTitle); !slices.Equal(titles, want) {
			t.Errorf("got %v, want %v", titles, want)
		}
	})
}

func TestQwinStartGradingTheHoldStartsWhenAProjectIsOpened(t *testing.T) {
	t.Parallel()
	t.Run("creates an empty draft after taking the grading lock", func(t *testing.T) {
		r, rec := newRecordedRig(t)
		w := qwinWorldOn(r, 1)
		entry := w.projects[0]

		got, err := w.start(entry)

		if err != nil || !got.Held || got.Revision != 0 || got.DeadlineAt != nil {
			t.Fatalf("got %v, %v", got, err)
		}
		d := w.stored(w.judge, entry)
		if d.hackathon != w.hack || d.challenge != w.general || d.ratings != "{}" || d.responses != "{}" || d.revision != 0 || d.appointment != nil || d.deadline != nil {
			t.Errorf("stored %+v", d)
		}
		if lock := qwinFirst(rec, "pg_advisory_xact_lock"); lock < 0 || lock > qwinFirst(rec, "INSERT INTO judging_evaluation_draft") {
			t.Errorf("the lock is statement %d, the insert %d", lock, qwinFirst(rec, "INSERT INTO judging_evaluation_draft"))
		}
	})

	t.Run("picks the challenge a table judge sits at when none is named", func(t *testing.T) {
		w := newQwinWorld(t, 0)
		w.atSponsor(false)
		entry := w.entry("Tidewater", w.sponsor)

		if _, err := w.startAt(w.caller, entry, nil); err != nil {
			t.Fatal(err)
		}

		if got := w.stored(w.judge, entry).challenge; got != w.sponsor {
			t.Errorf("held at %s, want the sponsor's %s", got, w.sponsor)
		}
	})

	t.Run("touches a draft the judge already has, keeping its answers and revision", func(t *testing.T) {
		r, rec := newRecordedRig(t)
		w := qwinWorldOn(r, 1)
		entry := w.projects[0]
		w.draft(draftOf{
			judge: w.judge, entry: entry, challenge: w.general, revision: 3, updatedAt: minutesAgo(5),
			ratings: fmt.Sprintf(`{%q: 4}`, w.item), responses: fmt.Sprintf(`{%q: {"value": "kept", "isPublic": true}}`, w.item),
		})
		before := w.stored(w.judge, entry)

		got, err := w.start(entry)

		if err != nil || !got.Held || got.Revision != 3 || got.DeadlineAt != nil {
			t.Fatalf("got %v, %v", got, err)
		}
		after := w.stored(w.judge, entry)
		if after.ratings != before.ratings || after.responses != before.responses || after.revision != 3 || !after.updatedAt.After(before.updatedAt) {
			t.Errorf("before %+v, after %+v", before, after)
		}
		if n := w.drafts(w.judge, entry); n != 1 {
			t.Errorf("%d drafts", n)
		}
		// A draft they hold needs no queue check.
		if n := rec.ran(qwinQueueRead); n != 0 {
			t.Errorf("the queue's projects were read %d times", n)
		}
	})

	t.Run("does not make the editor's first save stale", func(t *testing.T) {
		// The sheet opened with no draft and sends revision 0; the empty draft holds
		// revision 0, so that save goes through as an update of it.
		w := newQwinWorld(t, 1)
		entry := w.projects[0]
		w.draft(draftOf{judge: w.judge, entry: entry, challenge: w.general})

		got, err := w.save(entry)

		if err != nil || got.Revision != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
		if n, revision := w.drafts(w.judge, entry), w.stored(w.judge, entry).revision; n != 1 || revision != 1 {
			t.Errorf("%d drafts, revision %d", n, revision)
		}
	})

	t.Run("refuses a project another judge already graded", func(t *testing.T) {
		w := newQwinWorld(t, 1)
		entry := w.projects[0]
		_, other := w.checkedInJudge("alan")
		w.evaluation(other, entry, w.general)

		_, err := w.start(entry)

		refusal(t, err, connect.CodeAlreadyExists, qwinGradedElsewhere)
		if n := w.drafts(w.judge, entry); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("refuses a project another judge is grading right now", func(t *testing.T) {
		w := newQwinWorld(t, 1)
		entry := w.projects[0]
		_, other := w.checkedInJudge("alan")
		w.draft(draftOf{judge: other, entry: entry, challenge: w.general, updatedAt: minutesAgo(1)})

		_, err := w.start(entry)

		refusal(t, err, connect.CodeAlreadyExists, qwinBeingGraded)
		if n := w.drafts(w.judge, entry); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("refuses a project outside the judge's queue window", func(t *testing.T) {
		w := newQwinWorld(t, 8)
		far := w.order[grade.QueueWindowSize]

		_, err := w.start(far)

		refusal(t, err, connect.CodeFailedPrecondition, qwinQueueRefusal)
		if n := w.drafts(w.judge, far); n != 0 {
			t.Errorf("%d drafts", n)
		}
		if got, err := w.start(w.order[0]); err != nil || !got.Held {
			t.Errorf("first of the queue: got %v, %v", got, err)
		}
	})

	t.Run("leaves the judge's own graded project alone", func(t *testing.T) {
		r, rec := newRecordedRig(t)
		w := qwinWorldOn(r, 1)
		entry := w.projects[0]
		w.evaluation(w.judge, entry, w.general)

		got, err := w.start(entry)

		if err != nil || got.Held {
			t.Errorf("got %v, %v", got, err)
		}
		if keys := rec.lockKeys(); len(keys) != 0 {
			t.Errorf("took grading locks %v", keys)
		}
		if writes := qwinWrites(rec); len(writes) != 0 {
			t.Errorf("wrote %v", writes)
		}
	})

	t.Run("is refused while judging is not open", func(t *testing.T) {
		w := newQwinWorld(t, 1)
		entry := w.projects[0]
		w.exec(`UPDATE judging_config SET state = 'draft' WHERE hackathon_id = $1`, w.hack)

		_, err := w.start(entry)

		refusal(t, err, connect.CodeFailedPrecondition, qwinNotOpenYet)
		if n := w.drafts(w.judge, entry); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("holds a guest's own room's project the same way", func(t *testing.T) {
		w := newQwinWorld(t, 0)
		w.atSponsor(false)
		entry := w.entry("Tidewater", w.sponsor)
		guest := w.guestAt(w.table, "Guest Judge")

		if _, err := w.startAt(w.desk(who{guest: guest.token}), entry, nil); err != nil {
			t.Fatal(err)
		}

		d := w.stored(guest.judge, entry)
		if d.challenge != w.sponsor || d.ratings != "{}" || d.revision != 0 {
			t.Errorf("stored %+v", d)
		}
	})

	t.Run("for a scheduled presentation", func(t *testing.T) {
		// presenting is a project with a slot at the judge's table.
		presenting := func(t *testing.T, startsAt, deadlineAt time.Time) (*qwinWorld, string, string) {
			w := newQwinWorld(t, 1)
			w.atSponsor(true)
			entry := w.projects[0]
			w.enter(entry, w.sponsor)
			return w, entry, w.slot(entry, startsAt, deadlineAt)
		}

		t.Run("stamps the draft with the presentation and its deadline, as a save does", func(t *testing.T) {
			deadline := minutesAhead(5).Truncate(time.Millisecond)
			w, entry, slot := presenting(t, minutesAgo(5), deadline)

			got, err := w.startAt(w.caller, entry, &w.sponsor)

			if err != nil || !got.Held || !got.DeadlineAt.AsTime().Equal(deadline) {
				t.Fatalf("got %v, %v", got, err)
			}
			d := w.stored(w.judge, entry)
			if d.challenge != w.sponsor || d.appointment == nil || *d.appointment != slot || d.deadline == nil || !d.deadline.Equal(deadline) || d.revision != 0 {
				t.Errorf("stored %+v", d)
			}
		})

		t.Run("stamps the slot's deadline once it has just passed, inside the write grace", func(t *testing.T) {
			// Within the grace a write still gets, the slot still gives its deadline, so
			// the draft is submitted for the judge when it is due.
			passed := time.Now().Add(-5 * time.Second).Truncate(time.Millisecond)
			w, entry, _ := presenting(t, minutesAgo(10), passed)
			w.draft(draftOf{judge: w.judge, entry: entry, challenge: w.sponsor, revision: 2, deadline: new(minutesAhead(2))})

			got, err := w.startAt(w.caller, entry, &w.sponsor)

			if err != nil || !got.Held || got.Revision != 2 || !got.DeadlineAt.AsTime().Equal(passed) {
				t.Fatalf("got %v, %v", got, err)
			}
			if d := w.stored(w.judge, entry); d.deadline == nil || !d.deadline.Equal(passed) {
				t.Errorf("stored %+v", d)
			}
		})

		t.Run("does not start before the presentation does", func(t *testing.T) {
			w, entry, _ := presenting(t, minutesAhead(10), minutesAhead(20))

			_, err := w.startAt(w.caller, entry, &w.sponsor)

			refusal(t, err, connect.CodeFailedPrecondition, qwinNotPresented)
			if n := w.drafts(w.judge, entry); n != 0 {
				t.Errorf("%d drafts", n)
			}
		})
	})

	t.Run("a second judge after the first opens a project sees the project in progress, read-only, and cannot take it", func(t *testing.T) {
		w := newQwinWorld(t, 1)
		entry := w.projects[0]
		if _, err := w.start(entry); err != nil {
			t.Fatal(err)
		}
		user, judge := w.checkedInJudge("alan")
		second := w.as(user)

		listed, err := qwinMsg(second.Projects(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectsRequest{HackathonId: w.hack, InMyRoomOnly: new(false)})))
		if err != nil {
			t.Fatal(err)
		}
		if grading := qwinOf(listed.Projects, qwinGrading); !slices.Equal(grading, []string{"in_progress"}) {
			t.Errorf("listed %v", grading)
		}

		sheet, err := qwinMsg(second.Project(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectRequest{HackathonId: w.hack, EntryId: entry, ChallengeId: &w.general})))
		if err != nil {
			t.Fatal(err)
		}
		if a := sheet.Access; sheet.Grading != "in_progress" || a.CanEdit || a.GetReason() != qwinBeingGraded || !a.GradedElsewhere {
			t.Errorf("sheet %v, access %v", sheet.Grading, a)
		}

		_, err = w.startAt(second, entry, &w.general)
		refusal(t, err, connect.CodeAlreadyExists, qwinBeingGraded)
		_, err = w.saveAt(second, entry, w.general)
		refusal(t, err, connect.CodeAlreadyExists, qwinBeingGraded)
		if n := w.drafts(judge, entry); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})
}
