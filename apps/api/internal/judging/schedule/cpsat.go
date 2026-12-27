package schedule

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

// The fallback for when the in-app solver cannot build a schedule: the organiser
// downloads the problem, runs the CP-SAT script on a laptop (cpsat.py), and uploads
// what it writes. Nothing in the upload is trusted: it must answer the problem as
// it stands now (same fingerprint) and pass ValidateSchedule like any schedule the
// server builds. A server with Python and OR-Tools can run the script itself
// (Runner); what it prints is read here the same way.

const (
	problemFormat  = "query-judging-schedule-problem"
	solutionFormat = "query-judging-schedule-solution"
)

// CPSATCommand is the command shown next to the download.
const CPSATCommand = "uv run apps/cpsat/cpsat.py problem.json -o solution.json"

// Refusal is why a CP-SAT file was not accepted, in words for the organiser.
type Refusal string

func (r Refusal) Error() string { return string(r) }

func refusalf(format string, args ...any) Refusal { return Refusal(fmt.Sprintf(format, args...)) }

// Where a judge assignment came from.
const (
	SourceCPSAT = "cp-sat"
	SourceInApp = "in-app"
)

type problemRoom struct {
	ID          string `json:"id"`
	ChallengeID string `json:"challengeId"`
	BuildingID  string `json:"buildingId"`
	Sponsor     bool   `json:"sponsor"`
}

type problemTask struct {
	EntryID     string `json:"entryId"`
	ChallengeID string `json:"challengeId"`
	Sponsor     bool   `json:"sponsor"`
}

type problemPlacement struct {
	EntryID     string `json:"entryId"`
	ChallengeID string `json:"challengeId"`
	RoomID      string `json:"roomId"`
	Slot        int    `json:"slot"`
}

type problemJudge struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	ChallengeIDs   []string `json:"challengeIds"`
	RoomID         *string  `json:"roomId"`
	MaxConsecutive int      `json:"maxConsecutive"`
	// ExcludedEntryIDs are the projects the judge is on the team of.
	ExcludedEntryIDs []string `json:"excludedEntryIds,omitempty"`
}

type problemAssignment struct {
	EntryID     string `json:"entryId"`
	ChallengeID string `json:"challengeId"`
	JudgeID     string `json:"judgeId"`
}

type problemHead struct {
	Format      string        `json:"format"`
	Version     int           `json:"version"`
	Fingerprint string        `json:"fingerprint"`
	SlotCount   int           `json:"slotCount"`
	SameGap     int           `json:"sameGap"`
	CrossGap    int           `json:"crossGap"`
	Rooms       []problemRoom `json:"rooms"`
	Tasks       []problemTask `json:"tasks"`
}

// Problem is the file cpsat.py reads. Its fields are in the order the TypeScript
// wrote them, so the same inputs give the same bytes.
type Problem struct {
	problemHead
	// Hint is a schedule to start from, such as the best partial one the in-app
	// solver found.
	Hint []problemPlacement `json:"hint,omitempty"`
	// Judges, when there are any, asks for a judge for every presentation as well,
	// and also keeps each challenge's presentations in any slot within its judges.
	Judges []problemJudge `json:"judges,omitempty"`
	// AssignmentHint is where the in-app assignment would put the judges for Hint,
	// for CP-SAT to improve on. It is a pointer so an empty one is still written.
	AssignmentHint *[]problemAssignment `json:"assignmentHint,omitempty"`
}

// AssignmentProblem is a problem that only assigns judges: the schedule is given and
// CP-SAT leaves it alone.
type AssignmentProblem struct {
	problemHead
	Judges         []problemJudge      `json:"judges,omitempty"`
	Placements     []problemPlacement  `json:"placements"`
	Locked         []problemAssignment `json:"locked,omitempty"`
	AssignmentHint []problemAssignment `json:"assignmentHint"`
}

// Runnable is a problem the runner can send: a Problem or an AssignmentProblem.
type Runnable interface{ Attempts() int }

// Attempts is how many times the script may use its whole time limit: twice to
// place the presentations (strict, then relaxed), and once more to assign judges
// when there are any.
func (p Problem) Attempts() int { return 2 + attemptsFor(len(p.Judges)) }

// Attempts is how many times the script may use its whole time limit: once, to
// assign judges, as the schedule is given.
func (p AssignmentProblem) Attempts() int { return attemptsFor(len(p.Judges)) }

