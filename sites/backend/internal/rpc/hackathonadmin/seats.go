package hackathonadmin

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// assertSeats refuses an acceptance that would pass maxParticipants. Call it
// inside the transaction that writes the new statuses: it locks the hackathon row,
// so two organisers accepting at once are counted one after the other. People
// already seated are not counted twice. maxParticipants caps acceptances, not
// applications: applying is free, so an organiser can take more applications than
// seats and fill them in waves.
func assertSeats(ctx context.Context, q *dbq.Queries, hackathonID string, participantIDs []string) error {
	limit, err := q.SeatsLimitForUpdate(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if limit == nil || *limit == 0 || len(participantIDs) == 0 {
		return nil
	}
	taken, err := q.SeatsTaken(ctx, hackathonID)
	if err != nil {
		return err
	}
	adding, err := q.SeatsWanted(ctx, dbq.SeatsWantedParams{HackathonID: hackathonID, Ids: participantIDs})
	if err != nil {
		return err
	}
	if left := max(*limit-taken, 0); adding > left {
		plural := "s"
		if left == 1 {
			plural = ""
		}
		return rpc.Refuse(connect.CodeAlreadyExists, fmt.Sprintf("Only %d seat%s left of %d; this would accept %d. Raise the capacity or accept fewer.", left, plural, *limit, adding))
	}
	return nil
}

// seats says whether a status holds a seat, and so a flower and the hacker roles.
func seats(status string) bool { return status == "approved" || status == "checked_in" }

// EvictParticipantCaches evicts exactly the keys a participant status change
// moves, so one badge scan does not wipe every attendee's cached registrations or
// the venue-wide events list. Each affected user's own registration list goes too,
// or an acceptance lands in their inbox while their dashboard still says pending.
// The hackathon row goes as well: getById serves the public "spots taken" line,
// counted from the participant rows, from that cached row.
func EvictParticipantCaches(c *cache.Cache, hackathonID string, userIDs []string) {
	c.Delete("hackathon:" + hackathonID)
	c.Delete("hackathon:" + hackathonID + ":participants")
	c.Delete("hackathon:" + hackathonID + ":analytics")
	for _, id := range slices.Compact(slices.Sorted(slices.Values(userIDs))) {
		c.Delete("hackathon:registrations:" + id)
	}
}
