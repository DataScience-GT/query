package intake

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Getting projects into judging: a Devpost submissions export, or the projects
// teams submitted through the portal. Both land in judging_entry; source remembers
// which, because a Devpost replace only ever swaps out the Devpost half.

// DevpostMaxBytes is the largest submissions export an import accepts.
const DevpostMaxBytes = 10 * 1024 * 1024

// What an import does with the projects already there.
const (
	ModeAutomatic = "automatic"
	ModeReplace   = "replace"
)

// ImportFacts is what depends on the current project list.
type ImportFacts struct {
	InventoryLocked, ClaimsStarted, HasEvaluations, ScheduleSaved bool
}

// ImportPlan is what an import does.
type ImportPlan struct {
	// Replace swaps out the Devpost projects; otherwise the import only adds.
	Replace bool
	// RevokeAccess signs guest judges out, because their rooms' projects change.
	RevokeAccess bool
}

// PlanImport decides whether an import replaces the Devpost projects or only adds
// new ones, and whether doing so has to sign guest judges out.
//
// Automatic replaces until anything depends on the current list (a room link, a
// claim, a score, a saved schedule), then only adds. Replace is the organiser
// insisting: refused once hackers, a schedule or scores depend on the list, and
// once room links are out it takes the hackathon's name typed out, because every
// guest judge is signed out. typed is nil when the organiser typed nothing.
func PlanImport(mode string, facts ImportFacts, typed *string, hackathonName string) (ImportPlan, error) {
	if mode == ModeAutomatic {
		settled := facts.InventoryLocked || facts.ClaimsStarted || facts.HasEvaluations || facts.ScheduleSaved
		return ImportPlan{Replace: !settled}, nil
	}

	switch {
	case facts.ClaimsStarted:
		return ImportPlan{}, rpc.Refuse(connect.CodeFailedPrecondition, "Hackers have started claiming projects, so the list can only grow. Import in automatic mode to add the new projects.")
	case facts.ScheduleSaved:
		return ImportPlan{}, rpc.Refuse(connect.CodeFailedPrecondition, "A schedule is saved against the current projects. Drop it on the Schedule tab first, or import in automatic mode to add new projects.")
	case facts.HasEvaluations:
		return ImportPlan{}, rpc.Refuse(connect.CodeFailedPrecondition, "Judges have scored the current projects. Import in automatic mode to add new projects, or drop evaluations from Resets first.")
	case facts.InventoryLocked && (typed == nil || jstext.Trim(*typed) != jstext.Trim(hackathonName)):
		return ImportPlan{}, rpc.Refuse(connect.CodeInvalidArgument, fmt.Sprintf("Room QR links are out, and replacing the projects signs every guest judge out. Type the hackathon name, %s, to confirm.", hackathonName))
	}
	return ImportPlan{Replace: true, RevokeAccess: facts.InventoryLocked}, nil
}

// FileTag is a short, non-reversible tag for the uploaded file, for the audit log.
func FileTag(csv string) string {
	sum := sha256.Sum256([]byte(csv))
	return hex.EncodeToString(sum[:])[:12]
}

// assertRoomsKeepProjects refuses a replacement that would orphan a room: every
// active room judging a plain challenge needs that challenge to still have projects
// afterwards, from the new file or from portal submissions.
func assertRoomsKeepProjects(ctx context.Context, db dbq.DBTX, hackathonID string, labels []string) error {
	q := dbq.New(db)
	rooms, err := q.IntakeActiveChallengeRooms(ctx, hackathonID)
	if err != nil || len(rooms) == 0 {
		return err
	}
	ids, err := q.IntakePortalChallengeIDs(ctx, hackathonID)
	if err != nil {
		return err
	}
	keys := make(map[string]bool, len(labels))
	for _, label := range labels {
		keys[labelKey(label)] = true
	}
	for _, room := range rooms {
		if !slices.Contains(ids, room.ChallengeID) && !keys[labelKey(room.Label)] {
			return rpc.Refuse(connect.CodeFailedPrecondition, fmt.Sprintf("%s judges %s, which this file does not have. Point the room at another challenge or archive it, then import again.", room.Name, room.Label))
		}
	}
	return nil
}

