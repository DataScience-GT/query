package intake

import (
	"context"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// The challenge tree an edition is judged in, and the rows that put projects into
// it. A project opts into challenges (from its Devpost prizes or portal tracks);
// membership of the challenge's group and of every general challenge follows from
// that and is rebuilt, never edited by hand.

// labelKey is how two labels are told apart: case and spacing do not count.
func labelKey(label string) string { return lower(judging.NormalizeLabel(label)) }

// Edition is an edition and its judging config as they stand under its lock.
type Edition struct {
	Hackathon dbq.JudgingHackathonByIDRow
	Config    dbq.JudgingConfig
}

// LockEdition serialises organiser writes for one edition: imports, resets, room
// and challenge changes all take this row lock before reading what they check.
// Call it first inside the transaction.
func LockEdition(ctx context.Context, db dbq.DBTX, hackathonID string) (Edition, error) {
	hackathon, err := judging.AssertHackathonExists(ctx, db, hackathonID)
	if err != nil {
		return Edition{}, err
	}
	if _, err := judging.EnsureConfig(ctx, db, hackathonID); err != nil {
		return Edition{}, err
	}
	config, err := dbq.New(db).JudgingConfigForUpdate(ctx, hackathonID)
	return Edition{Hackathon: hackathon, Config: config}, err
}

// SetupLock is what has happened that freezes the shape of judging.
type SetupLock struct{ ScheduleSaved, HasEvaluations bool }

// ReadSetupLock reads what freezes the edition's challenges and projects.
func ReadSetupLock(ctx context.Context, db dbq.DBTX, hackathonID string) (SetupLock, error) {
	row, err := dbq.New(db).IntakeSetupLock(ctx, hackathonID)
	return SetupLock{ScheduleSaved: row.ScheduleSaved, HasEvaluations: row.HasEvaluation || row.HasDraft}, err
}

// AssertStructureEditable refuses a change to the challenge tree (grouping, mode,
// general) once a schedule is saved or a judge has started scoring: both were
// built against the tree as it was.
func AssertStructureEditable(ctx context.Context, db dbq.DBTX, hackathonID string) error {
	lock, err := ReadSetupLock(ctx, db, hackathonID)
	if err != nil {
		return err
	}
	if lock.ScheduleSaved {
		return rpc.Refuse(connect.CodeFailedPrecondition, "A saved schedule was built on these challenges. Drop the schedule on the Schedule tab before regrouping them.")
	}
	if lock.HasEvaluations {
		return rpc.Refuse(connect.CodeFailedPrecondition, "Judges have started scoring these challenges, so their grouping is fixed. Rename them if you need to; drop evaluations from Resets to regroup.")
	}
	return nil
}

// ReadChallenges is the edition's challenges in display order.
func ReadChallenges(ctx context.Context, db dbq.DBTX, hackathonID string) ([]dbq.JudgingChallenge, error) {
	return dbq.New(db).IntakeChallenges(ctx, hackathonID)
}

// ---------------------------------------------------------------------------
// Pure rules

// groupForLabel is the group a newly seen label is filed under: the first top-level
// group whose import match appears in the label, ignoring case. challenges must
// already be in display order. It is nil when no group matches.
func groupForLabel(label string, challenges []dbq.JudgingChallenge) *dbq.JudgingChallenge {
	haystack := lower(label)
	for i, c := range challenges {
		if !c.IsGroup || c.ParentID != nil || c.ImportLabelMatch == nil {
			continue
		}
		match := jstext.Trim(*c.ImportLabelMatch)
		if match != "" && strings.Contains(haystack, lower(match)) {
			return &challenges[i]
		}
	}
	return nil
}

// newLabel is a label to insert, with the group it belongs under.
type newLabel struct {
	Label    string
	ParentID *string
}

// labelPlan is what to do with a list of labels.
type labelPlan struct {
	// Reuse maps a label key to the challenge it names already.
	Reuse map[string]string
	// Create is the labels to insert, each once.
	Create []newLabel
}

// planLabels matches labels to existing (non-group) challenges ignoring case and
// spacing, and plans the rest. Groups are never matched: a project opts into a
// prize, and group membership follows from it.
func planLabels(labels []string, challenges []dbq.JudgingChallenge) labelPlan {
	byKey := map[string]string{}
	for _, c := range challenges {
		if _, seen := byKey[labelKey(c.Label)]; !seen && !c.IsGroup {
			byKey[labelKey(c.Label)] = c.ID
		}
	}

	plan := labelPlan{Reuse: map[string]string{}}
	planned := map[string]bool{}
	for _, raw := range labels {
		label := judging.NormalizeLabel(raw)
		key := labelKey(label)
		if label == "" {
			continue
		}
		if id, ok := byKey[key]; ok {
			plan.Reuse[key] = id
		} else if !planned[key] {
			planned[key] = true
			var parent *string
			if group := groupForLabel(label, challenges); group != nil {
				parent = &group.ID
			}
			plan.Create = append(plan.Create, newLabel{Label: label, ParentID: parent})
		}
	}
	return plan
}

// Membership puts an entry in a challenge.
type Membership struct{ EntryID, ChallengeID string }

// DerivedMemberships are the rows that follow from opt-ins: each opted-in
// challenge's group, and every general challenge for every project. Rows that are
// already opt-ins are left out, since the opt-in row covers them.
func DerivedMemberships(optIns []Membership, entryIDs []string, challenges []dbq.JudgingChallenge) []Membership {
	byID := make(map[string]dbq.JudgingChallenge, len(challenges))
	for _, c := range challenges {
		byID[c.ID] = c
	}
	taken := make(map[Membership]bool, len(optIns))
	for _, m := range optIns {
		taken[m] = true
	}
	var out []Membership
	add := func(entryID, challengeID string) {
		m := Membership{entryID, challengeID}
		if !taken[m] {
			taken[m] = true
			out = append(out, m)
		}
	}

	for _, optIn := range optIns {
		if parent := byID[optIn.ChallengeID].ParentID; parent != nil {
			if _, ok := byID[*parent]; ok {
				add(optIn.EntryID, *parent)
			}
		}
	}
	for _, entryID := range entryIDs {
		for _, c := range challenges {
			if c.IsGeneral {
				add(entryID, c.ID)
			}
		}
	}
	return out
}

// Child is the challenge GroupingProblem asks about. ID is empty for one not made
// yet.
type Child struct {
	ID               string
	IsGroup, General bool
}

// GroupingProblem is why child cannot sit under parentID with that shape, or "" when
// it can. Groups hold plain challenges one level deep; a general challenge covers
// every project and so stays at the top.
func GroupingProblem(challenges []dbq.JudgingChallenge, child Child, parentID *string) string {
	if parentID == nil {
		return ""
	}
	if *parentID == child.ID {
		return "A challenge cannot sit inside itself."
	}
	i := slices.IndexFunc(challenges, func(c dbq.JudgingChallenge) bool { return c.ID == *parentID })
	if i < 0 {
		return "That group is not part of this hackathon."
	}
	parent := challenges[i]
	switch {
	case !parent.IsGroup:
		return "Only a group can hold challenges."
	case parent.ParentID != nil:
		return "Groups sit at the top level; pick a top-level group."
	case child.IsGroup:
		return "A group cannot sit inside another group."
	case child.General:
		return "A general challenge covers every project, so it stays at the top level."
	}
	return ""
}

// ---------------------------------------------------------------------------
// Database

// InitializeGroups creates the General and MLH Challenges groups, once per
// edition: a second call is a no-op even after an organiser deleted them. If a
// group already collects MLH labels, the starter one does not compete with it.
// config is the edition's config when the caller has it; nil reads it. It reports
// whether it created them.
func InitializeGroups(ctx context.Context, db dbq.DBTX, hackathonID string, config *dbq.JudgingConfig, now time.Time) (bool, error) {
	if config == nil {
		current, err := judging.EnsureConfig(ctx, db, hackathonID)
		if err != nil {
			return false, err
		}
		config = &current
	}
	if config.GroupsInitializedAt != nil {
		return false, nil
	}

	existing, err := ReadChallenges(ctx, db, hackathonID)
	if err != nil {
		return false, err
	}
	mlhTaken := slices.ContainsFunc(existing, func(c dbq.JudgingChallenge) bool {
		return c.IsGroup && c.ImportLabelMatch != nil && lower(jstext.Trim(*c.ImportLabelMatch)) == "mlh"
	})
	params := dbq.IntakeStarterGroupsInsertParams{HackathonID: hackathonID}
	if !mlhTaken {
		params.MlhMatch = new("MLH")
	}
	q := dbq.New(db)
	if err := q.IntakeStarterGroupsInsert(ctx, params); err != nil {
		return false, err
	}
	err = q.IntakeGroupsInitialized(ctx, dbq.IntakeGroupsInitializedParams{Now: now, HackathonID: hackathonID})
	return err == nil, err
}

// Labels is the challenge id for each label of an import, by label key.
type Labels struct {
	ids map[string]string
	// Created is how many challenges the import made.
	Created int
}

// ID is the challenge a label names, or "" when it names none.
func (l Labels) ID(label string) string { return l.ids[labelKey(label)] }

// ResolveLabels finds the challenge for each label, creating the ones not seen
// before.
func ResolveLabels(ctx context.Context, db dbq.DBTX, hackathonID string, labels []string) (Labels, error) {
	challenges, err := ReadChallenges(ctx, db, hackathonID)
	if err != nil {
		return Labels{}, err
	}
	plan := planLabels(labels, challenges)
	q := dbq.New(db)
	for _, c := range plan.Create {
		row, err := q.IntakeChallengeInsert(ctx, dbq.IntakeChallengeInsertParams{HackathonID: hackathonID, Label: c.Label, ParentID: c.ParentID})
		if err != nil {
			return Labels{}, err
		}
		plan.Reuse[labelKey(row.Label)] = row.ID
	}
	return Labels{ids: plan.Reuse, Created: len(plan.Create)}, nil
}

const derivedInsert = `
INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id, is_opt_in)
SELECT t.entry_id, t.challenge_id, $1::uuid, false
FROM unnest($2::uuid[], $3::uuid[]) AS t(entry_id, challenge_id)
ON CONFLICT DO NOTHING`

// RebuildDerivedMemberships recomputes the derived memberships (not opt-ins) for
// some entries, or for every entry of the edition when entryIDs is nil. Opt-in rows
// are never touched.
func RebuildDerivedMemberships(ctx context.Context, db dbq.DBTX, hackathonID string, entryIDs []string) error {
	if entryIDs != nil && len(entryIDs) == 0 {
		return nil
	}
	q := dbq.New(db)
	challenges, err := ReadChallenges(ctx, db, hackathonID)
	if err != nil {
		return err
	}
	if err := q.IntakeDerivedDelete(ctx, dbq.IntakeDerivedDeleteParams{HackathonID: hackathonID, EntryIds: entryIDs}); err != nil {
		return err
	}
	rows, err := q.IntakeOptIns(ctx, dbq.IntakeOptInsParams{HackathonID: hackathonID, EntryIds: entryIDs})
	if err != nil {
		return err
	}
	optIns := make([]Membership, len(rows))
	for i, row := range rows {
		optIns[i] = Membership{row.EntryID, row.ChallengeID}
	}
	if entryIDs == nil {
		if entryIDs, err = q.IntakeEntryIDs(ctx, hackathonID); err != nil {
			return err
		}
	}

	derived := DerivedMemberships(optIns, entryIDs, challenges)
	if len(derived) == 0 {
		return nil
	}
	entries, challengeIDs := make([]string, len(derived)), make([]string, len(derived))
	for i, m := range derived {
		entries[i], challengeIDs[i] = m.EntryID, m.ChallengeID
	}
	_, err = db.Exec(ctx, derivedInsert, hackathonID, entries, challengeIDs)
	return err
}
