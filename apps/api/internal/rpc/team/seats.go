package team

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

// A rejected registration gives up its team seat, in the transaction that rejects
// it. The caller locks the teams first (TeamLockOfParticipants or
// TeamLockOfEmail), because every other team write takes the team row before a
// participant's and the reverse order could deadlock.

// ReleaseRejected takes the rejected among the participants off their teams and
// returns the editions whose rosters changed. A team is left as it is once its
// roster is locked or its project has been handed in. The captaincy passes to
// whoever registered first of those left. A team left empty is deleted, unless it
// has a draft project: then it is closed and kept.
func ReleaseRejected(ctx context.Context, q *dbq.Queries, participantIDs []string, now time.Time) ([]string, error) {
	seats, err := q.TeamRejectedSeats(ctx, participantIDs)
	if err != nil {
		return nil, err
	}
	var changed []string
	// Sorted by team, so each run of rows is one team.
	for len(seats) > 0 {
		n := 1
		for n < len(seats) && *seats[n].TeamID == *seats[0].TeamID {
			n++
		}
		released, err := releaseFromTeam(ctx, q, seats[:n], now)
		if err != nil {
			return nil, err
		}
		if released {
			changed = append(changed, seats[0].HackathonID)
		}
		seats = seats[n:]
	}
	slices.Sort(changed)
	return slices.Compact(changed), nil
}

// releaseFromTeam is ReleaseRejected for the seats of one team.
func releaseFromTeam(ctx context.Context, q *dbq.Queries, seats []dbq.TeamRejectedSeatsRow, now time.Time) (bool, error) {
	hackathonID, teamID := seats[0].HackathonID, *seats[0].TeamID
	team, err := q.TeamLock(ctx, dbq.TeamLockParams{ID: teamID, HackathonID: hackathonID})
	if err != nil {
		return false, err
	}
	h, err := q.TeamHackathon(ctx, hackathonID)
	if err != nil {
		return false, err
	}
	if !newTeamWindow(baseTime(h), now).canLeave {
		return false, nil
	}
	project, err := q.TeamProject(ctx, dbq.TeamProjectParams{HackathonID: hackathonID, TeamID: teamID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	hasProject := err == nil
	if hasProject && project.Status != "draft" {
		return false, nil
	}
	captainLeft := false
	for _, seat := range seats {
		if err := q.TeamGiveUpSeat(ctx, dbq.TeamGiveUpSeatParams{ID: seat.ID, TeamID: teamID}); err != nil {
			return false, err
		}
		captainLeft = captainLeft || seat.UserID == team.CaptainID
	}
	next, err := q.TeamNextCaptain(ctx, teamID)
	switch {
	case errors.Is(err, pgx.ErrNoRows) && hasProject:
		// Deleting the team would delete the draft with it. Closed, so nobody
		// joins a team that has no captain.
		return true, q.TeamSetOpen(ctx, dbq.TeamSetOpenParams{ID: teamID, IsOpen: false, Now: now})
	case errors.Is(err, pgx.ErrNoRows):
		return true, deleteTeam(ctx, q, team)
	case err != nil:
		return false, err
	case captainLeft:
		return true, q.TeamSetCaptain(ctx, dbq.TeamSetCaptainParams{ID: teamID, CaptainID: next, Now: now})
	}
	return true, nil
}

// EvictRosters drops what LeaveTeam drops, for the editions ReleaseRejected
// changed.
func EvictRosters(c *cache.Cache, hackathonIDs []string) {
	for _, id := range hackathonIDs {
		c.Delete("hackathon:" + id + ":participants")
		c.Delete(teamsKey(id))
	}
	if len(hackathonIDs) > 0 {
		c.DeletePattern("hackathon:registrations:*")
	}
}
