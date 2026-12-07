package membership

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
)

// CurrentHackathonID is the hackathon a membership belongs to when nobody names
// one: the edition actually running, and only if nothing is running the newest by
// start date. Ordering by start date alone hands every membership to next year's
// draft the day staff create it. An edition that is a draft or only announced is
// never current: an announcement is a marketing act, and memberships, check-in and
// the portal gates stay on the edition people belong to until registration opens.
// "" means there is none.
func CurrentHackathonID(ctx context.Context, q *dbq.Queries, now time.Time) (string, error) {
	id, err := q.CurrentHackathonID(ctx, jstime.Millis(now))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}
