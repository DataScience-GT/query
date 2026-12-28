// ports: none, new in the Go backend (archiveRooms is packages/api/src/.internal-tests/archive-rooms.test.ts, ported in internal/judging/intake)
package judgingadmin_test

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
)

type roomWorld struct {
	*rig
	admin                  queryv1connect.JudgingAdminServiceClient
	h, challenge, building string
}

func newRoomWorld(t *testing.T) *roomWorld {
	t.Helper()
	r := newRig(t)
	w := &roomWorld{rig: r, admin: r.organiser("organizer"), h: r.hackathon("Rooms")}
	r.config(w.h)
	w.challenge = r.challenge(w.h, "General")
	w.building = r.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, 'Klaus') RETURNING id`, w.h)
	return w
}

// scheduled puts a presentation of a new project in the room, so the room cannot move.
func (w *roomWorld) scheduled(room string) {
	w.t.Helper()
	schedule := w.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, now(), now() + interval '1 day') RETURNING id`, w.h)
	w.exec(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at)
		SELECT $1, $2, $3, $4, $5, now(), now() + interval '10 minutes', now() + interval '10 minutes'`, schedule, w.h, w.entry(w.h, "Presenting"), w.challenge, room)
}

func (w *roomWorld) createRoom(name string) (*queryv1.JudgingAdminServiceCreateRoomResponse, error) {
	res, err := w.admin.CreateRoom(w.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceCreateRoomRequest{HackathonId: w.h, Name: name, ChallengeId: w.challenge, BuildingId: &w.building}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (w *roomWorld) tables(count int32, first *int32) (*queryv1.JudgingAdminServiceCreateTablesResponse, error) {
	res, err := w.admin.CreateTables(w.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceCreateTablesRequest{HackathonId: w.h, ChallengeId: w.challenge, BuildingId: w.building, Count: count, FirstNumber: first}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (w *roomWorld) roomNames() []string {
	return w.strings(`SELECT name FROM judging_room WHERE hackathon_id = $1 ORDER BY display_order, name`, w.h)
}

func TestBuildings(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	create := func(name string) error {
		_, err := w.admin.CreateBuilding(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceCreateBuildingRequest{HackathonId: w.h, Name: name}))
		return err
	}
	refused(t, "a name that is taken", create("Klaus"), connect.CodeAlreadyExists, "There is already a building called Klaus.")
	if err := create("CULC"); err != nil {
		t.Fatal(err)
	}
	culc := w.id(`SELECT id FROM judging_building WHERE name = 'CULC'`)

	rename := func(id, name string) error {
		_, err := w.admin.RenameBuilding(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceRenameBuildingRequest{BuildingId: id, Name: name}))
		return err
	}
	refused(t, "rename to a taken name", rename(culc, "Klaus"), connect.CodeAlreadyExists, "There is already a building called Klaus.")
	refused(t, "rename a building that is gone", rename(uuidOf(404), "Anything"), connect.CodeNotFound, "That building is gone. Refresh the Rooms tab.")
	if err := rename(culc, " Clough "); err != nil {
		t.Fatal(err)
	}
	if got := w.strings(`SELECT name FROM judging_building WHERE id = $1`, culc); got[0] != "Clough" {
		t.Errorf("name = %v", got)
	}

	remove := func(id string) error {
		_, err := w.admin.DeleteBuilding(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDeleteBuildingRequest{BuildingId: id}))
		return err
	}
	if _, err := w.createRoom("Room 1"); err != nil {
		t.Fatal(err)
	}
	refused(t, "delete a building with a room in it", remove(w.building), connect.CodeFailedPrecondition, "Klaus still has 1 active room. Move or archive them first.")
	refused(t, "delete a building that is gone", remove(uuidOf(404)), connect.CodeNotFound, "That building is gone. Refresh the Rooms tab.")
	if err := remove(culc); err != nil {
		t.Fatal(err)
	}
}

func TestCreateRoom(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	first, err := w.createRoom(" Room 1 ")
	if err != nil || first.Name != "Room 1" || first.DisplayOrder != 0 || first.Kind != "room" || first.BuildingId == nil {
		t.Fatalf("first = %v, %v", first, err)
	}
	second, _ := w.createRoom("Room 2")
	if second.DisplayOrder != 1 {
		t.Errorf("second room is at %d", second.DisplayOrder)
	}
	_, err = w.createRoom("room 1x")
	if err != nil {
		t.Fatalf("a different name: %v", err)
	}
	_, err = w.createRoom("Room 1")
	refused(t, "a name that is taken in the building", err, connect.CodeAlreadyExists, "An active room or table called Room 1 is already in that building. Pick another name.")

	group := w.id(`INSERT INTO judging_challenge (hackathon_id, label, is_group) VALUES ($1, 'Sponsors', true) RETURNING id`, w.h)
	inGroup := w.id(`INSERT INTO judging_challenge (hackathon_id, label, parent_id) VALUES ($1, 'In group', $2) RETURNING id`, w.h, group)
	elsewhere := w.id(`INSERT INTO judging_challenge (hackathon_id, label) VALUES ($1, 'Elsewhere') RETURNING id`, w.hackathon("Other"))
	for name, c := range map[string]struct{ challenge, message string }{
		"a challenge inside a group":     {inGroup, "Rooms judge a top-level challenge or group. Pick the group this challenge sits in."},
		"a challenge of another edition": {elsewhere, "That challenge is not part of this hackathon."},
	} {
		_, err := w.admin.CreateRoom(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceCreateRoomRequest{HackathonId: w.h, Name: "Bad", ChallengeId: c.challenge}))
		refused(t, name, err, connect.CodeInvalidArgument, c.message)
	}
	_, err = w.admin.CreateRoom(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceCreateRoomRequest{HackathonId: w.h, Name: "Bad", ChallengeId: w.challenge, BuildingId: new(uuidOf(3))}))
	refused(t, "a building of another edition", err, connect.CodeInvalidArgument, "That building is not part of this hackathon.")
}

func TestCreateTablesNumbersAHallAndFillsGaps(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)

	res, err := w.tables(5, nil)
	if err != nil || res.Created != 5 || !slices.Equal(res.Numbers, []int32{1, 2, 3, 4, 5}) {
		t.Fatalf("first run = %v, %v", res, err)
	}
	if got := w.roomNames(); !slices.Equal(got, []string{"Table 1", "Table 2", "Table 3", "Table 4", "Table 5"}) {
		t.Fatalf("rooms = %v", got)
	}
	// No first number: one past the hall's highest.
	if res, err = w.tables(2, nil); err != nil || !slices.Equal(res.Numbers, []int32{6, 7}) {
		t.Fatalf("second run = %v, %v", res, err)
	}
	// A range run again skips what is there and fills what is not, in number order.
	w.exec(`DELETE FROM judging_room WHERE name = 'Table 3'`)
	if res, err = w.tables(5, new(int32(1))); err != nil || !slices.Equal(res.Numbers, []int32{3}) {
		t.Fatalf("gap run = %v, %v", res, err)
	}
	if got := w.roomNames(); !slices.Equal(got, []string{"Table 1", "Table 2", "Table 3", "Table 4", "Table 5", "Table 6", "Table 7"}) {
		t.Errorf("order after filling a gap = %v", got)
	}
	if kinds := w.strings(`SELECT DISTINCT kind FROM judging_room`); !slices.Equal(kinds, []string{"table"}) {
		t.Errorf("kinds = %v", kinds)
	}

	_, err = w.tables(1, new(int32(2)))
	refused(t, "one table that is there", err, connect.CodeAlreadyExists, "Table 2 is in that building already.")
	_, err = w.tables(3, new(int32(1)))
	refused(t, "a range that is there", err, connect.CodeAlreadyExists, "Table 1 to Table 3 are all in that building already.")
	_, err = w.tables(2, new(int32(9999)))
	refused(t, "past the last number", err, connect.CodeInvalidArgument, "Table numbers stop at 9999. Start lower or add fewer tables.")
}

func TestUpdateRoom(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	room, _ := w.createRoom("Room 1")
	other, _ := w.createRoom("Room 2")
	update := func(req *queryv1.JudgingAdminServiceUpdateRoomRequest) (*queryv1.JudgingAdminServiceUpdateRoomResponse, error) {
		res, err := w.admin.UpdateRoom(t.Context(), connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	t.Run("renames, and takes the room out of its building", func(t *testing.T) {
		got, err := update(&queryv1.JudgingAdminServiceUpdateRoomRequest{RoomId: room.Id, Name: new(" Hall 1 "), Kind: new("table"), Building: &queryv1.JudgingAdminServiceUpdateRoomRequest_NoBuilding{}})
		if err != nil || got.Room.Name != "Hall 1" || got.Room.Kind != "table" || got.Room.BuildingId != nil || got.ChallengeChanges {
			t.Fatalf("got %v, %v", got, err)
		}
		if a := w.audits("judging.updateRoom"); len(a) != 0 {
			t.Errorf("a rename was audited: %+v", a)
		}
		got, err = update(&queryv1.JudgingAdminServiceUpdateRoomRequest{RoomId: room.Id})
		if err != nil || got.Room.Name != "Hall 1" {
			t.Errorf("an empty change = %v, %v", got, err)
		}
	})
	t.Run("refuses a name that is taken in the building", func(t *testing.T) {
		_, err := update(&queryv1.JudgingAdminServiceUpdateRoomRequest{RoomId: room.Id, Name: new("Room 2"), Building: &queryv1.JudgingAdminServiceUpdateRoomRequest_BuildingId{BuildingId: w.building}})
		refused(t, "taken name", err, connect.CodeAlreadyExists, "An active room or table called Room 2 is already in that building. Pick another name.")
	})
	t.Run("retires a live link only when the room's name is typed", func(t *testing.T) {
		link := w.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, w.h, other.Id)
		w.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, expires_at) VALUES ('h1', $1, $2, $3, now() + interval '1 hour')`, link, other.Id, w.h)
		newChallenge := w.challenge2()

		_, err := update(&queryv1.JudgingAdminServiceUpdateRoomRequest{RoomId: other.Id, ChallengeId: &newChallenge})
		refused(t, "no confirmation", err, connect.CodeFailedPrecondition, "Room 2 has a live QR link. Changing its challenge retires the link and signs its guest judges out; type Room 2 to confirm.")
		got, err := update(&queryv1.JudgingAdminServiceUpdateRoomRequest{RoomId: other.Id, ChallengeId: &newChallenge, Confirmation: new(" Room 2 ")})
		if err != nil || !got.ChallengeChanges || got.SignedOut != 1 || got.Room.ChallengeId != newChallenge {
			t.Fatalf("got %v, %v", got, err)
		}
		if n := w.count(`SELECT count(*) FROM judging_room_link WHERE room_id = $1 AND revoked_at IS NULL`, other.Id); n != 0 {
			t.Error("the link is still live")
		}
		if a := w.audits("judging.updateRoom"); len(a) != 1 || a[0].severity != "warn" || a[0].metadata["guestsSignedOut"] != 1.0 {
			t.Errorf("audit = %+v", a)
		}
	})
	t.Run("refuses to move a room with presentations, and an archived room", func(t *testing.T) {
		w.scheduled(room.Id)
		_, err := update(&queryv1.JudgingAdminServiceUpdateRoomRequest{RoomId: room.Id, Building: &queryv1.JudgingAdminServiceUpdateRoomRequest_BuildingId{BuildingId: w.building}})
		refused(t, "move a scheduled room", err, connect.CodeFailedPrecondition, "Hall 1 has 1 scheduled presentation. Drop the schedule before moving the room to another building.")
		w.exec(`UPDATE judging_room SET archived_at = now() WHERE id = $1`, other.Id)
		_, err = update(&queryv1.JudgingAdminServiceUpdateRoomRequest{RoomId: other.Id, Name: new("x")})
		refused(t, "edit an archived room", err, connect.CodeInvalidArgument, "Unarchive the room before editing it.")
	})
	t.Run("a room that is gone", func(t *testing.T) {
		_, err := update(&queryv1.JudgingAdminServiceUpdateRoomRequest{RoomId: uuidOf(404)})
		refused(t, "missing", err, connect.CodeNotFound, "That room is gone. Refresh the Rooms tab.")
	})
}

