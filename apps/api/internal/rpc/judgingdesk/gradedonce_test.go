// ports: packages/api/src/.internal-tests/graded-once.test.ts (lines 140-687)
package judgingdesk_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

const (
	onceGradedElsewhere = "Another judge has already graded this project for General. Each project is graded once."
	onceBeingGraded     = "Another judge is grading this project right now. Pick another one."
	onceOnTheTeam       = "You are on this project's team, so you can't grade it."
	onceNotFinished     = "Finish judging this project before you add it to your shortlist."
	onceClosed          = "Judging is closed. Your submitted evaluations are read-only."
)

// onceWorld is General with one rating item and one open project, and two checked-in
// member judges: the one who calls, and another.
type onceWorld struct {
	*rig
	general, rating, project string
	meUser, me               string
	otherUser, other         string
}

func newOnceWorld(t *testing.T) *onceWorld { return onceWorldOn(newRig(t)) }

func newOnceRecordedWorld(t *testing.T) (*onceWorld, *recorder) {
	r, rec := newRecordedRig(t)
	return onceWorldOn(r), rec
}

func onceWorldOn(r *rig) *onceWorld {
	w := &onceWorld{rig: r}
	w.general = r.challenge("General", "unscheduled", true, nil)
	w.rating = r.rubric("rating", "Impact", true, nil, 0)
	w.project = r.entry("Tidewater", w.general)
	w.meUser, w.me = r.checkedInJudge("grace")
	w.otherUser, w.other = r.checkedInJudge("other-judge")
	return w
}

func (w *onceWorld) save(revision int32) (*queryv1.JudgingDeskServiceSaveDraftResponse, error) {
	got, err := w.as(w.meUser).SaveDraft(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSaveDraftRequest{
		HackathonId: w.hack, EntryId: w.project, ChallengeId: w.general, Ratings: map[string]int32{w.rating: 4}, Revision: revision,
	}))
	if err != nil {
		return nil, err
	}
	return got.Msg, nil
}

func (w *onceWorld) submit(expectedRevision int32) (*queryv1.JudgingDeskServiceSubmitResponse, error) {
	got, err := w.as(w.meUser).Submit(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSubmitRequest{
		HackathonId: w.hack, EntryId: w.project, ChallengeId: w.general, Ratings: map[string]int32{w.rating: 4}, ExpectedRevision: expectedRevision,
	}))
	if err != nil {
		return nil, err
	}
	return got.Msg, nil
}

// evaluations is how many evaluations the judge has submitted of the open project.
func (w *onceWorld) evaluations(judge string) int {
	return w.count(`SELECT count(*)::int FROM judging_evaluation WHERE judge_id = $1 AND entry_id = $2`, judge, w.project)
}

// projects is the judge's project list, with the room filter off.
func (w *onceWorld) projects(caller who, hideJudged bool) *queryv1.JudgingDeskServiceProjectsResponse {
	w.t.Helper()
	got, err := w.desk(caller).Projects(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectsRequest{
		HackathonId: w.hack, InMyRoomOnly: new(false), HideJudged: new(hideJudged),
	}))
	if err != nil {
		w.t.Fatal(err)
	}
	return got.Msg
}

// sheet is the evaluation sheet of the open project, as the judge sees it.
func (w *onceWorld) sheet() *queryv1.JudgingDeskServiceProjectResponse {
	w.t.Helper()
	got, err := w.as(w.meUser).Project(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectRequest{
		HackathonId: w.hack, EntryId: w.project,
	}))
	if err != nil {
		w.t.Fatal(err)
	}
	return got.Msg
}

// hidesOther fails the test when the answer names the other judge.
func (w *onceWorld) hidesOther(t *testing.T, answer proto.Message) {
	t.Helper()
	text := protojson.Format(answer)
	for _, secret := range []string{w.other, w.otherUser} {
		if strings.Contains(text, secret) {
			t.Errorf("the answer names the other judge %q: %s", secret, text)
		}
	}
}

// onceAt is the position of the first statement the desk ran that holds every text, or
// -1.
func onceAt(rec *recorder, texts ...string) int {
	return slices.IndexFunc(rec.statements(), func(s statement) bool {
		return !slices.ContainsFunc(texts, func(text string) bool { return !strings.Contains(s.sql, text) })
	})
}

