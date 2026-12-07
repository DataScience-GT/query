package intake

import (
	"context"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// The organiser's way back. Each reset takes the hackathon's name typed out, runs in
// one transaction, and says what it removed. Entries are deleted outright here,
// portal ones included: a removed (soft-deleted) portal entry reads as an organiser
// pulling the project when a team resubmits, and a reset is not that.

// lockConfirmedEdition locks the edition, then refuses unless the confirmation is its
// name.
func lockConfirmedEdition(ctx context.Context, tx pgx.Tx, hackathonID, confirmation string) (Edition, error) {
	edition, err := LockEdition(ctx, tx, hackathonID)
	if err != nil {
		return edition, err
	}
	if jstext.Trim(confirmation) != jstext.Trim(edition.Hackathon.Name) {
		return edition, rpc.Refuse(connect.CodeInvalidArgument, fmt.Sprintf("That is not the hackathon's name. Type %s exactly to confirm.", edition.Hackathon.Name))
	}
	return edition, nil
}

func refuse(message string) error { return rpc.Refuse(connect.CodeFailedPrecondition, message) }

// reset runs fn in a transaction on the confirmed, locked edition.
func reset(ctx context.Context, db judging.DB, hackathonID, confirmation string, fn func(tx pgx.Tx, edition Edition) error) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		edition, err := lockConfirmedEdition(ctx, tx, hackathonID, confirmation)
		if err != nil {
			return err
		}
		return fn(tx, edition)
	})
}

// DroppedEvaluations is what DropEvaluations removed.
type DroppedEvaluations struct{ Evaluations, Drafts, Placements int }

// DropEvaluations removes every evaluation, draft and computed placing. The schedule
// stays, and can be dropped again once nothing has been scored.
func DropEvaluations(ctx context.Context, db judging.DB, hackathonID, confirmation string) (out DroppedEvaluations, err error) {
	err = reset(ctx, db, hackathonID, confirmation, func(tx pgx.Tx, _ Edition) error {
		q := dbq.New(tx)
		drafts, err := q.IntakeDropEvaluationDrafts(ctx, hackathonID)
		if err != nil {
			return err
		}
		evaluations, err := q.IntakeDropEvaluations(ctx, hackathonID)
		if err != nil {
			return err
		}
		placements, err := q.IntakeDropPlacements(ctx, hackathonID)
		if err != nil {
			return err
		}
		out = DroppedEvaluations{Evaluations: int(evaluations), Drafts: int(drafts), Placements: int(placements)}
		return q.IntakeClearFirstResult(ctx, hackathonID)
	})
	return out, err
}

// ProjectsReset is what ResetProjects removed.
type ProjectsReset struct{ Entries, Challenges int }

// ResetProjects removes every project, from both sources, and the challenges they
// brought. The starter groups and any group an organiser made stay. The rooms, the
// schedule and the evaluations must be gone first, so nothing is removed by accident
// along the way.
func ResetProjects(ctx context.Context, db judging.DB, hackathonID, confirmation string, now time.Time) (out ProjectsReset, err error) {
	err = reset(ctx, db, hackathonID, confirmation, func(tx pgx.Tx, _ Edition) error {
		lock, err := ReadSetupLock(ctx, tx, hackathonID)
		if err != nil {
			return err
		}
		q := dbq.New(tx)
		hasRooms, err := q.IntakeHasRooms(ctx, hackathonID)
		if err != nil {
			return err
		}
		switch {
		case lock.ScheduleSaved:
			return refuse("Drop the saved schedule before resetting projects.")
		case lock.HasEvaluations:
			return refuse("Drop evaluations before resetting projects.")
		case hasRooms:
			return refuse("Drop rooms before resetting projects.")
		}

		entries, err := q.IntakeDropEntries(ctx, hackathonID)
		if err != nil {
			return err
		}
		challenges, err := q.IntakeDropPlainChallenges(ctx, hackathonID)
		if err != nil {
			return err
		}
		out = ProjectsReset{Entries: int(entries), Challenges: int(challenges)}
		return q.IntakeResetInventory(ctx, dbq.IntakeResetInventoryParams{Now: jstime.Millis(now), HackathonID: hackathonID})
	})
	return out, err
}

// DroppedRooms is what DropRooms removed.
type DroppedRooms struct{ Rooms, Announcements int }

// DropRooms removes every room and announcement. Buildings stay for the next set of
// rooms.
func DropRooms(ctx context.Context, db judging.DB, hackathonID, confirmation string) (out DroppedRooms, err error) {
	err = reset(ctx, db, hackathonID, confirmation, func(tx pgx.Tx, _ Edition) error {
		lock, err := ReadSetupLock(ctx, tx, hackathonID)
		if err != nil {
			return err
		}
		if lock.ScheduleSaved {
			return refuse("The saved schedule seats projects in these rooms. Drop it on the Schedule tab first.")
		}
		q := dbq.New(tx)
		announcements, err := q.IntakeDropAnnouncements(ctx, hackathonID)
		if err != nil {
			return err
		}
		rooms, err := q.IntakeDropRooms(ctx, hackathonID)
		out = DroppedRooms{Rooms: int(rooms), Announcements: int(announcements)}
		return err
	})
	return out, err
}

// SetupReset is what ResetSetup removed.
type SetupReset struct{ Groups, RubricItems int }