// challenge2 is a second top-level challenge of the edition.
func (w *roomWorld) challenge2() string { return w.challenge2Label("Second") }

func (w *roomWorld) challenge2Label(label string) string { return w.rig.challenge(w.h, label) }

func TestReorderRoomsWritesOnlyTheStationsThatMoved(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	var ids []string
	for _, name := range []string{"A", "B", "C", "D"} {
		room, err := w.createRoom(name)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, room.Id)
	}
	reorder := func(order ...string) {
		t.Helper()
		res, err := w.admin.ReorderRooms(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceReorderRoomsRequest{HackathonId: w.h, RoomIds: order}))
		if err != nil || int(res.Msg.Reordered) != len(order) {
			t.Fatalf("reorder = %v, %v", res, err)
		}
	}
	reorder(ids[1], ids[0], ids[2], ids[3])
	if got := w.roomNames(); !slices.Equal(got, []string{"B", "A", "C", "D"}) {
		t.Errorf("order = %v", got)
	}
	// A room of another edition is not reached.
	foreign := w.room(w.hackathon("Other"), w.rig.challenge(w.hackathon("Third"), "X"), "Foreign")
	reorder(foreign, ids[3])
	if got := w.strings(`SELECT display_order::text FROM judging_room WHERE id = $1`, foreign); got[0] != "0" {
		t.Errorf("another edition's room was moved to %v", got)
	}
}

