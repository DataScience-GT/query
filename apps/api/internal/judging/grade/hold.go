package grade

import "slices"

import "time"

// Each project is graded once per (root) challenge, by one judge. Pure: the desk
// loads the rows, this decides.
//
// A project is closed to other judges once someone has submitted an evaluation of
// it. Until then a judge who is writing one holds it: their draft keeps other
// judges off for GradingHold after its last save, and a scheduled presentation's
// draft holds until its deadline. A draft left alone past that holds nothing, and a
// judge who starts afterwards takes the hold over. Evaluations that already exist
// twice, from before this rule, are left as they are.
//
// A presentation assigned to another judge is reserved for them until its takeover
// time (judging.TakeoverAt). An open project in that window reads "reserved". Once
// the assigned judge has a draft it reads "in_progress" like any other held
// project, so a judge who takes over after the window cannot take one the assigned
// judge started.

// GradingHold is how long after its last save a draft keeps other judges off the
// project.
const GradingHold = 10 * time.Minute

// GradingState is where a project stands for one judge.
type GradingState string

const (
	// StateMine: they graded it, or hold it.
	StateMine GradingState = "mine"
	// StateGraded: another judge did.
	StateGraded GradingState = "graded"
	// StateInProgress: another judge holds it.
	StateInProgress GradingState = "in_progress"
	// StateReserved: free, but kept for the judge assigned to it until a time.
	StateReserved GradingState = "reserved"
	// StateOpen: nobody has it.
	StateOpen GradingState = "open"
)

// Draft is a judge's unsubmitted answers to one project, as far as holding goes.
// The reads leave out one with an appointment and no deadline: its time ran out
// unsubmitted, and it holds nothing.
type Draft struct {
	JudgeID   string
	UpdatedAt time.Time
	// DeadlineAt is the presentation's deadline; nil for an untimed draft.
	DeadlineAt *time.Time
}

// Holds says whether the draft still keeps other judges off its project.
func (d Draft) Holds(now time.Time) bool {
	return now.Sub(d.UpdatedAt) < GradingHold || (d.DeadlineAt != nil && d.DeadlineAt.After(now))
}

// StateOf is one project's state for judgeID, from the judges who submitted an
// evaluation of it and the drafts of it for the challenge (every judge's, theirs
// included). A judge's own evaluation wins over another's, so a project both graded
// stays theirs to edit. reserved says the project is held back for another judge
// until a time (judging.ReservedUntil); it only shows on a project nobody has graded
// or holds.
func StateOf(judgeID string, evaluators []string, drafts []Draft, now time.Time, reserved bool) GradingState {
	if slices.Contains(evaluators, judgeID) {
		return StateMine
	}
	if len(evaluators) > 0 {
		return StateGraded
	}

	holding := false
	for _, draft := range drafts {
		if !draft.Holds(now) {
			continue
		}
		if draft.JudgeID == judgeID {
			return StateMine
		}
		holding = true
	}
	if holding {
		return StateInProgress
	}
	if reserved {
		return StateReserved
	}
	return StateOpen
}

// EntryEvaluation is the judge who submitted an evaluation of an entry.
type EntryEvaluation struct{ EntryID, JudgeID string }

// EntryDraft is a draft of an entry.
type EntryDraft struct {
	EntryID string
	Draft
}

// States is the state of each of entryIDs, from the rows of one challenge. reserved
// holds the entries kept back for another judge.
func States(judgeID string, entryIDs []string, evaluations []EntryEvaluation, drafts []EntryDraft, now time.Time, reserved map[string]bool) map[string]GradingState {
	evaluatorsOf := map[string][]string{}
	for _, evaluation := range evaluations {
		evaluatorsOf[evaluation.EntryID] = append(evaluatorsOf[evaluation.EntryID], evaluation.JudgeID)
	}
	draftsOf := map[string][]Draft{}
	for _, draft := range drafts {
		draftsOf[draft.EntryID] = append(draftsOf[draft.EntryID], draft.Draft)
	}

	states := make(map[string]GradingState, len(entryIDs))
	for _, entryID := range entryIDs {
		states[entryID] = StateOf(judgeID, evaluatorsOf[entryID], draftsOf[entryID], now, reserved[entryID])
	}
	return states
}

// Refusal is why a judge cannot write to a project in this state, or "" if they
// can. A reserved project is refused by the timing rules instead, which say when it
// opens.
func Refusal(state GradingState, challengeLabel string) string {
	switch state {
	case StateGraded:
		return "Another judge has already graded this project for " + challengeLabel + ". Each project is graded once."
	case StateInProgress:
		return "Another judge is grading this project right now. Pick another one."
	}
	return ""
}

// LockKey is what writers of one project's grade for one challenge lock on.
func LockKey(entryID, challengeID string) string {
	return "grading:" + entryID + ":" + challengeID
}