type newMember struct {
	name, email string
	userID      *string
}

type newEntry struct {
	source           string
	sourceProjectID  *string
	submissionURL    *string
	title            string
	description      string
	demoLinks        []string
	videoURL         *string
	technologies     []string
	universities     []string
	prizeCategories  []string
	participantCount int
	projectCreatedAt *time.Time
	submittedAt      *time.Time
	members          []newMember
}

// insertEntries inserts entries with their members and opt-ins, then derives group
// and general memberships. Ids are made first so each table goes in with one COPY.
func insertEntries(ctx context.Context, tx pgx.Tx, hackathonID string, entries []newEntry, labels Labels) error {
	if len(entries) == 0 {
		return nil
	}
	ids, err := dbq.New(tx).IntakeNewIDs(ctx, int64(len(entries)))
	if err != nil {
		return err
	}

	_, err = tx.CopyFrom(ctx, pgx.Identifier{"judging_entry"},
		[]string{"id", "hackathon_id", "source", "source_project_id", "title", "submission_url", "description", "demo_links", "video_url", "technologies", "universities", "prize_categories", "participant_count", "project_created_at", "submitted_at"},
		pgx.CopyFromSlice(len(entries), func(i int) ([]any, error) {
			e := entries[i]
			return []any{ids[i], hackathonID, e.source, e.sourceProjectID, e.title, e.submissionURL, e.description, e.demoLinks, e.videoURL, e.technologies, e.universities, e.prizeCategories, e.participantCount, e.projectCreatedAt, e.submittedAt}, nil
		}))
	if err != nil {
		return err
	}

	var members, optIns [][]any
	for i, e := range entries {
		for order, m := range e.members {
			members = append(members, []any{ids[i], hackathonID, m.name, m.email, m.userID, order})
		}
		seen := map[string]bool{}
		for _, label := range e.prizeCategories {
			if id := labels.ID(label); id != "" && !seen[id] {
				seen[id] = true
				optIns = append(optIns, []any{ids[i], id, hackathonID, true})
			}
		}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"judging_entry_member"},
		[]string{"entry_id", "hackathon_id", "name", "email", "user_id", "display_order"}, pgx.CopyFromRows(members)); err != nil {
		return err
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"judging_entry_challenge"},
		[]string{"entry_id", "challenge_id", "hackathon_id", "is_opt_in"}, pgx.CopyFromRows(optIns)); err != nil {
		return err
	}
	return RebuildDerivedMemberships(ctx, tx, hackathonID, ids)
}

func fromDevpost(p Project) newEntry {
	members := make([]newMember, len(p.Members))
	for i, m := range p.Members {
		members[i] = newMember{name: m.Name, email: m.Email}
	}
	return newEntry{
		source: "devpost", submissionURL: &p.SubmissionURL, title: p.Title, description: p.Description,
		demoLinks: p.DemoLinks, videoURL: p.VideoURL, technologies: p.Technologies, universities: p.Universities,
		prizeCategories: p.PrizeCategories, participantCount: p.ParticipantCount,
		projectCreatedAt: p.ProjectCreatedAt, submittedAt: p.SubmittedAt, members: members,
	}
}

// ImportInput is a Devpost import. Confirmation is the typed hackathon name, nil
// when the organiser typed nothing.
type ImportInput struct {
	HackathonID  string
	CSV          string
	Mode         string
	Confirmation *string
	UserID       string
}

// ImportResult is what an import did.
type ImportResult struct {
	// Mode is "replace" when the Devpost projects were swapped out, "add" when the
	// import only added.
	Mode            string
	Imported        int
	Skipped         int
	Removed         int
	NewChallenges   int
	LinksRevoked    int
	GuestsSignedOut int
	CollapsedRows   int
	Drafts          int
	Rejected        []Rejection
	FileTag         string
	Bytes           int
}

// toFixed1 is n.toFixed(1), which rounds a tie up where Go rounds it to even.
func toFixed1(n float64) string { return fmt.Sprintf("%.1f", math.Floor(n*10+0.5)/10) }

