// Package checkin is who is on the floor at a hackathon and what staff can do
// about it: the flags the check-in rules leave behind, the by-name list of judges
// and volunteers, and checking judges and volunteers in at the registration desk.
// It ports the TypeScript services check-in-flags.ts, staff-check-in.ts,
// volunteer-check-in.ts and judging/check-in.ts, and the hackathonScanner gate of
// middleware/procedures.ts.
//
// Errors a caller may read come from rpc.Refuse with the code the tRPC error had.
package checkin

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
)

// Check-in rule breaks, as organisers and judges meet them. RecordEventAttendance
// refuses an overlapping or too-soon check-in and the refusal rolls its
// transaction back, so the attempt is written here, on the pool, afterwards. A
// flag belongs to a person; judging shows it on the team they are on, found when
// it is read (see EntriesForFlags) because people change teams and projects are
// promoted late. Hackers never read any of this, and nothing here may reach a
// cached or public payload.

// FlagView is one refused attempt, as organisers read it. Judges get only an entry id.
type FlagView struct {
	ID, ParticipantName string
	Rule                string
	// EventName is the event they tried to enter, or "A deleted event" once it is gone.
	EventName string
	// ConflictEventName is the event they were already in, worded the same way if deleted.
	ConflictEventName string
	Method            string
	Attempts          int32
	CreatedAt         time.Time
	LastAttemptAt     time.Time
	// Dismissed says an organiser reviewed it and cleared it.
	Dismissed bool
}

const deletedEvent = "A deleted event"

// RecordFlag stores a refused attempt. The same person trying the same pair of
// events again adds to the attempts instead of a second row; a dismissal stays as
// it is, so a cleared flag does not reopen itself but still shows the retry count.
func RecordFlag(ctx context.Context, d dbq.DBTX, hackathonID string, rb *points.RuleBreak) error {
	row := dbq.InsertCheckInFlagParams{
		HackathonID: hackathonID, ParticipantID: rb.ParticipantID, EventID: &rb.EventID, ConflictEventID: &rb.ConflictEventID,
		Rule: rb.Rule, Method: rb.Method, At: rb.At,
	}
	if rb.ActorID != "" {
		row.AttemptedByID = &rb.ActorID
	}
	return dbq.New(d).InsertCheckInFlag(ctx, row)
}

// FlaggingRuleBreaks runs an attendance write and, if the check-in rules refuse
// it, records the attempt before returning the refusal. d has to be the pool and
// not the transaction the refusal rolled back: a row written inside it would go
// with it. Writing the flag is best effort. The person at the door must see the
// same refusal whether or not the flag landed, so a failure here is logged and the
// original error still goes out.
func FlaggingRuleBreaks(ctx context.Context, d dbq.DBTX, hackathonID string, run func() error) error {
	err := run()
	if rb, ok := errors.AsType[*points.RuleBreak](err); ok {
		// The refusal is already decided, and a person closing the tab must not lose the flag.
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flagTimeout)
		defer cancel()
		if ferr := RecordFlag(wctx, d, hackathonID, rb); ferr != nil {
			slog.ErrorContext(ctx, "check-in flags: failed to record a rule break", "err", ferr)
		}
	}
	return err
}

const flagTimeout = 5 * time.Second

// FlagTarget is what finding a flag's entries needs from the flag and its participant.
type FlagTarget struct {
	ID, ParticipantID, UserID string
	TeamID                    *string
}

// PortalEntryLink is a portal entry and the project it was promoted from.
type PortalEntryLink struct {
	EntryID               string
	TeamID, SubmittedByID *string
}

// MemberEntryLink is a person on an entry, claimed or not.
type MemberEntryLink struct {
	EntryID string
	UserID  *string
}

func pushTo(m map[string][]string, key, value string) { m[key] = append(m[key], value) }

