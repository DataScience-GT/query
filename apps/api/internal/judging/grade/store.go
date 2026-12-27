package grade

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// The judge desk's reads and writes around one evaluation: which challenge a judge
// is evaluating, whether they may write now, the write itself, and submitting drafts
// whose time ran out. The edition's challenges and rubric are plain reads, which the
// desk makes with dbq.Queries.GradeChallenges and GradeRubric.
//
// A judge evaluates a project for a root challenge: General, a sponsor prize, or a
// group such as "MLH Challenges". Children of a group are what the team opted into,
// shown as tags; the presentation, the room and the evaluation all belong to the
// root.

// GuestScope is the challenges a guest may see: their room's, and everything below it.
func GuestScope(challenges []dbq.JudgingChallenge, roomChallengeID string) map[string]bool {
	scope := map[string]bool{roomChallengeID: true}
	for _, c := range judging.DescendantsOf(challenges, roomChallengeID) {
		scope[c.ID] = true
	}
	return scope
}

// InJudgeScope says whether judge may see challengeID at all.
func InJudgeScope(judge *judging.Principal, challenges []dbq.JudgingChallenge, challengeID string) bool {
	if judge.Kind == judging.KindMember {
		return slices.ContainsFunc(challenges, func(c dbq.JudgingChallenge) bool { return c.ID == challengeID })
	}
	return GuestScope(challenges, judge.RoomChallengeID)[challengeID]
}

// Seat is the room a judge is sitting in right now.
type Seat struct {
	RoomID, RoomName string
	// ChallengeID is the root of the challenge the room serves.
	ChallengeID string
}