// ImportDevpost applies a Devpost submissions export in one transaction. The file is
// read before the transaction starts, so a bad file never takes the lock.
func ImportDevpost(ctx context.Context, db judging.DB, in ImportInput, now time.Time) (ImportResult, error) {
	now = jstime.Millis(now)
	bytes := len(in.CSV)
	if bytes > DevpostMaxBytes {
		return ImportResult{}, rpc.Refuse(connect.CodeResourceExhausted, fmt.Sprintf("That file is %s MB; the limit is 10 MB. Upload the submissions export on its own, not a combined workbook.", toFixed1(float64(bytes)/1024/1024)))
	}

	parsed, err := ReadDevpostExport(in.CSV)
	if fileErr := new(FileError); errors.As(err, &fileErr) {
		return ImportResult{}, rpc.Refuse(connect.CodeInvalidArgument, fileErr.Message)
	} else if err != nil {
		return ImportResult{}, err
	}

	var result ImportResult
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		edition, err := LockEdition(ctx, tx, in.HackathonID)
		if err != nil {
			return err
		}
		lock, err := ReadSetupLock(ctx, tx, in.HackathonID)
		if err != nil {
			return err
		}
		plan, err := PlanImport(in.Mode, ImportFacts{
			InventoryLocked: edition.Config.InventoryLockedAt != nil, ClaimsStarted: edition.Config.ClaimsStartedAt != nil,
			HasEvaluations: lock.HasEvaluations, ScheduleSaved: lock.ScheduleSaved,
		}, in.Confirmation, edition.Hackathon.Name)
		if err != nil {
			return err
		}

		if _, err := InitializeGroups(ctx, tx, in.HackathonID, &edition.Config, now); err != nil {
			return err
		}

		q := dbq.New(tx)
		var removed int64
		var revoked judging.RevokedAccess
		var marks []dbq.IntakeDevpostMarksRow
		if plan.Replace {
			if err := assertRoomsKeepProjects(ctx, tx, in.HackathonID, parsed.Labels); err != nil {
				return err
			}
			if plan.RevokeAccess {
				if revoked, err = judging.RevokeRoomAccess(ctx, tx, in.HackathonID, nil, &in.UserID, now); err != nil {
					return err
				}
			}
			// Removals and prize pulls outlive the rows they are on.
			if marks, err = q.IntakeDevpostMarks(ctx, in.HackathonID); err != nil {
				return err
			}
			// Hard delete: nothing scored or claimed them (PlanImport made sure),
			// and their submission URLs must be free for the new rows.
			if removed, err = q.IntakeDevpostEntriesDelete(ctx, in.HackathonID); err != nil {
				return err
			}
		}

		known, err := q.IntakeKnownSubmissionURLs(ctx, in.HackathonID)
		if err != nil {
			return err
		}
		knownURLs := make(map[string]bool, len(known))
		for _, url := range known {
			knownURLs[*url] = true
		}
		var fresh []newEntry
		var freshLabels []string
		for _, p := range parsed.Projects {
			if !knownURLs[p.SubmissionURL] {
				fresh = append(fresh, fromDevpost(p))
				freshLabels = append(freshLabels, p.PrizeCategories...)
			}
		}
		// Only for projects being added: a skipped row under a renamed challenge
		// would bring the old label back, empty.
		labels, err := ResolveLabels(ctx, tx, in.HackathonID, freshLabels)
		if err != nil {
			return err
		}
		if err := insertEntries(ctx, tx, in.HackathonID, fresh, labels); err != nil {
			return err
		}
		for _, m := range marks {
			if err := q.IntakeDevpostMarkRestore(ctx, dbq.IntakeDevpostMarkRestoreParams{
				DeletedAt: m.DeletedAt, DeletedByID: m.DeletedByID, PrizeIneligibleAt: m.PrizeIneligibleAt,
				PrizeIneligibleByID: m.PrizeIneligibleByID, HackathonID: in.HackathonID, SubmissionUrl: *m.SubmissionUrl,
			}); err != nil {
				return err
			}
		}

		result = ImportResult{
			Mode: "add", Imported: len(fresh), Skipped: len(parsed.Projects) - len(fresh), Removed: int(removed),
			NewChallenges: labels.Created, LinksRevoked: revoked.Links, GuestsSignedOut: revoked.Sessions,
		}
		if plan.Replace {
			result.Mode = "replace"
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	result.CollapsedRows, result.Drafts, result.Rejected = parsed.CollapsedRows, parsed.Drafts, parsed.Rejected
	result.FileTag, result.Bytes = FileTag(in.CSV), bytes
	return result, nil
}

// Portal tracks are free text from a fixed list, and "NONE" means none.
const (
	noTrack      = "none"
	createXLabel = "CreateX"
)

// PortalProject is the part of a portal submission that names its challenges.
type PortalProject struct {
	Tracks, Challenges []string
	IsCreateX          *bool
}

// PortalLabels are the challenge labels a portal submission opted into.
func PortalLabels(p PortalProject) []string {
	raw := slices.Concat(p.Tracks, p.Challenges)
	if p.IsCreateX != nil && *p.IsCreateX {
		raw = append(raw, createXLabel)
	}
	var out []string
	seen := map[string]bool{}
	for _, value := range raw {
		label := judging.NormalizeLabel(value)
		if label == "" || lower(label) == noTrack {
			continue
		}
		if key := labelKey(label); !seen[key] {
			seen[key] = true
			out = append(out, label)
		}
	}
	sortLocale(out)
	return out
}

// PromoteResult is what promoting portal submissions did.
type PromoteResult struct {
	Promoted, AlreadyPromoted, UnlinkedMembers, NewChallenges int
}

// person is a hackathon participant with their account.
type person = dbq.IntakeTeamPeopleRow

// PromoteSubmissions copies portal submissions into judging. Safe to run again as
// late ones land: a project already promoted is skipped, including one an organiser
// removed, which stays removed. Members are the team's participants (or the solo
// submitter) and come linked to their accounts, so nobody has to claim.
func PromoteSubmissions(ctx context.Context, db judging.DB, hackathonID string, now time.Time) (PromoteResult, error) {
	now = jstime.Millis(now)
	var result PromoteResult
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		edition, err := LockEdition(ctx, tx, hackathonID)
		if err != nil {
			return err
		}
		if _, err := InitializeGroups(ctx, tx, hackathonID, &edition.Config, now); err != nil {
			return err
		}

		q := dbq.New(tx)
		submitted, err := q.IntakePromotableProjects(ctx, hackathonID)
		if err != nil {
			return err
		}
		promotedIDs, err := q.IntakePromotedProjectIDs(ctx, hackathonID)
		if err != nil {
			return err
		}
		promoted := make(map[string]bool, len(promotedIDs))
		for _, id := range promotedIDs {
			promoted[*id] = true
		}
		var pending []dbq.IntakePromotableProjectsRow
		for _, p := range submitted {
			if !promoted[p.ID] {
				pending = append(pending, p)
			}
		}
		if len(pending) == 0 {
			result = PromoteResult{AlreadyPromoted: len(submitted)}
			return nil
		}

		var teamIDs, submitterIDs []string
		for _, p := range pending {
			if p.TeamID != nil && !slices.Contains(teamIDs, *p.TeamID) {
				teamIDs = append(teamIDs, *p.TeamID)
			}
			if p.SubmittedByID != nil && !slices.Contains(submitterIDs, *p.SubmittedByID) {
				submitterIDs = append(submitterIDs, *p.SubmittedByID)
			}
		}
		people, err := q.IntakeTeamPeople(ctx, dbq.IntakeTeamPeopleParams{HackathonID: hackathonID, TeamIds: teamIDs, ParticipantIds: submitterIDs})
		if err != nil {
			return err
		}

		// One project per person per edition. Someone already on an entry (a
		// Devpost project they claimed, say) is still listed here, unlinked.
		linkedIDs, err := q.IntakeLinkedUserIDs(ctx, hackathonID)
		if err != nil {
			return err
		}
		linked := make(map[string]bool, len(linkedIDs))
		for _, id := range linkedIDs {
			linked[*id] = true
		}

		unlinked := 0
		entries := make([]newEntry, len(pending))
		for i, project := range pending {
			var roster []person
			if project.TeamID != nil {
				roster = slices.DeleteFunc(slices.Clone(people), func(p person) bool { return p.TeamID == nil || *p.TeamID != *project.TeamID })
			}
			if len(roster) == 0 {
				roster = slices.DeleteFunc(slices.Clone(people), func(p person) bool { return project.SubmittedByID == nil || p.ID != *project.SubmittedByID })
			}
			// The submitter first, then the rest of the team by name.
			slices.SortStableFunc(roster, func(a, b person) int {
				isSubmitter := func(p person) int {
					if project.SubmittedByID != nil && p.ID == *project.SubmittedByID {
						return 1
					}
					return 0
				}
				return cmp.Or(
					cmp.Compare(isSubmitter(b), isSubmitter(a)),
					jstext.LocaleCompare(ptr.Deref(a.LastName), ptr.Deref(b.LastName)),
					cmp.Compare(a.ID, b.ID),
				)
			})

			members := make([]newMember, len(roster))
			for k, p := range roster {
				free := !linked[p.UserID]
				if free {
					linked[p.UserID] = true
				} else {
					unlinked++
				}
				members[k] = newMember{name: personName(p), email: lower(p.Email)}
				if free {
					members[k].userID = &p.UserID
				}
			}

			var demoLinks []string
			for _, raw := range []*string{project.DemoUrl, project.GithubUrl, project.Slides} {
				if raw == nil || *raw == "" {
					continue
				}
				if url, ok := HTTPURL(*raw); ok && !slices.Contains(demoLinks, url) {
					demoLinks = append(demoLinks, url)
				}
			}
			var video *string
			if project.VideoUrl != nil && *project.VideoUrl != "" {
				if url, ok := HTTPURL(*project.VideoUrl); ok {
					video = &url
				}
			}
			var universities []string
			for _, p := range roster {
				if school := jstext.Trim(ptr.Deref(p.School)); school != "" && !slices.Contains(universities, school) {
					universities = append(universities, school)
				}
			}

			entries[i] = newEntry{
				source: "portal", sourceProjectID: &project.ID, title: project.Name, description: project.Description,
				demoLinks: nonNil(demoLinks), videoURL: video, technologies: nonNil(project.Technologies),
				universities:     nonNil(universities),
				prizeCategories:  nonNil(PortalLabels(PortalProject{Tracks: project.Tracks, Challenges: project.Challenges, IsCreateX: project.IsCreateX})),
				participantCount: max(1, len(members)),
				projectCreatedAt: new(jstime.Millis(project.CreatedAt)), submittedAt: millis(project.SubmittedAt),
				members: members,
			}
		}

		var allLabels []string
		for _, e := range entries {
			allLabels = append(allLabels, e.prizeCategories...)
		}
		labels, err := ResolveLabels(ctx, tx, hackathonID, allLabels)
		if err != nil {
			return err
		}
		if err := insertEntries(ctx, tx, hackathonID, entries, labels); err != nil {
			return err
		}
		result = PromoteResult{Promoted: len(entries), AlreadyPromoted: len(submitted) - len(pending), UnlinkedMembers: unlinked, NewChallenges: labels.Created}
		return nil
	})
	return result, err
}

// personName is the name a team member is listed under: their first and last name,
// else the account's name, else the address.
func personName(p person) string {
	var parts []string
	for _, part := range []*string{p.FirstName, p.LastName} {
		if part != nil && jstext.Trim(*part) != "" {
			parts = append(parts, jstext.Trim(*part))
		}
	}
	if name := strings.Join(parts, " "); name != "" {
		return name
	}
	if name := jstext.Trim(ptr.Deref(p.AccountName)); name != "" {
		return name
	}
	return p.Email
}

// millis is t cut to whole milliseconds, nil staying nil.
func millis(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	return new(jstime.Millis(*t))
}