// EntriesForFlags is the entries each flag belongs to, by flag id. A participant
// is on an entry when it is a portal project filed by their team, or by them alone
// when it has no team, or when they are one of its members (which covers Devpost
// entries and claimed teammates). Reaching the same entry by more than one route
// counts once. A flag on nobody's entry maps to an empty set. Pure, so the
// matching is testable without a database.
func EntriesForFlags(flags []FlagTarget, portal []PortalEntryLink, members []MemberEntryLink) map[string]map[string]bool {
	byTeam, bySoloSubmitter, byUser := map[string][]string{}, map[string][]string{}, map[string][]string{}
	for _, link := range portal {
		switch {
		case link.TeamID != nil:
			pushTo(byTeam, *link.TeamID, link.EntryID)
		case link.SubmittedByID != nil:
			pushTo(bySoloSubmitter, *link.SubmittedByID, link.EntryID)
		}
	}
	for _, link := range members {
		if link.UserID != nil {
			pushTo(byUser, *link.UserID, link.EntryID)
		}
	}

	result := make(map[string]map[string]bool, len(flags))
	for _, flag := range flags {
		entries := map[string]bool{}
		sources := [][]string{bySoloSubmitter[flag.ParticipantID], byUser[flag.UserID]}
		if flag.TeamID != nil {
			sources = append(sources, byTeam[*flag.TeamID])
		}
		for _, ids := range sources {
			for _, id := range ids {
				entries[id] = true
			}
		}
		result[flag.ID] = entries
	}
	return result
}

// entriesFor resolves flags to live entries of the edition in one read.
func entriesFor(ctx context.Context, q *dbq.Queries, hackathonID string, flags []FlagTarget) (map[string]map[string]bool, error) {
	if len(flags) == 0 {
		return map[string]map[string]bool{}, nil
	}
	teamIDs, participantIDs, userIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, f := range flags {
		if f.TeamID != nil {
			teamIDs[*f.TeamID] = true
		}
		participantIDs[f.ParticipantID] = true
		userIDs[f.UserID] = true
	}

	rows, err := q.EntryLinksOf(ctx, dbq.EntryLinksOfParams{
		HackathonID: hackathonID, TeamIds: slices.Sorted(maps.Keys(teamIDs)),
		ParticipantIds: slices.Sorted(maps.Keys(participantIDs)), UserIds: slices.Sorted(maps.Keys(userIDs)),
	})
	if err != nil {
		return nil, err
	}
	var portal []PortalEntryLink
	var members []MemberEntryLink
	for _, r := range rows {
		if r.Kind == "portal" {
			portal = append(portal, PortalEntryLink{EntryID: r.EntryID, TeamID: r.TeamID, SubmittedByID: r.SubmittedByID})
		} else {
			members = append(members, MemberEntryLink{EntryID: r.EntryID, UserID: r.UserID})
		}
	}
	return EntriesForFlags(flags, portal, members), nil
}