// SeatOf is the room a judge is sitting in right now, if it is still open.
func SeatOf(ctx context.Context, db dbq.DBTX, judgeID string, challenges []dbq.JudgingChallenge) (*Seat, error) {
	row, err := dbq.New(db).GradeSeat(ctx, judgeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	seat := &Seat{RoomID: row.RoomID, RoomName: row.RoomName, ChallengeID: row.ChallengeID}
	if root := judging.RootOf(challenges, row.ChallengeID); root != nil {
		seat.ChallengeID = root.ID
	}
	return seat, nil
}

// memberMayGrade: sponsor challenges belong to the sponsor's own judges, so a member
// (table) judge grades one only while seated in a room that serves it.
func memberMayGrade(root dbq.JudgingChallenge, seat *Seat) bool {
	return !judging.IsSponsorChallenge(root) || (seat != nil && seat.ChallengeID == root.ID)
}

// MemberScope is the challenges a member judge may pick right now: the general ones,
// and a sponsor's (with everything below it) only from a seat in its room.
func MemberScope(challenges []dbq.JudgingChallenge, seat *Seat) map[string]bool {
	scope := map[string]bool{}
	for _, c := range challenges {
		if root := judging.RootOf(challenges, c.ID); root != nil && memberMayGrade(*root, seat) {
			scope[c.ID] = true
		}
	}
	return scope
}

// EvaluatedChallenge is the root challenge a judge is evaluating. A guest always
// evaluates their room's; a filter they pass has to sit inside it. A member evaluates
// the root of what they picked, or else the room they sit in, or else General, and
// only a sponsor's challenge from a seat in the room that serves it. requestedID is ""
// for none.
func EvaluatedChallenge(judge *judging.Principal, challenges []dbq.JudgingChallenge, requestedID string, seat *Seat) (dbq.JudgingChallenge, error) {
	guest := judge.Kind == judging.KindGuest
	if requestedID != "" && !InJudgeScope(judge, challenges, requestedID) {
		if guest {
			return dbq.JudgingChallenge{}, rpc.Refuse(connect.CodePermissionDenied, "That challenge is not judged at your room or table.")
		}
		return dbq.JudgingChallenge{}, rpc.Refuse(connect.CodeNotFound, "That challenge is not part of this hackathon.")
	}

	pick := requestedID
	switch {
	case guest:
		pick = judge.RoomChallengeID
	case pick == "" && seat != nil:
		pick = seat.ChallengeID
	case pick == "":
		for _, general := range []bool{true, false} {
			i := slices.IndexFunc(challenges, func(c dbq.JudgingChallenge) bool { return c.ParentID == nil && (c.IsGeneral || !general) })
			if i >= 0 {
				pick = challenges[i].ID
				break
			}
		}
	}
	var root *dbq.JudgingChallenge
	if pick != "" {
		root = judging.RootOf(challenges, pick)
	}
	if root == nil {
		return dbq.JudgingChallenge{}, rpc.Refuse(connect.CodeFailedPrecondition,
			"This hackathon has no judging challenges yet. Ask an organizer to import projects first.")
	}
	if !guest && !memberMayGrade(*root, seat) {
		return dbq.JudgingChallenge{}, rpc.Refuse(connect.CodePermissionDenied,
			"Sponsor judges grade "+root.Label+". Sit in its room to grade it.")
	}
	return *root, nil
}

// Switches are the edition's judging state and what it shows.
type Switches struct {
	// State is draft, open or closed.
	State         string
	ShowAllScores bool
	ClosedAt      *time.Time
}

// JudgingSwitches is the edition's judging state, read only: a missing row is a
// draft.
func JudgingSwitches(ctx context.Context, db dbq.DBTX, hackathonID string) (Switches, error) {
	row, err := dbq.New(db).GradeSwitches(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Switches{State: "draft"}, nil
	}
	return Switches{row.State, row.ShowAllScores, row.ClosedAt}, err
}

// AssertJudgingOpen refuses a write unless judging is open. It holds a share lock on
// the config row, so an organiser closing judging waits for writes already under way
// and none start after. Run it inside the write's transaction.
func AssertJudgingOpen(ctx context.Context, tx dbq.DBTX, hackathonID string) error {
	state, err := dbq.New(tx).GradeConfigState(ctx, hackathonID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	switch state {
	case "open":
		return nil
	case "closed":
		return rpc.Refuse(connect.CodeFailedPrecondition, "Judging is closed. Your submitted evaluations are read-only now.")
	}
	return rpc.Refuse(connect.CodeFailedPrecondition, "Judging has not opened yet. Your answers can be saved once organizers open it.")
}

// AssertGuestSeated is, for a guest's write, the check that their session is still
// live. It share-locks the session so an organiser revoking the room's link waits for
// this write rather than racing it. A member passes.
func AssertGuestSeated(ctx context.Context, tx dbq.DBTX, judge *judging.Principal, now time.Time) error {
	if judge.Kind != judging.KindGuest {
		return nil
	}
	session, err := dbq.New(tx).GradeGuestSession(ctx, dbq.GradeGuestSessionParams{ID: judge.SessionID, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return rpc.Refuse(connect.CodeUnauthenticated, judging.GuestSessionEnded)
	}
	if err != nil {
		return err
	}
	// The desk refuses an unadmitted guest before it gets here. This is the same rule
	// where the write happens, so a new write path cannot skip it.
	if session.AdmittedAt == nil {
		return rpc.Refuse(connect.CodePermissionDenied, judging.GuestNotAdmitted)
	}
	return nil
}

// isOnEntryTeam says whether userID is on the team behind an entry: linked to one of
// its members, listed on it by email, or on the portal team that submitted it.
//
// Email counts because a Devpost entry keeps its members as a name and an address,
// unlinked until they claim it, and claiming needs a checked-in participant row that
// an approved judge cannot have. The address is compared with the one on the account
// and the one on the judge application, in lower case, since either may be what
// Devpost has.
func isOnEntryTeam(ctx context.Context, q *dbq.Queries, hackathonID string, entry dbq.GradeEntryInChallengeRow, userID string) (bool, error) {
	_, err := q.GradeEntryMemberOnTeam(ctx, dbq.GradeEntryMemberOnTeamParams{EntryID: entry.ID, UserID: userID, HackathonID: hackathonID})
	if err == nil {
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) || entry.SourceProjectID == nil {
		return false, ignoreNoRows(err)
	}
	_, err = q.GradeSubmittedProjectTeam(ctx, dbq.GradeSubmittedProjectTeamParams{ProjectID: *entry.SourceProjectID, UserID: userID})
	return err == nil, ignoreNoRows(err)
}

func ignoreNoRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

// Entry is a project as a judge sees it.
type Entry struct {
	ID, Title, Description  string
	SubmissionURL, VideoURL *string
	DemoLinks, Technologies []string
	ParticipantCount        int32
}

// EntryInput names a project in a challenge. Judge is the grading judge, to refuse an
// entry they are on the team of; nil for a read that is not a judge's.
type EntryInput struct {
	HackathonID, EntryID string
	Challenge            dbq.JudgingChallenge
	Judge                *judging.Principal
}

// LoadEntryInChallenge is a live project entered in the challenge, or NotFound.
func LoadEntryInChallenge(ctx context.Context, db dbq.DBTX, in EntryInput) (Entry, error) {
	q := dbq.New(db)
	row, err := q.GradeEntryInChallenge(ctx, dbq.GradeEntryInChallengeParams{ChallengeID: in.Challenge.ID, EntryID: in.EntryID, HackathonID: in.HackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, rpc.Refuse(connect.CodeNotFound,
			"That project is not judged in "+in.Challenge.Label+". It may have been withdrawn; go back to the project list.")
	}
	if err != nil {
		return Entry{}, err
	}

	// A judge who also competed must not score their own team. Registering is refused
	// for judges, but a judge can be added to a Devpost entry by email or invited onto
	// a team. A guest has no judge account of their own, so the accounts they were
	// signed in as stand in for it: the one that scanned the room's code and the one
	// signed in now.
	if in.Judge != nil {
		accounts := in.Judge.AccountIDs
		if in.Judge.Kind == judging.KindMember {
			accounts = []string{in.Judge.UserID}
		}
		for _, userID := range accounts {
			onTeam, err := isOnEntryTeam(ctx, q, in.HackathonID, row, userID)
			if err != nil {
				return Entry{}, err
			}
			if onTeam {
				return Entry{}, rpc.Refuse(connect.CodePermissionDenied, "You are on this project's team, so you can't grade it.")
			}
		}
	}

	return Entry{
		ID: row.ID, Title: row.Title, Description: row.Description, SubmissionURL: row.SubmissionUrl, VideoURL: row.VideoUrl,
		DemoLinks: row.DemoLinks, Technologies: row.Technologies, ParticipantCount: row.ParticipantCount,
	}, nil
}

// Presentation is the appointment a project has for a challenge.
type Presentation struct {
	ID, RoomID                   string
	StartsAt, DeadlineAt, EndsAt time.Time
	// AssignedJudgeID is for the timing rules only: never send it to a judge.
	AssignedJudgeID *string
}

// AccessInput says whose write to time, and against what.
type AccessInput struct {
	HackathonID, JudgeID, EntryID string
	Challenge                     dbq.JudgingChallenge
	Challenges                    []dbq.JudgingChallenge
	// Evaluation is the judge's submitted evaluation of the project, nil for none.
	Evaluation *judging.TimingEvaluation
	// Grace is judging.DeadlineGrace when the caller is writing.
	Grace time.Duration
}

// Access is whether the judge may write now, with the presentation it is tied to.
type Access struct {
	Timing       judging.EvaluationTiming
	Presentation *Presentation
	// ReservedUntil is when the project opens to this judge, if it is held back for
	// another judge until then, for the grading state a read reports.
	ReservedUntil *time.Time
}

// EvaluationAccess is whether the judge may write their evaluation of an entry for a
// challenge now, with the presentation it is tied to. It reads the saved schedule and
// where the judge sits; the rule itself is judging.CheckTiming. A presentation
// assigned to another judge is refused until its takeover time, which is how a claim
// honours the assignment: every claim runs this inside the transaction that holds the
// grading lock (ClaimGrading), and the assigned judge's draft keeps others off once
// they have started.
func EvaluationAccess(ctx context.Context, db dbq.DBTX, in AccessInput, now time.Time) (Access, error) {
	q := dbq.New(db)
	schedule, err := q.GradeSchedule(ctx, in.HackathonID)
	hasSchedule := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Access{}, err
	}

	var access Access
	var appointment *judging.TimingAppointment
	if hasSchedule {
		found, err := q.GradeAppointment(ctx, dbq.GradeAppointmentParams{ScheduleID: schedule.ID, EntryID: in.EntryID, ChallengeID: in.Challenge.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Access{}, err
		}
		if err == nil {
			access.Presentation = &Presentation{found.ID, found.RoomID, found.StartsAt, found.DeadlineAt, found.EndsAt, found.AssignedJudgeID}
			appointment = &judging.TimingAppointment{
				ID: found.ID, StartsAt: found.StartsAt, DeadlineAt: found.DeadlineAt, AssignedJudgeID: found.AssignedJudgeID,
				Slot: &judging.SlotMinutes{SetupMinutes: schedule.SetupMinutes, JudgingMinutes: schedule.JudgingMinutes},
			}
		}
	}

	seat, err := SeatOf(ctx, db, in.JudgeID, in.Challenges)
	if err != nil {
		return Access{}, err
	}
	mode := judging.EffectiveMode(in.Challenges, in.Challenge.ID)
	if mode == "" {
		mode = judging.ModeScheduled
	}
	timing := judging.TimingInput{
		JudgeID: in.JudgeID, HasSchedule: hasSchedule, Mode: mode, ChallengeID: in.Challenge.ID,
		Evaluation: in.Evaluation, Appointment: appointment, Grace: in.Grace,
	}
	if seat != nil {
		timing.PresenceChallengeID = &seat.ChallengeID
	}
	access.Timing = judging.CheckTiming(timing, now)
	// A judge's own evaluation is theirs whoever the presentation was assigned to.
	if hasSchedule && mode == judging.ModeScheduled && in.Evaluation == nil {
		access.ReservedUntil = judging.ReservedUntil(appointment, in.JudgeID, now)
	}
	return access, nil
}

// lockGrading serialises the writers of one project's grade for one challenge until
// the transaction ends: a judge's submit, another judge's first save, and the
// deadline submission each check that nobody else has the project and then write,
// which two of them cannot do at once. Transaction-level, so it is safe behind the
// connection pooler. Take a draft's row lock before this one, and take several in key
// order (LockKey), so the locks cannot deadlock.
func lockGrading(ctx context.Context, tx dbq.DBTX, entryID, challengeID string) error {
	return dbq.New(tx).GradeLockGrading(ctx, LockKey(entryID, challengeID))
}

// ClaimInput is a judge's claim of a project for a challenge.
type ClaimInput struct {
	JudgeID, EntryID string
	Challenge        dbq.JudgingChallenge
}

// ClaimGrading is, for a judge who has not graded a project yet and is about to write
// to it, the step that takes the project's grading lock, then refuses if another judge
// has graded it or is grading it now (see Draft.Holds). Run it in the write's
// transaction after the judge's own rows are locked, and skip it for a judge editing
// their own evaluation.
//
// This is also what keeps a late takeover off a presentation whose assigned judge has
// started: their draft holds it. Whether the judge may claim a presentation assigned
// to someone else yet is EvaluationAccess's call, run next under this lock.
func ClaimGrading(ctx context.Context, tx dbq.DBTX, in ClaimInput, now time.Time) error {
	if err := lockGrading(ctx, tx, in.EntryID, in.Challenge.ID); err != nil {
		return err
	}

	q := dbq.New(tx)
	others := dbq.GradeOtherEvaluatorsParams{EntryID: in.EntryID, ChallengeID: in.Challenge.ID, JudgeID: in.JudgeID}
	evaluators, err := q.GradeOtherEvaluators(ctx, others)
	if err != nil {
		return err
	}
	rows, err := q.GradeOtherDrafts(ctx, dbq.GradeOtherDraftsParams(others))
	if err != nil {
		return err
	}
	drafts := make([]Draft, len(rows))
	for i, row := range rows {
		drafts[i] = Draft{row.JudgeID, row.UpdatedAt, row.DeadlineAt}
	}

	if refusal := Refusal(StateOf(in.JudgeID, evaluators, drafts, now, false), in.Challenge.Label); refusal != "" {
		return rpc.Refuse(connect.CodeAlreadyExists, refusal)
	}
	return nil
}

// Existing is the evaluation a write revises.
type Existing struct {
	ID       string
	Revision int32
}

// WriteInput is one evaluation to write.
type WriteInput struct {
	HackathonID, JudgeID, EntryID, ChallengeID string
	AppointmentID                              *string
	Answers                                    CheckedAnswers
	// Existing is the evaluation this is the next revision of, nil for a first one.
	Existing *Existing
	// At is when it counts as submitted: now, or the deadline that passed.
	At   time.Time
	Auto bool
}

// Written is the evaluation a write made or revised.
type Written struct {
	EvaluationID string
	Revision     int32
}

// WriteEvaluation writes one evaluation: the row (new, or the next revision of the
// existing one), its ratings and responses, and a revision snapshot. The first result
// of a scheduled presentation also stamps the schedule, which from then on cannot be
// dropped. The caller holds the locks and has checked access.
func WriteEvaluation(ctx context.Context, tx dbq.DBTX, in WriteInput) (Written, error) {
	q := dbq.New(tx)
	answers := in.Answers
	revision := int32(1)
	if in.Existing != nil {
		revision = in.Existing.Revision + 1
	}

	var evaluationID string
	if in.Existing != nil {
		evaluationID = in.Existing.ID
		if err := q.GradeEvaluationRewrite(ctx, dbq.GradeEvaluationRewriteParams{ID: evaluationID, Revision: revision, IsComplete: answers.IsComplete, UpdatedAt: in.At}); err != nil {
			return Written{}, err
		}
		if err := q.GradeRatingsDelete(ctx, evaluationID); err != nil {
			return Written{}, err
		}
		if err := q.GradeResponsesDelete(ctx, evaluationID); err != nil {
			return Written{}, err
		}
	} else {
		insert := dbq.GradeEvaluationInsertParams{
			HackathonID: in.HackathonID, JudgeID: in.JudgeID, EntryID: in.EntryID, ChallengeID: in.ChallengeID,
			AppointmentID: in.AppointmentID, IsComplete: answers.IsComplete, Revision: revision, At: in.At,
		}
		if in.Auto {
			insert.AutoSubmittedAt = &in.At
		}
		id, err := q.GradeEvaluationInsert(ctx, insert)
		if err != nil {
			return Written{}, err
		}
		evaluationID = id
	}

	if len(answers.Ratings) > 0 {
		rows := dbq.GradeRatingsInsertParams{EvaluationID: evaluationID}
		for _, rating := range answers.Ratings {
			rows.ItemIds, rows.Values = append(rows.ItemIds, rating.ItemID), append(rows.Values, rating.Value)
		}
		if err := q.GradeRatingsInsert(ctx, rows); err != nil {
			return Written{}, err
		}
	}
	if len(answers.Responses) > 0 {
		rows := dbq.GradeResponsesInsertParams{EvaluationID: evaluationID}
		for _, response := range answers.Responses {
			rows.ItemIds, rows.Values, rows.IsPublic = append(rows.ItemIds, response.ItemID), append(rows.Values, response.Value), append(rows.IsPublic, response.IsPublic)
		}
		if err := q.GradeResponsesInsert(ctx, rows); err != nil {
			return Written{}, err
		}
	}

	snapshot, err := json.Marshal(struct {
		Answers
		IsComplete bool `json:"isComplete"`
		Auto       bool `json:"auto"`
	}{SnapshotOf(answers), answers.IsComplete, in.Auto})
	if err != nil {
		return Written{}, err
	}
	if err := q.GradeRevisionInsert(ctx, dbq.GradeRevisionInsertParams{EvaluationID: evaluationID, Revision: revision, Snapshot: snapshot, CreatedAt: in.At}); err != nil {
		return Written{}, err
	}

	if in.AppointmentID != nil {
		if err := q.GradeScheduleFirstResult(ctx, dbq.GradeScheduleFirstResultParams{HackathonID: in.HackathonID, At: in.At}); err != nil {
			return Written{}, err
		}
	}
	return Written{evaluationID, revision}, nil
}

// reconcileBatch is how many drafts one read submits. The rest wait for the next one:
// a desk poll is never more than fifteen seconds away.
const reconcileBatch = 50

// ReconcileDueDrafts submits drafts whose deadline has passed, as of their deadline,
// marked as submitted for the judge, complete or not. Run it at the top of desk reads
// (and anything else that reports on evaluations): there is no background worker.
//
// Only drafts that could have been submitted count: judging open, or closed after the
// deadline passed. Concurrent readers lock with SKIP LOCKED, so a draft is submitted
// once, and a judge's own submit (which locks the draft first) wins over this. A draft
// that can no longer be submitted (the guest's session was revoked before the
// deadline, the project was withdrawn, the schedule was dropped, another judge already
// graded the project) keeps its answers and loses its deadline. So does a draft with no
// answers in it: the judge only opened the project (desk startGrading), and that is not
// a grade.
//
// Each project is graded once, so the batch takes the grading lock of every project it
// touches before it writes anything: in key order, and ahead of any write, so it
// cannot deadlock with another batch or with a judge's submit.
func ReconcileDueDrafts(ctx context.Context, db judging.DB, hackathonID string, now time.Time) error {
	_, err := reconcileDue(ctx, db, hackathonID, now)
	return err
}

// ReconcileAllDueDrafts is ReconcileDueDrafts until a batch finds nothing, for a
// read that cannot leave the rest for the next one. A draft another reader holds is
// theirs to submit.
func ReconcileAllDueDrafts(ctx context.Context, db judging.DB, hackathonID string, now time.Time) error {
	for {
		if done, err := reconcileDue(ctx, db, hackathonID, now); err != nil || done == 0 {
			return err
		}
	}
}

// reconcileDue submits one batch and says how many drafts it dealt with. Each one is
// deleted or loses its deadline, so it is not due again.
func reconcileDue(ctx context.Context, db judging.DB, hackathonID string, now time.Time) (int, error) {
	// Waits out the grace a judge's own submit gets, so the two never race.
	due := dbq.GradeDueAnyParams{HackathonID: hackathonID, Cutoff: now.Add(-judging.DeadlineGrace)}

	// Cheap check first: on almost every read nothing is due.
	if _, err := dbq.New(db).GradeDueAny(ctx, due); err != nil {
		return 0, ignoreNoRows(err)
	}

	done := 0
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		drafts, err := q.GradeDueDrafts(ctx, dbq.GradeDueDraftsParams{HackathonID: due.HackathonID, Cutoff: due.Cutoff, Batch: reconcileBatch})
		if err != nil || len(drafts) == 0 {
			return err
		}

		rubric, err := q.GradeRubric(ctx, hackathonID)
		if err != nil {
			return err
		}
		judgeIDs := make([]string, len(drafts))
		for i, draft := range drafts {
			judgeIDs[i] = draft.JudgeID
		}
		judges, err := q.GradeJudgeKinds(ctx, judgeIDs)
		if err != nil {
			return err
		}
		kindOf := make(map[string]string, len(judges))
		for _, judge := range judges {
			kindOf[judge.ID] = judge.Kind
		}

		locks := map[string][2]string{}
		for _, draft := range drafts {
			locks[LockKey(draft.EntryID, draft.ChallengeID)] = [2]string{draft.EntryID, draft.ChallengeID}
		}
		for _, key := range slices.Sorted(maps.Keys(locks)) {
			if err := lockGrading(ctx, tx, locks[key][0], locks[key][1]); err != nil {
				return err
			}
		}

		for _, draft := range drafts {
			submitted, err := submitDue(ctx, tx, rubric, kindOf, hackathonID, draft)
			if err != nil {
				return err
			}
			if !submitted {
				err = q.GradeDraftRetain(ctx, draft.ID)
			} else {
				err = q.GradeDraftDelete(ctx, draft.ID)
			}
			if err != nil {
				return err
			}
		}
		done = len(drafts)
		return nil
	})
	return done, err
}

// submitDue writes the evaluation a due draft stands for, and says whether it did.
func submitDue(ctx context.Context, tx dbq.DBTX, rubric []dbq.JudgingRubricItem, kindOf map[string]string, hackathonID string, draft dbq.GradeDueDraftsRow) (bool, error) {
	q := dbq.New(tx)
	deadlineAt := *draft.DeadlineAt
	kind, known := kindOf[draft.JudgeID]
	if !known || draft.AppointmentID == nil {
		return false, nil
	}
	if kind == judging.KindGuest {
		if _, err := q.GradeGuestSeatedAt(ctx, dbq.GradeGuestSeatedAtParams{JudgeID: draft.JudgeID, At: deadlineAt}); err != nil {
			return false, ignoreNoRows(err)
		}
	}
	if _, err := q.GradeEntryStillJudged(ctx, dbq.GradeEntryStillJudgedParams{ChallengeID: draft.ChallengeID, EntryID: draft.EntryID}); err != nil {
		return false, ignoreNoRows(err)
	}

	// Never overwrite a result the judge submitted themselves, and a project another
	// judge graded is graded.
	_, err := q.GradeEvaluationOfProject(ctx, dbq.GradeEvaluationOfProjectParams{EntryID: draft.EntryID, ChallengeID: draft.ChallengeID})
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}

	answers, _ := CheckAnswers(rubric, DecodeAnswers(draft.Ratings, draft.Responses), kind, Lenient)
	if len(answers.Ratings) == 0 && len(answers.Responses) == 0 {
		return false, nil
	}
	_, err = WriteEvaluation(ctx, tx, WriteInput{
		HackathonID: hackathonID, JudgeID: draft.JudgeID, EntryID: draft.EntryID, ChallengeID: draft.ChallengeID,
		AppointmentID: draft.AppointmentID, Answers: answers, At: deadlineAt, Auto: true,
	})
	return err == nil, err
}
