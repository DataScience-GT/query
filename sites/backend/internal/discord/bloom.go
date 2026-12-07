package discord

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

// conn is a pool or a transaction. A transaction's Begin makes a savepoint, so
// code that opens its own transaction works inside the per-person lock.
type conn interface {
	dbq.DBTX
	Begin(context.Context) (pgx.Tx, error)
}

// PickBloom is the flower with the fewest members; ties are broken by random
// (0 up to, not including, 1).
func PickBloom(counts map[string]int, random func() float64) string {
	least, tied := -1, []string(nil)
	for _, b := range Blooms {
		switch n := counts[b.Key]; {
		case least == -1 || n < least:
			least, tied = n, []string{b.Key}
		case n == least:
			tied = append(tied, b.Key)
		}
	}
	return tied[min(len(tied)-1, int(random()*float64(len(tied))))]
}

// lockAndCount takes the hackathon row lock, so every assignment for one
// hackathon runs one at a time and reads the live per-flower counts. Two
// concurrent links cannot both read the same counts.
func lockAndCount(ctx context.Context, q *dbq.Queries, hackathonID string) (map[string]int, error) {
	if _, err := q.LockHackathon(ctx, hackathonID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	rows, err := q.BloomCounts(ctx, dbq.BloomCountsParams{HackathonID: hackathonID, Keys: bloomKeys()})
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, r := range rows {
		if r.FoodGroup != nil {
			counts[*r.FoodGroup] = int(r.Members)
		}
	}
	return counts, nil
}

// EnsureBloom is the participant's flower, assigning one first if they have none.
func EnsureBloom(ctx context.Context, c conn, hackathonID, participantID string) (string, error) {
	var key string
	err := pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		counts, err := lockAndCount(ctx, q, hackathonID)
		if err != nil {
			return err
		}
		held, err := q.ParticipantBloom(ctx, participantID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if BloomByKey(held) != nil {
			key = *held
			return nil
		}
		key = PickBloom(counts, rand.Float64)
		return q.SetParticipantBloom(ctx, dbq.SetParticipantBloomParams{ID: participantID, FoodGroup: &key})
	})
	return key, err
}

// AutoAssignBlooms gives every seated participant without a flower one, oldest
// registration first, which also catches anybody accepted before this ran. Call
// it after a change that can seat people has committed. It never fails: the
// acceptance has already happened, and the hub assigns lazily if this missed.
func AutoAssignBlooms(ctx context.Context, c conn, hackathonID string) {
	err := pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		counts, err := lockAndCount(ctx, q, hackathonID)
		if err != nil {
			return err
		}
		missing, err := q.ParticipantsMissingBloom(ctx, hackathonID)
		if err != nil {
			return err
		}
		byKey := map[string][]string{}
		for _, id := range missing {
			key := PickBloom(counts, rand.Float64)
			counts[key]++
			byKey[key] = append(byKey[key], id)
		}
		for key, ids := range byKey {
			if err := q.SetBloomForParticipants(ctx, dbq.SetBloomForParticipantsParams{FoodGroup: &key, Ids: ids}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "bloom auto-assign failed", "hackathon", hackathonID, "err", err)
	}
}