func attemptsFor(judges int) int {
	if judges > 0 {
		return 1
	}
	return 0
}

// ProblemJSON is a problem as JSON.stringify writes it, indented two spaces when
// pretty.
func ProblemJSON(problem any, pretty bool) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(problem); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func problemPlacements(rows []Placement) []problemPlacement {
	out := make([]problemPlacement, len(rows))
	for i, p := range rows {
		out[i] = problemPlacement(p)
	}
	return out
}

func problemAssignments(rows []JudgeAssignment) []problemAssignment {
	out := make([]problemAssignment, len(rows))
	for i, r := range rows {
		out[i] = problemAssignment(r)
	}
	return out
}

func judgesOf(judges []JudgeInput) []problemJudge {
	out := make([]problemJudge, len(judges))
	for i, j := range judges {
		out[i] = problemJudge{ID: j.ID, Kind: j.Kind, ChallengeIDs: append([]string{}, j.ChallengeIDs...), RoomID: j.RoomID, MaxConsecutive: j.runLimit(), ExcludedEntryIDs: j.TeamEntryIDs}
	}
	return out
}

func headOf(in PlanInputs, fingerprint string) problemHead {
	sponsorChallenges := map[string]bool{}
	tasks := make([]problemTask, len(in.Tasks))
	for i, t := range in.Tasks {
		tasks[i] = problemTask(t)
		if t.Sponsor {
			sponsorChallenges[t.ChallengeID] = true
		}
	}
	rooms := make([]problemRoom, len(in.Rooms))
	for i, r := range in.Rooms {
		rooms[i] = problemRoom{ID: r.ID, ChallengeID: r.ChallengeID, BuildingID: r.BuildingID, Sponsor: sponsorChallenges[r.ChallengeID]}
	}
	return problemHead{
		Format: problemFormat, Version: 1, Fingerprint: fingerprint,
		SlotCount: in.Slots, SameGap: in.SameGap, CrossGap: in.CrossGap, Rooms: rooms, Tasks: tasks,
	}
}

// CPSATProblem is the problem file for the plan. hint is a schedule to start from;
// judges, when there are any, ask for a judge for every presentation as well.
func CPSATProblem(in PlanInputs, fingerprint string, hint []Placement, judges []JudgeInput) Problem {
	problem := Problem{problemHead: headOf(in, fingerprint)}
	if len(hint) > 0 {
		problem.Hint = problemPlacements(hint)
	}
	if len(judges) > 0 {
		problem.Judges = judgesOf(judges)
		if len(hint) > 0 {
			assigned := problemAssignments(AssignJudges(in, hint, judges, nil).Assignment)
			problem.AssignmentHint = &assigned
		}
	}
	return problem
}

// assignmentFingerprint binds an assignment-only run to the placements it assigns
// judges to.
func assignmentFingerprint(placements []Placement) string {
	return CandidateKey("judges", false, placements)
}

// CPSATAssignmentProblem is a problem that only assigns judges to placements. keep
// stays as it is, such as the presentations already under way. in holds just the
// presentations in placements.
func CPSATAssignmentProblem(in PlanInputs, placements []Placement, judges []JudgeInput, keep []JudgeAssignment) AssignmentProblem {
	problem := AssignmentProblem{
		problemHead:    headOf(in, assignmentFingerprint(placements)),
		Placements:     problemPlacements(placements),
		AssignmentHint: problemAssignments(AssignJudges(in, placements, judges, keep).Assignment),
	}
	if len(judges) > 0 {
		problem.Judges = judgesOf(judges)
	}
	if len(keep) > 0 {
		problem.Locked = problemAssignments(keep)
	}
	return problem
}

// What cpsat.py wrote. Pointers tell a missing field from a zero one.
type solutionFile struct {
	Format      *string               `json:"format"`
	Version     *float64              `json:"version"`
	Fingerprint *string               `json:"fingerprint"`
	Status      *string               `json:"status"`
	Relaxed     *bool                 `json:"relaxed"`
	Placements  *[]*solutionPlacement `json:"placements"`
	Reasons     json.RawMessage       `json:"reasons"`
	Assignments json.RawMessage       `json:"assignments"`
}