func TestArchivingRooms(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	room, _ := w.createRoom("Room 1")
	other, _ := w.createRoom("Room 2")
	archive := func(id string, archived bool) (*queryv1.JudgingAdminServiceSetRoomArchivedResponse, error) {
		res, err := w.admin.SetRoomArchived(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetRoomArchivedRequest{RoomId: id, Archived: archived}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	link := w.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, w.h, room.Id)
	w.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, expires_at) VALUES ('h1', $1, $2, $3, now() + interval '1 hour')`, link, room.Id, w.h)
	got, err := archive(room.Id, true)
	if err != nil || got.Room.ArchivedAt == nil || got.SignedOut != 1 {
		t.Fatalf("archive = %v, %v", got, err)
	}
	if a := w.audits("judging.archiveRoom"); len(a) != 1 || a[0].severity != "warn" {
		t.Errorf("audit = %+v", a)
	}
	// Saying it twice changes nothing and writes nothing.
	if got, err = archive(room.Id, true); err != nil || got.SignedOut != 0 || len(w.audits("judging.archiveRoom")) != 1 {
		t.Errorf("archive again = %v, %v", got, err)
	}
	if got, err = archive(room.Id, false); err != nil || got.Room.ArchivedAt != nil {
		t.Errorf("unarchive = %v, %v", got, err)
	}
	if a := w.audits("judging.unarchiveRoom"); len(a) != 1 || a[0].severity != "info" {
		t.Errorf("audit = %+v", a)
	}

	w.scheduled(other.Id)
	_, err = archive(other.Id, true)
	refused(t, "archive a scheduled room", err, connect.CodeFailedPrecondition, "Room 2 has 1 scheduled presentation. Move them or drop the schedule before archiving it.")

	// Many at once, all or nothing.
	third, _ := w.createRoom("Room 3")
	many := func(ids ...string) error {
		_, err := w.admin.ArchiveRooms(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceArchiveRoomsRequest{HackathonId: w.h, RoomIds: ids}))
		return err
	}
	if code(many(third.Id, other.Id)) != connect.CodeFailedPrecondition || w.count(`SELECT count(*) FROM judging_room WHERE archived_at IS NOT NULL`) != 0 {
		t.Error("one scheduled room should refuse the lot")
	}
	if err := many(third.Id); err != nil {
		t.Fatal(err)
	}
	if code(many()) != connect.CodeInvalidArgument {
		t.Error("archiving no rooms should be refused")
	}
}

func TestRestoringARoomRefusesAChallengeNowInsideAGroup(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	room, _ := w.createRoom("Room 1")
	set := func(archived bool) error {
		_, err := w.admin.SetRoomArchived(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetRoomArchivedRequest{RoomId: room.Id, Archived: archived}))
		return err
	}
	if err := set(true); err != nil {
		t.Fatal(err)
	}
	group := w.id(`INSERT INTO judging_challenge (hackathon_id, label, is_group) VALUES ($1, 'Sponsors', true) RETURNING id`, w.h)
	w.exec(`UPDATE judging_challenge SET parent_id = $1 WHERE id = $2`, group, w.challenge)

	refused(t, "restore", set(false), connect.CodeInvalidArgument, "Rooms judge a top-level challenge or group. Pick the group this challenge sits in.")
	if w.count(`SELECT count(*) FROM judging_room WHERE archived_at IS NOT NULL`) != 1 {
		t.Error("the room came back")
	}
}

func TestDeleteRoom(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	room, _ := w.createRoom("Room 1")
	busy, _ := w.createRoom("Busy")
	w.scheduled(busy.Id)
	remove := func(id string) error {
		_, err := w.admin.DeleteRoom(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDeleteRoomRequest{RoomId: id}))
		return err
	}
	refused(t, "delete a scheduled room", remove(busy.Id), connect.CodeFailedPrecondition, "Busy has 1 scheduled presentation. Drop the schedule before deleting it, or archive it after the presentations move.")
	if err := remove(room.Id); err != nil {
		t.Fatal(err)
	}
	if a := w.audits("judging.deleteRoom"); len(a) != 1 || a[0].metadata["name"] != "Room 1" {
		t.Errorf("audit = %+v", a)
	}
	refused(t, "delete a room that is gone", remove(room.Id), connect.CodeNotFound, "That room is gone. Refresh the Rooms tab.")
}

func TestListRoomsCarriesLiveStateAndTheNextTableNumber(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	if _, err := w.tables(3, nil); err != nil {
		t.Fatal(err)
	}
	table := w.id(`SELECT id FROM judging_room WHERE name = 'Table 2'`)
	w.exec(`UPDATE judging_room SET archived_at = now() WHERE name = 'Table 3'`)
	w.exec(`INSERT INTO "user" (id, email) VALUES ('judge', 'judge@example.test')`)
	judge := w.judge(w.h, "judge")
	w.exec(`INSERT INTO judging_presence (judge_id, room_id, hackathon_id) VALUES ($1, $2, $3)`, judge, table, w.h)
	w.exec(`INSERT INTO judging_announcement (hackathon_id, room_id, message, created_by_id) VALUES ($1, $2, 'Lunch', 'judge')`, w.h, table)
	w.scheduled(table)

	res, err := w.admin.ListRooms(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListRoomsRequest{HackathonId: w.h}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Buildings) != 1 || res.Msg.Buildings[0].Rooms != 2 || res.Msg.Buildings[0].NextTable != 4 {
		t.Errorf("buildings = %v", res.Msg.Buildings)
	}
	for _, r := range res.Msg.Rooms {
		switch r.Name {
		case "Table 2":
			if r.JudgesSeated != 1 || r.Appointments != 1 || r.Announcement == nil || r.Announcement.Message != "Lunch" || r.BuildingName == nil || *r.BuildingName != "Klaus" || r.ChallengeLabel != "General" {
				t.Errorf("table 2 = %v", r)
			}
		case "Table 3":
			if r.ArchivedAt == nil {
				t.Errorf("table 3 = %v", r)
			}
		}
	}
	if strings.Contains(res.Msg.String(), "sig=") {
		t.Error("a room with no link carries a signature")
	}
}
