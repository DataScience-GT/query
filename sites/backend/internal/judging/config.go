package judging

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// AssertHackathonExists is the edition, or a NotFound an organiser can act on. It
// returns the columns judging needs: the name (typed to confirm a reset) and the
// dates (claim links expire when the event ends).
func AssertHackathonExists(ctx context.Context, db dbq.DBTX, hackathonID string) (dbq.JudgingHackathonByIDRow, error) {
	h, err := dbq.New(db).JudgingHackathonByID(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, rpc.Refuse(connect.CodeNotFound, "That hackathon does not exist. Pick an edition from the judging page and try again.")
	}
	return h, err
}

// EnsureConfig is the edition's judging config, created in its default state
// (draft, nothing locked) the first time anything asks. The row exists from then
// on, so the common call is one read. Safe under concurrency: on a miss a second
// caller's insert is a no-op and it reads the row the first one wrote. An edition
// that does not exist fails the insert's foreign key, as it did in TypeScript.
func EnsureConfig(ctx context.Context, db dbq.DBTX, hackathonID string) (dbq.JudgingConfig, error) {
	q := dbq.New(db)
	config, err := q.JudgingConfigByHackathon(ctx, hackathonID)
	if !errors.Is(err, pgx.ErrNoRows) {
		return config, err
	}
	config, err = q.JudgingConfigInsert(ctx, hackathonID)
	if !errors.Is(err, pgx.ErrNoRows) {
		return config, err
	}
	config, err = q.JudgingConfigByHackathon(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return config, rpc.Refuse(connect.CodeNotFound, "That hackathon does not exist.")
	}
	return config, err
}

// LockInventory locks the project inventory: from now on a Devpost import only
// adds, and replacing it needs typed confirmation. Set by the first room link or
// the first claim; later calls keep the first lock's time and author. A nil userID
// is a lock no person made. It returns the config as it stands after the call.
func LockInventory(ctx context.Context, db dbq.DBTX, hackathonID string, userID *string, now time.Time) (dbq.JudgingConfig, error) {
	config, err := EnsureConfig(ctx, db, hackathonID)
	if err != nil || config.InventoryLockedAt != nil {
		return config, err
	}
	locked, err := dbq.New(db).JudgingConfigLockInventory(ctx, dbq.JudgingConfigLockInventoryParams{
		Now: now, UserID: userID, HackathonID: hackathonID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Someone else locked it between the read and the update.
		return EnsureConfig(ctx, db, hackathonID)
	}
	return locked, err
}