// openFlagTargets are the open flags of an edition with just enough to find their entries.
func openFlagTargets(ctx context.Context, q *dbq.Queries, hackathonID string) ([]FlagTarget, error) {
	rows, err := q.OpenCheckInFlagTargets(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	targets := make([]FlagTarget, len(rows))
	for i, r := range rows {
		targets[i] = FlagTarget{ID: r.ID, ParticipantID: r.ParticipantID, UserID: r.UserID, TeamID: r.TeamID}
	}
	return targets, nil
}

// FlagsForEntries is every flag on the given entries, grouped by entry, for
// organisers: names and events included. Open flags come first, then the most
// recent attempt. An entry with no flags is not in the map. Never pass the result
// to a judge or put it in a cached payload.
func FlagsForEntries(ctx context.Context, d dbq.DBTX, hackathonID string, entryIDs []string) (map[string][]*FlagView, error) {
	if len(entryIDs) == 0 {
		return map[string][]*FlagView{}, nil
	}
	wanted := map[string]bool{}
	for _, id := range entryIDs {
		wanted[id] = true
	}
	return flagsFor(ctx, dbq.New(d), hackathonID, wanted)
}

// FlagsForAllEntries is FlagsForEntries for every live entry of the edition (the
// "Flagged" filter).
func FlagsForAllEntries(ctx context.Context, d dbq.DBTX, hackathonID string) (map[string][]*FlagView, error) {
	return flagsFor(ctx, dbq.New(d), hackathonID, nil)
}

// flagsFor is the flags of the edition on the wanted entries, or on every entry
// when wanted is nil.
func flagsFor(ctx context.Context, q *dbq.Queries, hackathonID string, wanted map[string]bool) (map[string][]*FlagView, error) {
	result := map[string][]*FlagView{}
	rows, err := q.CheckInFlagsOfHackathon(ctx, hackathonID)
	if err != nil || len(rows) == 0 {
		return result, err
	}

	targets := make([]FlagTarget, len(rows))
	for i, r := range rows {
		targets[i] = FlagTarget{ID: r.ID, ParticipantID: r.ParticipantID, UserID: r.UserID, TeamID: r.TeamID}
	}
	entriesByFlag, err := entriesFor(ctx, q, hackathonID, targets)
	if err != nil {
		return nil, err
	}

	type placed struct {
		view    *FlagView
		entries []string
	}
	var views []placed
	for _, r := range rows {
		var entries []string
		for id := range entriesByFlag[r.ID] {
			if wanted == nil || wanted[id] {
				entries = append(entries, id)
			}
		}
		if len(entries) == 0 {
			continue
		}
		views = append(views, placed{&FlagView{
			ID:                r.ID,
			ParticipantName:   points.FullName(points.PersonName(r.FirstName, r.LastName, r.AccountName), r.Email),
			Rule:              r.Rule,
			EventName:         cmp.Or(ptr.Deref(r.EventName), deletedEvent),
			ConflictEventName: cmp.Or(ptr.Deref(r.ConflictEventName), deletedEvent),
			Method:            r.Method,
			Attempts:          r.Attempts,
			CreatedAt:         r.CreatedAt,
			LastAttemptAt:     r.LastAttemptAt,
			Dismissed:         r.DismissedAt != nil,
		}, entries})
	}

	// One order for every entry: open before cleared, newest attempt first, and the
	// id last so equal timestamps never shuffle between polls.
	slices.SortFunc(views, func(a, b placed) int {
		return cmp.Or(
			cmp.Compare(boolInt(a.view.Dismissed), boolInt(b.view.Dismissed)),
			b.view.LastAttemptAt.Compare(a.view.LastAttemptAt),
			cmp.Compare(a.view.ID, b.view.ID),
		)
	})
	for _, v := range views {
		for _, entryID := range v.entries {
			result[entryID] = append(result[entryID], v.view)
		}
	}
	return result, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// FlaggedEntryIDs is which of the given entries carry at least one flag nobody has
// dismissed. Ids only, which is all a judge is told: that the team was flagged,
// not who or why.
func FlaggedEntryIDs(ctx context.Context, d dbq.DBTX, hackathonID string, entryIDs []string) (map[string]bool, error) {
	flagged := map[string]bool{}
	if len(entryIDs) == 0 {
		return flagged, nil
	}
	q := dbq.New(d)
	targets, err := openFlagTargets(ctx, q, hackathonID)
	if err != nil {
		return nil, err
	}
	entriesByFlag, err := entriesFor(ctx, q, hackathonID, targets)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, id := range entryIDs {
		wanted[id] = true
	}
	for _, entries := range entriesByFlag {
		for id := range entries {
			if wanted[id] {
				flagged[id] = true
			}
		}
	}
	return flagged, nil
}

// OpenFlagCount is the open flags in the edition that sit on a live entry, for the
// organiser header. A flag whose hacker is on no entry is left out: there is
// nowhere in judging to review it, and a count of things nobody can open is noise.
func OpenFlagCount(ctx context.Context, d dbq.DBTX, hackathonID string) (int, error) {
	q := dbq.New(d)
	targets, err := openFlagTargets(ctx, q, hackathonID)
	if err != nil {
		return 0, err
	}
	entriesByFlag, err := entriesFor(ctx, q, hackathonID, targets)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, entries := range entriesByFlag {
		if len(entries) > 0 {
			count++
		}
	}
	return count, nil
}