func TestOnceSaveDraftAProjectIsGradedOnce(t *testing.T) {
	t.Parallel()
	t.Run("saves a draft of a project nobody has, after taking the grading lock", func(t *testing.T) {
		w, rec := newOnceRecordedWorld(t)
		rec.reset()
		got, err := w.save(0)
		if err != nil || got.Revision != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
		if n := w.drafts(w.me, w.project); n != 1 {
			t.Errorf("%d drafts", n)
		}
		if keys := rec.lockKeys(); !slices.Equal(keys, []string{grade.LockKey(w.project, w.general)}) {
			t.Errorf("locks %v", keys)
		}
		// The judge's own draft is locked first, so the locks cannot deadlock with a
		// deadline submission.
		own := onceAt(rec, "FROM judging_evaluation_draft WHERE judge_id", "FOR UPDATE")
		lock := onceAt(rec, "pg_advisory_xact_lock")
		write := onceAt(rec, "INSERT INTO judging_evaluation_draft")
		if own < 0 || own >= lock || lock >= write {
			t.Errorf("own draft at %d, grading lock at %d, draft written at %d", own, lock, write)
		}
	})

	t.Run("refuses a project another judge already graded", func(t *testing.T) {
		w := newOnceWorld(t)
		w.evaluation(w.other, w.project, w.general)
		_, err := w.save(0)
		refusal(t, err, connect.CodeAlreadyExists, onceGradedElsewhere)
		if n := w.drafts(w.me, w.project); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("refuses a project another judge is grading right now", func(t *testing.T) {
		w := newOnceWorld(t)
		w.draft(draftOf{judge: w.other, entry: w.project, challenge: w.general, updatedAt: minutesAgo(1)})
		_, err := w.save(0)
		refusal(t, err, connect.CodeAlreadyExists, onceBeingGraded)
		if n := w.drafts(w.me, w.project); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("refuses while another judge's presentation draft is before its deadline", func(t *testing.T) {
		w := newOnceWorld(t)
		w.draft(draftOf{judge: w.other, entry: w.project, challenge: w.general, updatedAt: minutesAgo(60), deadline: new(minutesAhead(3))})
		_, err := w.save(0)
		refusal(t, err, connect.CodeAlreadyExists, onceBeingGraded)
	})

	t.Run("takes over a draft the other judge left alone past the hold", func(t *testing.T) {
		w := newOnceWorld(t)
		w.draft(draftOf{judge: w.other, entry: w.project, challenge: w.general, updatedAt: time.Now().Add(-grade.GradingHold - time.Minute)})
		got, err := w.save(0)
		if err != nil || got.Revision != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
		if n := w.drafts(w.me, w.project); n != 1 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("leaves a judge editing their own evaluation alone", func(t *testing.T) {
		// Old duplicates: another judge graded it too. The judge's own is theirs.
		w, rec := newOnceRecordedWorld(t)
		w.evaluation(w.me, w.project, w.general, w.rating)
		w.evaluation(w.other, w.project, w.general)
		rec.reset()
		got, err := w.save(0)
		if err != nil || got.Revision != 1 {
			t.Fatalf("got %v, %v", got, err)
		}
		if keys := rec.lockKeys(); len(keys) != 0 {
			t.Errorf("took the grading lock %v", keys)
		}
		if n := w.drafts(w.me, w.project); n != 1 {
			t.Errorf("%d drafts", n)
		}
	})
}

func TestOnceSubmitAProjectIsGradedOnce(t *testing.T) {
	t.Parallel()
	t.Run("submits a project nobody has graded, after taking the grading lock", func(t *testing.T) {
		w, rec := newOnceRecordedWorld(t)
		rec.reset()
		got, err := w.submit(0)
		if err != nil || !got.IsComplete {
			t.Fatalf("got %v, %v", got, err)
		}
		if n := w.evaluations(w.me); n != 1 {
			t.Errorf("%d evaluations", n)
		}
		if keys := rec.lockKeys(); !slices.Equal(keys, []string{grade.LockKey(w.project, w.general)}) {
			t.Errorf("locks %v", keys)
		}
		// The judge's own draft and evaluation are locked first.
		draft := onceAt(rec, "FROM judging_evaluation_draft WHERE judge_id", "FOR UPDATE")
		evaluation := onceAt(rec, "FROM judging_evaluation WHERE judge_id", "FOR UPDATE")
		lock := onceAt(rec, "pg_advisory_xact_lock")
		write := onceAt(rec, "INSERT INTO judging_evaluation ")
		if draft < 0 || draft >= lock || evaluation < 0 || evaluation >= lock || lock >= write {
			t.Errorf("own draft at %d, own evaluation at %d, grading lock at %d, evaluation written at %d", draft, evaluation, lock, write)
		}
	})

	t.Run("refuses a project another judge already graded", func(t *testing.T) {
		w := newOnceWorld(t)
		w.evaluation(w.other, w.project, w.general)
		_, err := w.submit(0)
		refusal(t, err, connect.CodeAlreadyExists, onceGradedElsewhere)
		if n := w.evaluations(w.me); n != 0 {
			t.Errorf("%d evaluations", n)
		}
	})

	t.Run("refuses a project another judge is grading right now", func(t *testing.T) {
		w := newOnceWorld(t)
		w.draft(draftOf{judge: w.other, entry: w.project, challenge: w.general, updatedAt: minutesAgo(2)})
		_, err := w.submit(0)
		refusal(t, err, connect.CodeAlreadyExists, onceBeingGraded)
		if n := w.evaluations(w.me); n != 0 {
			t.Errorf("%d evaluations", n)
		}
	})

	t.Run("lets a judge update their own evaluation", func(t *testing.T) {
		w, rec := newOnceRecordedWorld(t)
		mine := w.evaluation(w.me, w.project, w.general, w.rating)
		w.evaluation(w.other, w.project, w.general)
		rec.reset()
		got, err := w.submit(1)
		if err != nil || !got.IsComplete {
			t.Fatalf("got %v, %v", got, err)
		}
		if revision := w.count(`SELECT revision FROM judging_evaluation WHERE id = $1`, mine); revision != 2 {
			t.Errorf("revision %d", revision)
		}
		if keys := rec.lockKeys(); len(keys) != 0 {
			t.Errorf("took the grading lock %v", keys)
		}
	})
}

func TestOnceAJudgeOnAProjectsTeam(t *testing.T) {
	t.Parallel()
	refusedEverywhere := func(t *testing.T, w *onceWorld) {
		t.Helper()
		_, err := w.as(w.meUser).StartGrading(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceStartGradingRequest{
			HackathonId: w.hack, EntryId: w.project, ChallengeId: new(w.general),
		}))
		refusal(t, err, connect.CodePermissionDenied, onceOnTheTeam)
		_, err = w.save(0)
		refusal(t, err, connect.CodePermissionDenied, onceOnTheTeam)
		_, err = w.submit(0)
		refusal(t, err, connect.CodePermissionDenied, onceOnTheTeam)
		if n := w.evaluations(w.me) + w.drafts(w.me, w.project); n != 0 {
			t.Errorf("%d rows written", n)
		}
	}

	t.Run("cannot open, save or submit their own team's project", func(t *testing.T) {
		for name, join := range map[string]func(w *onceWorld){
			"listed on it with their account": func(w *onceWorld) { w.teamMember(w.project, "Grace", "devpost@example.test", &w.meUser) },
			"listed on it by email":           func(w *onceWorld) { w.teamMember(w.project, "Grace", "grace@example.test", nil) },
		} {
			t.Run(name, func(t *testing.T) {
				w := newOnceWorld(t)
				join(w)
				refusedEverywhere(t, w)
			})
		}
	})

	t.Run("cannot grade a project submitted by their own team through the portal", func(t *testing.T) {
		w := newOnceWorld(t)
		captain := w.user("sam")
		team := w.id(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'Tide', $2) RETURNING id`, w.hack, captain)
		w.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, team_id) VALUES ($1, $2, $3)`, w.hack, w.meUser, team)
		submitter := w.id(`INSERT INTO hackathon_participant (hackathon_id, user_id, team_id) VALUES ($1, $2, $3) RETURNING id`, w.hack, captain, team)
		project := w.id(`INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description) VALUES ($1, $2, $3, 'Tidewater', '') RETURNING id`, w.hack, team, submitter)
		w.exec(`UPDATE judging_entry SET source_project_id = $1 WHERE id = $2`, project, w.project)
		refusedEverywhere(t, w)
	})

	t.Run("can still grade a project they are not on", func(t *testing.T) {
		w := newOnceWorld(t)
		w.teamMember(w.project, "Someone else", "someone@example.test", nil)
		got, err := w.submit(0)
		if err != nil || !got.IsComplete {
			t.Errorf("got %v, %v", got, err)
		}
	})
}

func onceGradings(list *queryv1.JudgingDeskServiceProjectsResponse) []string {
	var out []string
	for _, p := range list.Projects {
		out = append(out, p.Grading)
	}
	return out
}

func TestOnceProjectsEachProjectsGradingState(t *testing.T) {
	t.Parallel()
	// Beside the open project: Alpha another judge graded, Bravo another judge is
	// grading, Charlie the judge graded, and Delta has a draft of another judge's left
	// alone.
	crowded := newOnceWorld(t)
	graded := crowded.entry("Alpha", crowded.general)
	held := crowded.entry("Bravo", crowded.general)
	mine := crowded.entry("Charlie", crowded.general)
	stale := crowded.entry("Delta", crowded.general)
	crowded.evaluation(crowded.me, mine, crowded.general, crowded.rating)
	crowded.evaluation(crowded.other, graded, crowded.general, crowded.rating)
	crowded.draft(draftOf{judge: crowded.other, entry: held, challenge: crowded.general, updatedAt: minutesAgo(1)})
	crowded.draft(draftOf{judge: crowded.other, entry: stale, challenge: crowded.general, updatedAt: minutesAgo(60)})
	list := crowded.projects(who{user: crowded.meUser}, false)

	t.Run("reports mine, graded, in progress and open", func(t *testing.T) {
		got := map[string]string{}
		for _, p := range list.Projects {
			got[p.Id] = p.Grading
		}
		want := map[string]string{mine: "mine", graded: "graded", held: "in_progress", stale: "open", crowded.project: "open"}
		if !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("lists open projects first, then those being graded, then graded ones", func(t *testing.T) {
		if got, want := onceGradings(list), []string{"mine", "open", "open", "in_progress", "graded"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("keeps a judge's own draft and evaluation to themselves", func(t *testing.T) {
		for _, p := range list.Projects {
			switch p.Id {
			case held:
				if p.HasDraft || p.MyEvaluation != nil {
					t.Errorf("held project shows another judge's draft: %v", p)
				}
			case graded:
				if p.MyEvaluation != nil {
					t.Errorf("graded project shows another judge's evaluation: %v", p)
				}
			}
		}
		if list.JudgedCount != 1 {
			t.Errorf("judged %d", list.JudgedCount)
		}
	})

	t.Run("never says which other judge", func(t *testing.T) { crowded.hidesOther(t, list) })

	t.Run("does not call a project the judge only opened a saved draft", func(t *testing.T) {
		w := newOnceWorld(t)
		saved := w.entry("Bravo", w.general)
		// Opening a project makes an empty draft at revision 0, which is not a draft saved.
		w.draft(draftOf{judge: w.me, entry: w.project, challenge: w.general, updatedAt: minutesAgo(1), revision: 0})
		w.draft(draftOf{judge: w.me, entry: saved, challenge: w.general, updatedAt: minutesAgo(1), revision: 2})
		got := map[string]bool{}
		list := w.projects(who{user: w.meUser}, false)
		for _, p := range list.Projects {
			got[p.Id] = p.HasDraft
		}
		if want := map[string]bool{w.project: false, saved: true}; !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		if got, want := onceGradings(list), []string{"mine", "mine"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})

	t.Run("tells a guest the same, for their own room", func(t *testing.T) {
		w := newOnceWorld(t)
		sponsor := w.challenge("Best Use of AI", "scheduled", false, nil)
		room := w.room(sponsor, "Room 1")
		pitch := w.entry("Pitch", sponsor)
		w.evaluation(w.other, pitch, sponsor, w.rating)
		guest := w.guestAt(room, "Guest Judge")

		list := w.projects(who{user: guest.user, guest: guest.token}, false)
		if list.Challenge.Id != sponsor {
			t.Errorf("challenge %v, want %s", list.Challenge, sponsor)
		}
		if got, want := onceGradings(list), []string{"graded"}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		w.hidesOther(t, list)
	})

	t.Run("calls a project judged once its evaluation counts, as placings do", func(t *testing.T) {
		w := newOnceWorld(t)
		w.rubric("response", "Notes", true, nil, 1)
		alpha := w.entry("Alpha", w.general)
		// Alpha holds every rating, a written response left empty when time ran out, so
		// the judge's answered-everything flag is off. Bravo lacks a rating, and the
		// flag is on.
		w.evaluation(w.me, alpha, w.general, w.rating)
		bravo := w.evaluation(w.me, w.project, w.general)
		w.exec(`UPDATE judging_evaluation SET is_complete = true WHERE id = $1`, bravo)

		shown := w.projects(who{user: w.meUser}, false)
		counted := map[string]bool{}
		for _, p := range shown.Projects {
			counted[p.Id] = p.GetMyEvaluation().GetCounted()
		}
		if want := map[string]bool{alpha: true, w.project: false}; !maps.Equal(counted, want) {
			t.Errorf("counted %v, want %v", counted, want)
		}
		if shown.JudgedCount != 1 {
			t.Errorf("judged %d", shown.JudgedCount)
		}

		hidden := w.projects(who{user: w.meUser}, true)
		if len(hidden.Projects) != 1 || hidden.Projects[0].Id != w.project {
			t.Errorf("hiding the judged left %v", hidden.Projects)
		}
	})
}

func TestOnceDeliberationAddWhatCanGoOnAShortlist(t *testing.T) {
	t.Parallel()
	w := newOnceWorld(t)
	section := w.id(`INSERT INTO judging_deliberation_section (judge_id, title) VALUES ($1, 'Top') RETURNING id`, w.me)
	add := func(entry string) error {
		_, err := w.as(w.meUser).DeliberationAdd(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceDeliberationAddRequest{
			HackathonId: w.hack, SectionId: section, EntryId: entry,
		}))
		return err
	}
	listed := func() int {
		return w.count(`SELECT count(*)::int FROM judging_deliberation_entry WHERE section_id = $1`, section)
	}
	// Counting is every rating in. The judge's answered-everything flag is off for the
	// first and on for the second.
	counted := w.entry("Counted", w.general)
	w.evaluation(w.me, counted, w.general, w.rating)
	unrated := w.entry("Unrated", w.general)
	w.exec(`UPDATE judging_evaluation SET is_complete = true WHERE id = $1`, w.evaluation(w.me, unrated, w.general))

	t.Run("takes a project once the judge's evaluation counts, as placings do", func(t *testing.T) {
		if err := add(counted); err != nil {
			t.Fatal(err)
		}
		if n := listed(); n != 1 {
			t.Errorf("%d listed", n)
		}
	})

	t.Run("refuses a project the judge has not evaluated", func(t *testing.T) {
		refusal(t, add(w.project), connect.CodeFailedPrecondition, onceNotFinished)
	})

	t.Run("refuses an evaluation that lacks a rating, however the judge answered", func(t *testing.T) {
		refusal(t, add(unrated), connect.CodeFailedPrecondition, onceNotFinished)
	})

	if n := listed(); n != 1 {
		t.Errorf("%d listed, want only the project that counts", n)
	}
}

func TestOnceProjectWhetherTheJudgeMayWrite(t *testing.T) {
	t.Parallel()
	t.Run("is open to write on a project nobody has", func(t *testing.T) {
		sheet := newOnceWorld(t).sheet()
		if sheet.Grading != "open" || !sheet.Access.CanEdit || sheet.Access.Reason != nil || sheet.Access.GradedElsewhere {
			t.Errorf("got %v %v", sheet.Grading, sheet.Access)
		}
	})

	t.Run("is read-only on a project another judge graded", func(t *testing.T) {
		w := newOnceWorld(t)
		w.evaluation(w.other, w.project, w.general)
		sheet := w.sheet()
		a := sheet.Access
		if sheet.Grading != "graded" || a.CanEdit || a.GetReason() != onceGradedElsewhere || !a.GradedElsewhere ||
			a.NeedsRoom || a.Ended || a.OpensAt != nil || a.DeadlineAt != nil {
			t.Errorf("got %v %v", sheet.Grading, a)
		}
		// Still there to read.
		if sheet.Entry.Title != "Tidewater" || len(sheet.Rubric) != 1 || sheet.Evaluation != nil {
			t.Errorf("got %v", sheet)
		}
		w.hidesOther(t, sheet)
	})

	t.Run("is read-only on a project another judge is grading", func(t *testing.T) {
		w := newOnceWorld(t)
		w.draft(draftOf{judge: w.other, entry: w.project, challenge: w.general, updatedAt: minutesAgo(1)})
		sheet := w.sheet()
		a := sheet.Access
		if sheet.Grading != "in_progress" || a.CanEdit || a.GetReason() != onceBeingGraded || !a.GradedElsewhere || a.NeedsRoom {
			t.Errorf("got %v %v", sheet.Grading, a)
		}
		if sheet.Draft != nil {
			t.Errorf("shows another judge's draft %v", sheet.Draft)
		}
		w.hidesOther(t, sheet)
	})

	t.Run("stays the judge's own project when another judge also graded it", func(t *testing.T) {
		w := newOnceWorld(t)
		w.evaluation(w.other, w.project, w.general, w.rating)
		w.evaluation(w.me, w.project, w.general, w.rating)
		sheet := w.sheet()
		if sheet.Grading != "mine" || !sheet.Access.CanEdit {
			t.Errorf("got %v %v", sheet.Grading, sheet.Access)
		}
	})

	t.Run("does not hide that judging is closed behind the grading", func(t *testing.T) {
		w := newOnceWorld(t)
		w.exec(`UPDATE judging_config SET state = 'closed', closed_at = now() WHERE hackathon_id = $1`, w.hack)
		w.evaluation(w.other, w.project, w.general)
		sheet := w.sheet()
		if sheet.Access.CanEdit || sheet.Access.GetReason() != onceClosed {
			t.Errorf("got %v", sheet.Access)
		}
	})
}
