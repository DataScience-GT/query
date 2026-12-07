package intake

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// LockRoom takes the lock of the room's edition and reads the room again under it,
// so the checks see it as it stands.
func LockRoom(ctx context.Context, db dbq.DBTX, roomID string) (dbq.JudgingRoom, error) {
	q := dbq.New(db)
	gone := rpc.Refuse(connect.CodeNotFound, "That room is gone. Refresh the Rooms tab.")
	hackathonID, err := q.IntakeRoomHackathon(ctx, roomID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.JudgingRoom{}, gone
	}
	if err != nil {
		return dbq.JudgingRoom{}, err
	}
	if _, err := LockEdition(ctx, db, hackathonID); err != nil {
		return dbq.JudgingRoom{}, err
	}
	room, err := q.IntakeRoom(ctx, roomID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.JudgingRoom{}, gone
	}
	return room, err
}

// ArchivedRoom is a room archived, and how many guests that signed out.
type ArchivedRoom struct {
	Room      dbq.JudgingRoom
	SignedOut int
}

// ArchiveLockedRoom archives a room the caller has locked: its link is retired,
// everyone in it stands up and its message is cleared. It is refused while
// presentations are scheduled in it.
func ArchiveLockedRoom(ctx context.Context, db dbq.DBTX, room dbq.JudgingRoom, userID string, now time.Time) (ArchivedRoom, error) {
	now = jstime.Millis(now)
	scheduled, err := judging.RoomAppointmentCount(ctx, db, room.ID)
	if err != nil {
		return ArchivedRoom{}, err
	}
	if scheduled > 0 {
		plural := "s"
		if scheduled == 1 {
			plural = ""
		}
		return ArchivedRoom{}, rpc.Refuse(connect.CodeFailedPrecondition,
			fmt.Sprintf("%s has %d scheduled presentation%s. Move them or drop the schedule before archiving it.", room.Name, scheduled, plural))
	}
	revoked, err := judging.RevokeRoomAccess(ctx, db, room.HackathonID, &room.ID, &userID, now)
	if err != nil {
		return ArchivedRoom{}, err
	}
	if _, err := judging.EmptyRoom(ctx, db, room.ID, now); err != nil {
		return ArchivedRoom{}, err
	}
	q := dbq.New(db)
	// Nobody is left to read the room's message.
	if err := q.IntakeAnnouncementsClear(ctx, dbq.IntakeAnnouncementsClearParams{Now: now, RoomID: &room.ID}); err != nil {
		return ArchivedRoom{}, err
	}
	archived, err := q.IntakeRoomArchive(ctx, dbq.IntakeRoomArchiveParams{Now: now, ID: room.ID})
	return ArchivedRoom{Room: archived, SignedOut: revoked.Sessions}, err
}

// ArchiveRooms archives many rooms at once, as one at a time does. All or nothing:
// one room with presentations scheduled, or from another edition, refuses the lot.
// It returns the rooms it archived, in id order; one archived already is left alone.
func ArchiveRooms(ctx context.Context, db judging.DB, hackathonID string, roomIDs []string, userID string, now time.Time) ([]ArchivedRoom, error) {
	ids := slices.Clone(roomIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)

	var done []ArchivedRoom
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := LockEdition(ctx, tx, hackathonID); err != nil {
			return err
		}
		rooms, err := dbq.New(tx).IntakeRoomsByID(ctx, dbq.IntakeRoomsByIDParams{HackathonID: hackathonID, RoomIds: ids})
		if err != nil {
			return err
		}
		if len(rooms) != len(ids) {
			return rpc.Refuse(connect.CodeNotFound, "Some of those rooms are gone or belong to another hackathon. Refresh the Rooms tab.")
		}
		done = nil
		for _, room := range rooms {
			if room.ArchivedAt != nil {
				continue
			}
			archived, err := ArchiveLockedRoom(ctx, tx, room, userID, now)
			if err != nil {
				return err
			}
			done = append(done, archived)
		}
		return nil
	})
	return done, err
}
