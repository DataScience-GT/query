// Package membership holds the membership rules: what joining does to a term,
// and who is in a semester's bootcamp. Both are free.
package membership

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
)

// DB is what a membership write runs on: a pool, or a transaction, which the
// write joins as a savepoint.
type DB interface {
	dbq.DBTX
	Begin(context.Context) (pgx.Tx, error)
}

// renewalWindow is how much of a running term may be left for a join to add a
// year to it.
const renewalWindow = 30 * 24 * time.Hour

var (
	// ErrEnded refuses a join of a membership staff ended.
	ErrEnded = errors.New("membership: ended by staff")
	// ErrNotActive refuses the bootcamp to somebody with no running membership.
	ErrNotActive = errors.New("membership: not active")
	// ErrHasEveryWeek refuses spring's bootcamp to somebody who added the fall
	// before it: they already have every week it would open.
	ErrHasEveryWeek = errors.New("membership: already has every week")
)

// Join gives the person a year of membership as of now and returns when their
// membership ends. With more than renewalWindow left it gives nothing, so a
// repeat cannot stack years; inside it the year starts where the running term
// ends. bootcamp also adds this semester's bootcamp, unless they hold the fall
// it replays.
//
// It runs in one transaction behind a lock on the member row, so two joins
// cannot both read the same end date and both extend from it.
func Join(ctx context.Context, db DB, userID string, bootcamp bool, now time.Time) (time.Time, error) {
	now = jstime.Millis(now)
	var end time.Time
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		m, err := q.MemberForUpdate(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			m, err = insertMember(ctx, q, userID, now)
		}
		if err != nil {
			return err
		}
		if !m.IsActive && m.MembershipEndDate != nil {
			return ErrEnded
		}
		if end, err = extend(ctx, q, m, now); err != nil || !bootcamp {
			return err
		}
		return addBootcamp(ctx, q, m, now)
	})
	if err != nil {
		return time.Time{}, err
	}
	return end, nil
}

// insertMember writes the member row and history of a first join, named after
// the account, and returns the row locked.
func insertMember(ctx context.Context, q *dbq.Queries, userID string, now time.Time) (dbq.Member, error) {
	user, err := q.UserEmailName(ctx, userID)
	if err != nil {
		return dbq.Member{}, err
	}
	first, last := SplitName(ptr.Deref(user.Name))
	end := now.AddDate(1, 0, 0)
	id, err := q.InsertMember(ctx, dbq.InsertMemberParams{
		UserID: userID, FirstName: first, LastName: last, MembershipStartDate: now, MembershipEndDate: &end,
	})
	if err == nil {
		err = q.InsertMembershipHistory(ctx, dbq.InsertMembershipHistoryParams{MemberID: id, Action: "joined", StartDate: now, EndDate: &end})
	}
	// No row from the insert means a concurrent first join committed first
	// (unique_member_per_user), and the read below finds that one.
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return dbq.Member{}, err
	}
	return q.MemberForUpdate(ctx, userID)
}

// extend gives the locked row the year a join at now earns it, if any, and
// returns when the membership ends. A row with no end date has never been a
// member.
func extend(ctx context.Context, q *dbq.Queries, m dbq.Member, now time.Time) (time.Time, error) {
	start, action := now, "joined"
	update := dbq.ExtendMemberParams{
		ID: m.ID, MembershipStartDate: now, RenewalCount: m.RenewalCount, MemberType: "new", UpdatedAt: now,
	}
	if m.MembershipEndDate != nil {
		held := jstime.Millis(*m.MembershipEndDate)
		if held.Sub(now) > renewalWindow {
			return held, nil
		}
		// A lapsed term restarts today, with no credit for the gap.
		if held.After(now) {
			start = held
		}
		action = "renewed"
		update.MembershipStartDate, update.RenewalCount, update.MemberType = m.MembershipStartDate, m.RenewalCount+1, "continuous"
	}
	end := start.AddDate(1, 0, 0)
	update.MembershipEndDate = &end
	if err := q.ExtendMember(ctx, update); err != nil {
		return time.Time{}, err
	}
	// The renewal overwrites the end date in place, so without this row the
	// previous term leaves no trace.
	return end, q.InsertMembershipHistory(ctx, dbq.InsertMembershipHistoryParams{MemberID: m.ID, Action: action, StartDate: start, EndDate: &end})
}

// SetBootcamp adds the bootcamp of the semester now falls in to the person's
// membership, or takes it off, and returns that semester. Adding it needs a
// running membership, and in spring is refused to somebody who added the fall
// before. Taking it off leaves an earlier semester alone. Repeating either
// writes nothing.
func SetBootcamp(ctx context.Context, db DB, userID string, enrolled bool, now time.Time) (string, error) {
	now = jstime.Millis(now)
	term := CurrentTerm(now)
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// No row reads as the zero member: not active, and in no bootcamp.
		m, err := q.MemberForUpdate(ctx, userID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if enrolled {
			if !m.IsActive || m.MembershipEndDate == nil || !jstime.Millis(*m.MembershipEndDate).After(now) {
				return ErrNotActive
			}
			if hasEveryWeek(m, term) {
				return ErrHasEveryWeek
			}
			return addBootcamp(ctx, q, m, now)
		}
		if m.BootcampTerm == nil || *m.BootcampTerm != term {
			return nil
		}
		return q.MemberClearBootcamp(ctx, dbq.MemberClearBootcampParams{ID: m.ID, UpdatedAt: now})
	})
	return term, err
}

// hasEveryWeek says whether m added the fall that term, a spring, replays.
func hasEveryWeek(m dbq.Member, term string) bool {
	fall := MaterialTerm(term)
	return fall != term && m.BootcampTerm != nil && *m.BootcampTerm == fall
}

// addBootcamp stamps this semester's bootcamp on a locked member row that does
// not have it yet. Spring over the fall it replays would only take away the
// weeks still closed, so that row is left as it is.
func addBootcamp(ctx context.Context, q *dbq.Queries, m dbq.Member, now time.Time) error {
	term := CurrentTerm(now)
	if (m.BootcampTerm != nil && *m.BootcampTerm == term) || hasEveryWeek(m, term) {
		return nil
	}
	return q.StampBootcamp(ctx, dbq.StampBootcampParams{ID: m.ID, BootcampTerm: &term, UpdatedAt: now})
}