// ResetSetup puts the challenge tree and rubric back to how a new edition starts:
// groups deleted and re-seeded, every challenge at the top level and scheduled, no
// rubric. Projects and their opt-ins stay.
func ResetSetup(ctx context.Context, db judging.DB, hackathonID, confirmation string, now time.Time) (out SetupReset, err error) {
	now = jstime.Millis(now)
	err = reset(ctx, db, hackathonID, confirmation, func(tx pgx.Tx, edition Edition) error {
		lock, err := ReadSetupLock(ctx, tx, hackathonID)
		if err != nil {
			return err
		}
		q := dbq.New(tx)
		hasRooms, err := q.IntakeHasRooms(ctx, hackathonID)
		if err != nil {
			return err
		}
		switch {
		case lock.ScheduleSaved:
			return refuse("Drop the saved schedule before resetting setup.")
		case lock.HasEvaluations:
			return refuse("Drop evaluations before resetting setup.")
		case hasRooms:
			return refuse("Rooms are tied to these challenges. Drop rooms before resetting setup.")
		}

		if err := q.IntakeDerivedDelete(ctx, dbq.IntakeDerivedDeleteParams{HackathonID: hackathonID}); err != nil {
			return err
		}
		if err := q.IntakeFlattenChallenges(ctx, hackathonID); err != nil {
			return err
		}
		groups, err := q.IntakeDropGroups(ctx, hackathonID)
		if err != nil {
			return err
		}
		rubric, err := q.IntakeDropRubricItems(ctx, hackathonID)
		if err != nil {
			return err
		}

		edition.Config.GroupsInitializedAt = nil
		if _, err := InitializeGroups(ctx, tx, hackathonID, &edition.Config, now); err != nil {
			return err
		}
		out = SetupReset{Groups: int(groups), RubricItems: int(rubric)}
		return RebuildDerivedMemberships(ctx, tx, hackathonID, nil)
	})
	return out, err
}

// LaunchReset is what ResetLaunch removed.
type LaunchReset struct{ ClaimLinks, UnclaimedMembers int }

// ResetLaunch undoes what hackers were shown and what they claimed: the itinerary
// goes back to hidden, emergency mode off, Devpost claims and claim links cleared so
// claiming starts over. Portal projects were linked when promoted and stay linked.
func ResetLaunch(ctx context.Context, db judging.DB, hackathonID, confirmation string, now time.Time) (out LaunchReset, err error) {
	err = reset(ctx, db, hackathonID, confirmation, func(tx pgx.Tx, _ Edition) error {
		q := dbq.New(tx)
		links, err := q.IntakeDropClaimLinks(ctx, hackathonID)
		if err != nil {
			return err
		}
		unclaimed, err := q.IntakeUnclaimDevpostMembers(ctx, hackathonID)
		if err != nil {
			return err
		}
		out = LaunchReset{ClaimLinks: int(links), UnclaimedMembers: int(unclaimed)}
		return q.IntakeResetLaunch(ctx, dbq.IntakeResetLaunchParams{Now: jstime.Millis(now), HackathonID: hackathonID})
	})
	return out, err
}

// EverythingReset is what ResetAll removed.
type EverythingReset struct {
	Entries, Challenges, Rooms, Judges, Evaluations, Drafts int
	ScheduleDropped                                         bool
}

// ResetAll removes everything judging holds for the edition, in one transaction, then
// seeds the starter groups again. Judges' accounts and the edition itself are
// untouched; only their judging rows go.
func ResetAll(ctx context.Context, db judging.DB, hackathonID, confirmation string, now time.Time) (out EverythingReset, err error) {
	now = jstime.Millis(now)
	err = reset(ctx, db, hackathonID, confirmation, func(tx pgx.Tx, _ Edition) error {
		q := dbq.New(tx)
		// Table by table so the result can say what went. Most of these would also go
		// by cascade from the rooms, judges and entries.
		drafts, err := q.IntakeDropEvaluationDrafts(ctx, hackathonID)
		if err != nil {
			return err
		}
		evaluations, err := q.IntakeDropEvaluations(ctx, hackathonID)
		if err != nil {
			return err
		}
		if _, err := q.IntakeDropPlacements(ctx, hackathonID); err != nil {
			return err
		}
		schedules, err := q.IntakeDropSchedules(ctx, hackathonID)
		if err != nil {
			return err
		}
		if _, err := q.IntakeDropAnnouncements(ctx, hackathonID); err != nil {
			return err
		}
		judges, err := q.IntakeDropJudges(ctx, hackathonID)
		if err != nil {
			return err
		}
		rooms, err := q.IntakeDropRooms(ctx, hackathonID)
		if err != nil {
			return err
		}
		if err := q.IntakeDropBuildings(ctx, hackathonID); err != nil {
			return err
		}
		entries, err := q.IntakeDropEntries(ctx, hackathonID)
		if err != nil {
			return err
		}
		challenges, err := q.IntakeDropChallenges(ctx, hackathonID)
		if err != nil {
			return err
		}
		if _, err := q.IntakeDropRubricItems(ctx, hackathonID); err != nil {
			return err
		}
		if err := q.IntakeDropConfig(ctx, hackathonID); err != nil {
			return err
		}

		config, err := judging.EnsureConfig(ctx, tx, hackathonID)
		if err != nil {
			return err
		}
		if _, err := InitializeGroups(ctx, tx, hackathonID, &config, now); err != nil {
			return err
		}
		out = EverythingReset{
			Entries: int(entries), Challenges: int(challenges), Rooms: int(rooms), Judges: int(judges),
			Evaluations: int(evaluations), Drafts: int(drafts), ScheduleDropped: schedules > 0,
		}
		return nil
	})
	return out, err
}
