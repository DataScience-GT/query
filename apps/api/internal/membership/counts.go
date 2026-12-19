package membership

import (
	"context"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
)

// Counts for numbers that used to be stored counters. Each takes the ids a list
// is about to return and answers with one grouped query, never one query per row,
// and an empty id list does not query at all. A parent with no child rows has no
// entry, so a lookup reads 0.
//
// The counters (an event's check-ins, a team's members, a hackathon's
// participants) drifted whenever a foreign key cascade removed rows without
// touching them. The rows cannot drift from themselves.

// CheckInCounts is the check-ins of each event.
func CheckInCounts(ctx context.Context, db dbq.DBTX, eventIDs []string) (map[string]int32, error) {
	if len(eventIDs) == 0 {
		return map[string]int32{}, nil
	}
	rows, err := dbq.New(db).CheckInCounts(ctx, eventIDs)
	return tally(rows, err, func(r dbq.CheckInCountsRow) (string, int32) { return r.ID, r.N })
}

// TeamMemberCounts is the members of each team.
func TeamMemberCounts(ctx context.Context, db dbq.DBTX, teamIDs []string) (map[string]int32, error) {
	if len(teamIDs) == 0 {
		return map[string]int32{}, nil
	}
	rows, err := dbq.New(db).TeamMemberCounts(ctx, teamIDs)
	return tally(rows, err, func(r dbq.TeamMemberCountsRow) (string, int32) { return ptr.Deref(r.ID), r.N })
}

// TeamMemberCountsForUser is the members of every team one user sits on, without
// needing those team ids first.
func TeamMemberCountsForUser(ctx context.Context, db dbq.DBTX, userID string) (map[string]int32, error) {
	rows, err := dbq.New(db).TeamMemberCountsForUser(ctx, userID)
	return tally(rows, err, func(r dbq.TeamMemberCountsForUserRow) (string, int32) { return ptr.Deref(r.ID), r.N })
}

// SeatedCounts is the seats each hackathon has taken. A seat belongs to somebody
// accepted: SEATED_STATUSES in routers/hackathon/admin/seats.ts, which this
// agrees with.
func SeatedCounts(ctx context.Context, db dbq.DBTX, hackathonIDs []string) (map[string]int32, error) {
	if len(hackathonIDs) == 0 {
		return map[string]int32{}, nil
	}
	rows, err := dbq.New(db).SeatedCounts(ctx, hackathonIDs)
	return tally(rows, err, func(r dbq.SeatedCountsRow) (string, int32) { return r.ID, r.N })
}

func tally[R any](rows []R, err error, pair func(R) (string, int32)) (map[string]int32, error) {
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int32, len(rows))
	for _, r := range rows {
		id, n := pair(r)
		counts[id] = n
	}
	return counts, nil
}