type solutionPlacement struct {
	EntryID     *string  `json:"entryId"`
	ChallengeID *string  `json:"challengeId"`
	RoomID      *string  `json:"roomId"`
	Slot        *float64 `json:"slot"`
}

type solutionAssignment struct {
	EntryID     *string `json:"entryId"`
	ChallengeID *string `json:"challengeId"`
	JudgeID     *string `json:"judgeId"`
}

// parsed is a solution that has the shape cpsat.py gives it.
type parsed struct {
	status      string
	fingerprint string
	relaxed     bool
	placements  []Placement
	reasons     []string
	assignments []JudgeAssignment
	// hasAssignments tells a file with none from one with an empty list.
	hasAssignments bool
}

// parseSolution reads text as a solution file. ok is false for a file that is JSON
// but not the shape cpsat.py writes; valid is false for one that is not JSON.
func parseSolution(text string) (s parsed, valid, ok bool) {
	if !json.Valid([]byte(text)) {
		return parsed{}, false, false
	}
	var f solutionFile
	if json.Unmarshal([]byte(text), &f) != nil ||
		f.Format == nil || *f.Format != solutionFormat ||
		f.Version == nil || *f.Version != 1 ||
		f.Fingerprint == nil || f.Status == nil || f.Relaxed == nil || f.Placements == nil ||
		!slices.Contains([]string{"optimal", "feasible", "infeasible", "unknown"}, *f.Status) {
		return parsed{}, true, false
	}
	s = parsed{status: *f.Status, fingerprint: *f.Fingerprint, relaxed: *f.Relaxed}
	// Optional fields may be missing but not null.
	if f.Reasons != nil && (string(f.Reasons) == "null" || json.Unmarshal(f.Reasons, &s.reasons) != nil) {
		return parsed{}, true, false
	}
	for _, p := range *f.Placements {
		if p == nil || p.EntryID == nil || p.ChallengeID == nil || p.RoomID == nil || p.Slot == nil || *p.Slot != math.Trunc(*p.Slot) {
			return parsed{}, true, false
		}
		s.placements = append(s.placements, Placement{EntryID: *p.EntryID, ChallengeID: *p.ChallengeID, RoomID: *p.RoomID, Slot: int(*p.Slot)})
	}
	if f.Assignments != nil {
		var rows []*solutionAssignment
		if string(f.Assignments) == "null" || json.Unmarshal(f.Assignments, &rows) != nil {
			return parsed{}, true, false
		}
		s.hasAssignments = true
		for _, a := range rows {
			if a == nil || a.EntryID == nil || a.ChallengeID == nil || a.JudgeID == nil {
				return parsed{}, true, false
			}
			s.assignments = append(s.assignments, JudgeAssignment{EntryID: *a.EntryID, ChallengeID: *a.ChallengeID, JudgeID: *a.JudgeID})
		}
	}
	return s, true, true
}

// JudgeOutcome is who grades what for a schedule, and who worked it out.
type JudgeOutcome struct {
	Assignments []JudgeAssignment
	Metrics     JudgeMetrics
	// Source is SourceCPSAT when the file's own assignments passed the checks.
	Source string
}

// Solution is a CP-SAT schedule that passed the checks.
type Solution struct {
	// Status is "optimal" when CP-SAT proved no schedule beats this one, else
	// "feasible".
	Status        string
	Relaxed       bool
	Placements    []Placement
	Score         PlanScore
	ReducedBreaks []ReducedBreak
	Judging       JudgeOutcome
}

// judgeOutcome is the file's assignments when it has some and they keep the rules
// for the judges as they are now; otherwise the in-app ones.
func judgeOutcome(in PlanInputs, placements []Placement, judges []JudgeInput, given []JudgeAssignment) JudgeOutcome {
	if len(given) > 0 && ValidateJudgeAssignment(in, placements, judges, given).Valid {
		return JudgeOutcome{
			Assignments: slices.Clone(given),
			Metrics:     ScoreJudgeAssignment(in, placements, judges, given),
			Source:      SourceCPSAT,
		}
	}
	made := AssignJudges(in, placements, judges, nil)
	return JudgeOutcome{Assignments: made.Assignment, Metrics: made.Metrics, Source: SourceInApp}
}

// ReadCPSATSolution reads and checks an uploaded solution.json against the current
// problem. judges are the judges as they are now, whatever the problem listed. The
// error is what to tell the organiser.
func ReadCPSATSolution(in PlanInputs, fingerprint, text string, judges []JudgeInput) (Solution, error) {
	solution, valid, ok := parseSolution(text)
	if !valid {
		return Solution{}, Refusal("That file is not JSON. Upload the solution.json the script wrote.")
	}
	if !ok {
		return Solution{}, Refusal("That file is not a solution from cpsat.py. Upload the solution.json the script wrote.")
	}
	if solution.fingerprint != fingerprint {
		return Solution{}, Refusal("Projects, rooms, tables or timing changed since that problem was downloaded. Download it again and re-run the script.")
	}
	if solution.status == "infeasible" {
		why := ""
		if len(solution.reasons) > 0 {
			why = " " + strings.Join(solution.reasons, " ")
		}
		return Solution{}, refusalf("CP-SAT proved no schedule fits this window and these rooms.%s Widen the window, shorten the slots or add rooms.", why)
	}
	if solution.status == "unknown" || len(solution.placements) == 0 {
		return Solution{}, Refusal("CP-SAT ran out of time before finding a schedule. Re-run it with a larger --time-limit.")
	}

	placements := solution.placements
	// Judge it by the rules, not by what the file claims about itself.
	strict := ValidateSchedule(in, placements, false)
	check := strict
	if !strict.Valid {
		check = ValidateSchedule(in, placements, true)
	}
	if !check.Valid {
		return Solution{}, refusalf("That schedule breaks the rules: %s", strings.Join(check.Errors[:min(3, len(check.Errors))], " "))
	}
	return Solution{
		Status:        solution.status,
		Relaxed:       !strict.Valid,
		Placements:    placements,
		Score:         ScoreSchedule(in, placements),
		ReducedBreaks: check.ReducedBreaks,
		Judging:       judgeOutcome(in, placements, judges, solution.assignments),
	}, nil
}

// Assigned is what cpsat.py printed for an assignment problem, once it passed the
// checks.
type Assigned struct {
	// Status is "optimal" or "feasible".
	Status      string
	Assignments []JudgeAssignment
	Metrics     JudgeMetrics
}

// ReadCPSATAssignments reads what cpsat.py printed for a CPSATAssignmentProblem.
// Unlike a new schedule, nothing here is optional: the assignments must keep the
// rules for the judges, leave every one in keep as it was, and break no rule that
// keep did not already break. The error is what to tell the organiser.
func ReadCPSATAssignments(in PlanInputs, placements []Placement, judges []JudgeInput, keep []JudgeAssignment, text string) (Assigned, error) {
	solution, valid, ok := parseSolution(text)
	if !valid {
		return Assigned{}, Refusal("CP-SAT did not print a solution.")
	}
	if !ok {
		return Assigned{}, Refusal("CP-SAT did not print a solution from cpsat.py.")
	}
	if solution.fingerprint != assignmentFingerprint(placements) {
		return Assigned{}, Refusal("CP-SAT answered a different schedule.")
	}
	if solution.status == "infeasible" || solution.status == "unknown" {
		return Assigned{}, Refusal("CP-SAT found no assignment of judges in the time it had.")
	}
	if !solution.hasAssignments {
		return Assigned{}, Refusal("CP-SAT did not assign judges.")
	}

	assignments := solution.assignments
	before := map[string]bool{}
	for _, p := range ValidateJudgeAssignment(in, placements, judges, keep).Problems {
		before[p] = true
	}
	var broken []string
	for _, p := range ValidateJudgeAssignment(in, placements, judges, assignments).Problems {
		if !before[p] {
			broken = append(broken, p)
		}
	}
	if len(broken) > 0 {
		return Assigned{}, refusalf("CP-SAT assigned judges against the rules: %s", strings.Join(broken[:min(3, len(broken))], " "))
	}
	given := make(map[string]string, len(assignments))
	for _, a := range assignments {
		given[TaskKey(a.EntryID, a.ChallengeID)] = a.JudgeID
	}
	for _, k := range keep {
		if judgeID, ok := given[TaskKey(k.EntryID, k.ChallengeID)]; !ok || judgeID != k.JudgeID {
			return Assigned{}, Refusal("CP-SAT changed an assignment it was told to keep.")
		}
	}
	return Assigned{Status: solution.status, Assignments: assignments, Metrics: ScoreJudgeAssignment(in, placements, judges, assignments)}, nil
}
