package judgingadmin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/intake"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
)

// countsByRoom is how many each room has, from a grouped count.
func countsByRoom[T any](rows []T, room func(T) string, total func(T) int32) map[string]int32 {
	counts := make(map[string]int32, len(rows))
	for _, r := range rows {
		counts[room(r)] = total(r)
	}
	return counts
}

// ListRooms is the buildings and every room, archived ones included, with live state.
func (s *Service) ListRooms(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceListRoomsRequest]) (*connect.Response[queryv1.JudgingAdminServiceListRoomsResponse], error) {
	id := req.Msg.HackathonId
	now := s.clock()
	q := dbq.New(s.pool)

	buildings, err := q.JudgingAdminBuildings(ctx, id)
	if err != nil {
		return nil, err
	}
	rooms, err := q.JudgingAdminRooms(ctx, id)
	if err != nil {
		return nil, err
	}
	challenges, err := intake.ReadChallenges(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	links, err := q.JudgingAdminLiveLinks(ctx, id)
	if err != nil {
		return nil, err
	}
	seatedRows, err := q.JudgingAdminSeatedByRoom(ctx, dbq.JudgingAdminSeatedByRoomParams{HackathonID: id, SeatedSince: now.Add(-seatedWindow)})
	if err != nil {
		return nil, err
	}
	guestRows, err := q.JudgingAdminGuestsByRoom(ctx, dbq.JudgingAdminGuestsByRoomParams{HackathonID: id, Now: now})
	if err != nil {
		return nil, err
	}
	waiting, err := q.JudgingAdminGuestsWaiting(ctx, dbq.JudgingAdminGuestsWaitingParams{HackathonID: id, Now: now})
	if err != nil {
		return nil, err
	}
	appointmentRows, err := q.JudgingAdminAppointmentsByRoom(ctx, id)
	if err != nil {
		return nil, err
	}
	notices, err := q.JudgingAdminRoomNotices(ctx, id)
	if err != nil {
		return nil, err
	}
	seated := countsByRoom(seatedRows, func(r dbq.JudgingAdminSeatedByRoomRow) string { return r.RoomID }, func(r dbq.JudgingAdminSeatedByRoomRow) int32 { return r.Total })
	guests := countsByRoom(guestRows, func(r dbq.JudgingAdminGuestsByRoomRow) string { return r.RoomID }, func(r dbq.JudgingAdminGuestsByRoomRow) int32 { return r.Total })
	appointments := countsByRoom(appointmentRows, func(r dbq.JudgingAdminAppointmentsByRoomRow) string { return r.RoomID }, func(r dbq.JudgingAdminAppointmentsByRoomRow) int32 { return r.Total })

	// The link's id and signed URL are the door credential: whoever holds the URL is
	// let in as a guest judge. Bug testers read the page, not the key.
	hideLinks := auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role)
	origin := judging.PortalOrigin(siteURL(s.getenv))
	var signer *judging.Signer
	if len(links) > 0 && !hideLinks {
		if signer, err = judging.NewSigner(s.getenv("AUTH_SECRET")); err != nil {
			return nil, err
		}
	}
	roomName := func(roomID string) string {
		if i := slices.IndexFunc(rooms, func(r dbq.JudgingAdminRoomsRow) bool { return r.ID == roomID }); i >= 0 {
			return rooms[i].Name
		}
		return ""
	}

	res := &queryv1.JudgingAdminServiceListRoomsResponse{
		GuestsWaiting: []*queryv1.JudgingAdminServiceGuestWaiting{}, Buildings: []*queryv1.JudgingAdminServiceBuildingView{},
		Rooms: []*queryv1.JudgingAdminServiceRoomView{},
	}
	for _, g := range waiting {
		waiter := &queryv1.JudgingAdminServiceGuestWaiting{SessionId: g.SessionID, RoomId: g.RoomID, RoomName: roomName(g.RoomID), Name: g.Name, Since: rpc.TS(g.Since)}
		if g.AccountEmail != nil {
			account := fmt.Sprintf("%s (%s)", cmp.Or(ptr.Deref(g.AccountName), "Signed in"), *g.AccountEmail)
			// A bug tester gets the name without the address.
			if rpc.IsBugTester(ctx) {
				account = cmp.Or(rpc.HideAddress(ptr.Deref(g.AccountName)), "Signed in")
			}
			waiter.Account = &account
		}
		res.GuestsWaiting = append(res.GuestsWaiting, waiter)
	}
	for _, b := range buildings {
		view := &queryv1.JudgingAdminServiceBuildingView{Id: b.ID, Name: b.Name}
		var stations []judging.Station
		for _, r := range rooms {
			if r.BuildingID != nil && *r.BuildingID == b.ID {
				stations = append(stations, judging.Station{Name: r.Name, Archived: r.ArchivedAt != nil})
				if r.ArchivedAt == nil {
					view.Rooms++
				}
			}
		}
		// Where "Add tables" starts when no first number is given.
		view.NextTable = rpc.N32(judging.NextTableNumber(stations))
		res.Buildings = append(res.Buildings, view)
	}
	for _, r := range rooms {
		view := &queryv1.JudgingAdminServiceRoomView{
			Id: r.ID, Name: r.Name, Kind: r.Kind, BuildingId: r.BuildingID, ChallengeId: r.ChallengeID,
			DisplayOrder: r.DisplayOrder, ArchivedAt: rpc.TSPtr(r.ArchivedAt), ChallengeMode: judging.ModeScheduled,
			JudgesSeated: seated[r.ID], GuestSessions: guests[r.ID], Appointments: appointments[r.ID],
		}
		if i := slices.IndexFunc(buildings, func(b dbq.JudgingAdminBuildingsRow) bool { return r.BuildingID != nil && b.ID == *r.BuildingID }); i >= 0 {
			view.BuildingName = &buildings[i].Name
		}
		if i := slices.IndexFunc(challenges, func(c dbq.JudgingChallenge) bool { return c.ID == r.ChallengeID }); i >= 0 {
			view.ChallengeLabel, view.ChallengeMode = challenges[i].Label, challenges[i].Mode
		}
		if i := slices.IndexFunc(links, func(l dbq.JudgingAdminLiveLinksRow) bool { return l.RoomID == r.ID }); i >= 0 {
			view.Link = &queryv1.JudgingAdminServiceRoomLink{CreatedAt: rpc.TS(links[i].CreatedAt)}
			if !hideLinks {
				view.Link.Id, view.Link.Url = links[i].ID, signer.RoomLinkURL(links[i].ID, origin)
			}
		}
		if i := slices.IndexFunc(notices, func(n dbq.JudgingAdminRoomNoticesRow) bool { return n.RoomID != nil && *n.RoomID == r.ID }); i >= 0 {
			n := notices[i]
			view.Announcement = &queryv1.JudgingAdminServiceRoomNotice{
				Id: n.ID, RoomId: r.ID, Message: n.Message, IsUrgent: n.IsUrgent, IncludeGuests: n.IncludeGuests, CreatedAt: rpc.TS(n.CreatedAt),
			}
		}
		res.Rooms = append(res.Rooms, view)
	}
	return connect.NewResponse(res), nil
}

func buildingTaken(name string) error {
	return rpc.Conflict("There is already a building called " + name + ".")
}

func roomNameTaken(name string) error {
	return rpc.Conflict("An active room or table called " + name + " is already in that building. Pick another name.")
}

// roomName is a room, table or building name: one to 120 characters once trimmed.
func roomName(form *initiative.Form, name string) string { return form.Text("name", name, 1, 120, "") }

// CreateBuilding adds a building to the edition.
func (s *Service) CreateBuilding(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceCreateBuildingRequest]) (*connect.Response[queryv1.JudgingAdminServiceCreateBuildingResponse], error) {
	var form initiative.Form
	name := roomName(&form, req.Msg.Name)
	if err := form.Err(); err != nil {
		return nil, err
	}
	if _, err := judging.AssertHackathonExists(ctx, s.pool, req.Msg.HackathonId); err != nil {
		return nil, err
	}
	b, err := dbq.New(s.pool).JudgingAdminBuildingInsert(ctx, dbq.JudgingAdminBuildingInsertParams{HackathonID: req.Msg.HackathonId, Name: name})
	if db.IsUniqueViolation(err) {
		return nil, buildingTaken(name)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceCreateBuildingResponse{Id: b.ID, HackathonId: b.HackathonID, Name: b.Name, CreatedAt: rpc.TS(b.CreatedAt)}), nil
}

// RenameBuilding renames a building.
func (s *Service) RenameBuilding(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceRenameBuildingRequest]) (*connect.Response[queryv1.JudgingAdminServiceRenameBuildingResponse], error) {
	var form initiative.Form
	name := roomName(&form, req.Msg.Name)
	if err := form.Err(); err != nil {
		return nil, err
	}
	b, err := dbq.New(s.pool).JudgingAdminBuildingRename(ctx, dbq.JudgingAdminBuildingRenameParams{ID: req.Msg.BuildingId, Name: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That building is gone. Refresh the Rooms tab.")
	}
	if db.IsUniqueViolation(err) {
		return nil, buildingTaken(name)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceRenameBuildingResponse{Id: b.ID, HackathonId: b.HackathonID, Name: b.Name, CreatedAt: rpc.TS(b.CreatedAt)}), nil
}

// DeleteBuilding deletes a building no active room is in.
func (s *Service) DeleteBuilding(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceDeleteBuildingRequest]) (*connect.Response[queryv1.JudgingAdminServiceDeleteBuildingResponse], error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		building, err := q.JudgingAdminBuilding(ctx, req.Msg.BuildingId)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("That building is gone. Refresh the Rooms tab.")
		}
		if err != nil {
			return err
		}
		if _, err := intake.LockEdition(ctx, tx, building.HackathonID); err != nil {
			return err
		}
		active, err := q.JudgingAdminBuildingActiveRooms(ctx, &building.ID)
		if err != nil {
			return err
		}
		if active > 0 {
			return rpc.PreconditionFailed(fmt.Sprintf("%s still has %s. Move or archive them first.", building.Name, jstext.Plural(int(active), "active room", "active rooms")))
		}
		return q.JudgingAdminBuildingDelete(ctx, building.ID)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceDeleteBuildingResponse{Deleted: true}), nil
}

// assertRoomChallenge refuses a challenge a room cannot serve: one that is not in
// this edition, or is not top-level.
func assertRoomChallenge(ctx context.Context, tx pgx.Tx, hackathonID, challengeID string) error {
	parent, err := dbq.New(tx).JudgingAdminRoomChallenge(ctx, dbq.JudgingAdminRoomChallengeParams{ID: challengeID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return rpc.BadRequest("That challenge is not part of this hackathon.")
	}
	if err == nil && parent != nil {
		return rpc.BadRequest("Rooms judge a top-level challenge or group. Pick the group this challenge sits in.")
	}
	return err
}

func assertBuilding(ctx context.Context, tx pgx.Tx, hackathonID, buildingID string) error {
	found, err := dbq.New(tx).JudgingAdminBuildingExists(ctx, dbq.JudgingAdminBuildingExistsParams{ID: buildingID, HackathonID: hackathonID})
	if err == nil && !found {
		return rpc.BadRequest("That building is not part of this hackathon.")
	}
	return err
}

func roomView(r dbq.JudgingRoom) *queryv1.JudgingAdminServiceRoom {
	return &queryv1.JudgingAdminServiceRoom{
		Id: r.ID, HackathonId: r.HackathonID, ChallengeId: r.ChallengeID, BuildingId: r.BuildingID, Name: r.Name, Kind: r.Kind,
		DisplayOrder: r.DisplayOrder, ArchivedAt: rpc.TSPtr(r.ArchivedAt), CreatedAt: rpc.TS(r.CreatedAt),
	}
}

// CreateRoom adds a room or table.
func (s *Service) CreateRoom(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceCreateRoomRequest]) (*connect.Response[queryv1.JudgingAdminServiceCreateRoomResponse], error) {
	m := req.Msg
	var form initiative.Form
	name := roomName(&form, m.Name)
	if err := form.Err(); err != nil {
		return nil, err
	}
	var room dbq.JudgingRoom
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if _, err = intake.LockEdition(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		if err = assertRoomChallenge(ctx, tx, m.HackathonId, m.ChallengeId); err != nil {
			return err
		}
		if m.BuildingId != nil {
			if err = assertBuilding(ctx, tx, m.HackathonId, *m.BuildingId); err != nil {
				return err
			}
		}
		room, err = dbq.New(tx).JudgingAdminRoomInsert(ctx, dbq.JudgingAdminRoomInsertParams{
			HackathonID: m.HackathonId, Name: name, Kind: cmp.Or(m.GetKind(), judging.KindRoom), ChallengeID: m.ChallengeId, BuildingID: m.BuildingId,
		})
		return err
	})
	if db.IsUniqueViolation(err) {
		return nil, roomNameTaken(name)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceCreateRoomResponse{
		Id: room.ID, HackathonId: room.HackathonID, ChallengeId: room.ChallengeID, BuildingId: room.BuildingID, Name: room.Name,
		Kind: room.Kind, DisplayOrder: room.DisplayOrder, ArchivedAt: rpc.TSPtr(room.ArchivedAt), CreatedAt: rpc.TS(room.CreatedAt),
	}), nil
}

// tablesInsert adds the new tables of a hall at the places the order gave them.
const tablesInsert = `INSERT INTO judging_room (hackathon_id, name, kind, challenge_id, building_id, display_order)
SELECT $1::uuid, t.name, 'table', $2::uuid, $3::uuid, t.display_order
FROM unnest($4::text[], $5::int[]) AS t(name, display_order)`

// station is a room as table numbering sees it: id is empty for a table not made yet.
type station struct {
	id           string
	displayOrder int32
	number       int
	isTable      bool
}

// CreateTables adds a hall's numbered tables in one go, "Table 1" to "Table 30" say,
// listed in number order among the hall's tables. Numbers an active station in the hall
// already goes by are skipped, so running a range again fills gaps.
func (s *Service) CreateTables(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceCreateTablesRequest]) (*connect.Response[queryv1.JudgingAdminServiceCreateTablesResponse], error) {
	m := req.Msg
	var numbers []int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := intake.LockEdition(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		if err := assertRoomChallenge(ctx, tx, m.HackathonId, m.ChallengeId); err != nil {
			return err
		}
		if err := assertBuilding(ctx, tx, m.HackathonId, m.BuildingId); err != nil {
			return err
		}
		q := dbq.New(tx)
		listed, err := q.JudgingAdminRoomsListed(ctx, m.HackathonId)
		if err != nil {
			return err
		}
		inHall := func(r dbq.JudgingAdminRoomsListedRow) bool {
			return r.BuildingID != nil && *r.BuildingID == m.BuildingId
		}
		var stations []judging.Station
		for _, r := range listed {
			if inHall(r) {
				stations = append(stations, judging.Station{Name: r.Name, Archived: r.ArchivedAt != nil})
			}
		}
		count := int(m.Count)
		first := cmp.Or(int(m.GetFirstNumber()), judging.NextTableNumber(stations))
		last := first + count - 1
		if last > judging.MaxTableNumber {
			return rpc.BadRequest(fmt.Sprintf("Table numbers stop at %d. Start lower or add fewer tables.", judging.MaxTableNumber))
		}
		if numbers = judging.NewTableNumbers(stations, count, first); len(numbers) == 0 {
			if count == 1 {
				return rpc.Conflict(judging.TableName(first) + " is in that building already.")
			}
			return rpc.Conflict(judging.TableName(first) + " to " + judging.TableName(last) + " are all in that building already.")
		}

		current := make([]station, len(listed))
		for i, r := range listed {
			current[i] = station{id: r.ID, displayOrder: r.DisplayOrder}
			if inHall(r) {
				current[i].number, current[i].isTable = judging.TableNumber(r.Name)
			}
		}
		added := make([]station, len(numbers))
		for i, n := range numbers {
			added[i] = station{displayOrder: -1, number: n, isTable: true}
		}
		order := judging.SlotTables(current, added, func(s station) (int, bool) { return s.number, s.isTable })

		var names []string
		var places []int32
		for index, st := range order {
			switch {
			case st.id == "":
				names, places = append(names, judging.TableName(st.number)), append(places, rpc.N32(index))
			case st.displayOrder != rpc.N32(index):
				// Stations after a table slotted in ahead of them move down.
				if err := q.JudgingAdminRoomOrder(ctx, dbq.JudgingAdminRoomOrderParams{ID: st.id, DisplayOrder: rpc.N32(index)}); err != nil {
					return err
				}
			}
		}
		_, err = tx.Exec(ctx, tablesInsert, m.HackathonId, m.ChallengeId, m.BuildingId, names, places)
		return err
	})
	if db.IsUniqueViolation(err) {
		return nil, rpc.Conflict("One of these table numbers was taken in that building just now. Refresh the Rooms tab and try again.")
	}
	if err != nil {
		return nil, err
	}
	res := &queryv1.JudgingAdminServiceCreateTablesResponse{Created: rpc.N32(len(numbers))}
	for _, n := range numbers {
		res.Numbers = append(res.Numbers, rpc.N32(n))
	}
	return connect.NewResponse(res), nil
}

// UpdateRoom edits an active room. Moving it to another challenge or building is
// refused while presentations are scheduled in it. A new challenge also changes what
// its guests may judge, so a live link is retired, which takes the room's name typed out.
func (s *Service) UpdateRoom(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceUpdateRoomRequest]) (*connect.Response[queryv1.JudgingAdminServiceUpdateRoomResponse], error) {
	m := req.Msg
	var form initiative.Form
	var name *string
	if m.Name != nil {
		name = new(roomName(&form, *m.Name))
	}
	confirmation := form.Optional("confirmation", m.Confirmation, 120)
	if err := form.Err(); err != nil {
		return nil, err
	}

	var room dbq.JudgingRoom
	var signedOut int
	var challengeChanges bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if room, err = intake.LockRoom(ctx, tx, m.RoomId); err != nil {
			return err
		}
		if room.ArchivedAt != nil {
			return rpc.BadRequest("Unarchive the room before editing it.")
		}
		var building *string
		var setBuilding bool
		switch b := m.Building.(type) {
		case *queryv1.JudgingAdminServiceUpdateRoomRequest_BuildingId:
			building, setBuilding = &b.BuildingId, true
		case *queryv1.JudgingAdminServiceUpdateRoomRequest_NoBuilding:
			setBuilding = true
		}
		challengeChanges = m.ChallengeId != nil && *m.ChallengeId != room.ChallengeID
		buildingChanges := setBuilding && !equalPtr(building, room.BuildingID)

		if challengeChanges || buildingChanges {
			scheduled, err := judging.RoomAppointmentCount(ctx, tx, room.ID)
			if err != nil {
				return err
			}
			if scheduled > 0 {
				moved := "building"
				if challengeChanges {
					moved = "challenge"
				}
				return rpc.PreconditionFailed(fmt.Sprintf("%s has %s. Drop the schedule before moving the room to another %s.", room.Name, jstext.Plural(scheduled, "scheduled presentation", "scheduled presentations"), moved))
			}
		}
		if challengeChanges {
			if err := assertRoomChallenge(ctx, tx, room.HackathonID, *m.ChallengeId); err != nil {
				return err
			}
		}
		if buildingChanges && building != nil {
			if err := assertBuilding(ctx, tx, room.HackathonID, *building); err != nil {
				return err
			}
		}

		q := dbq.New(tx)
		if challengeChanges {
			live, err := q.JudgingAdminRoomHasLiveLink(ctx, room.ID)
			if err != nil {
				return err
			}
			if live {
				if confirmation == nil || *confirmation != room.Name {
					return rpc.PreconditionFailed(fmt.Sprintf("%s has a live QR link. Changing its challenge retires the link and signs its guest judges out; type %s to confirm.", room.Name, room.Name))
				}
				revoked, err := judging.RevokeRoomAccess(ctx, tx, room.HackathonID, &room.ID, new(userID(ctx)), s.clock())
				if err != nil {
					return err
				}
				signedOut = revoked.Sessions
			}
		}

		if name == nil && m.Kind == nil && m.ChallengeId == nil && !setBuilding {
			return nil
		}
		room, err = q.JudgingAdminRoomUpdate(ctx, dbq.JudgingAdminRoomUpdateParams{
			ID: room.ID, Name: name, Kind: m.Kind, NewChallengeID: m.ChallengeId, SetBuilding: setBuilding, BuildingID: building,
		})
		return err
	})
	if db.IsUniqueViolation(err) {
		return nil, roomNameTaken(cmp.Or(ptr.Deref(name), "that name"))
	}
	if err != nil {
		return nil, err
	}

	if challengeChanges {
		severity := dbq.SecuritySeverityInfo
		if signedOut > 0 {
			severity = dbq.SecuritySeverityWarn
		}
		s.record(ctx, "judging.updateRoom", room.ID, severity, map[string]any{
			"hackathonId": room.HackathonID, "challengeId": room.ChallengeID, "guestsSignedOut": signedOut,
		})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceUpdateRoomResponse{Room: roomView(room), SignedOut: rpc.N32(signedOut), ChallengeChanges: challengeChanges}), nil
}

// ReorderRooms sets the order rooms are listed in, first to last. Only stations whose
// place changed are written, so swapping two rooms in an edition of hundreds of tables
// is two updates.
func (s *Service) ReorderRooms(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceReorderRoomsRequest]) (*connect.Response[queryv1.JudgingAdminServiceReorderRoomsResponse], error) {
	m := req.Msg
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := intake.LockEdition(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		q := dbq.New(tx)
		current, err := q.JudgingAdminRoomOrders(ctx, m.HackathonId)
		if err != nil {
			return err
		}
		orderOf := make(map[string]int32, len(current))
		for _, r := range current {
			orderOf[r.ID] = r.DisplayOrder
		}
		for index, roomID := range m.RoomIds {
			if place, ok := orderOf[roomID]; ok && place == rpc.N32(index) {
				continue
			}
			if err := q.JudgingAdminRoomOrderIn(ctx, dbq.JudgingAdminRoomOrderInParams{ID: roomID, HackathonID: m.HackathonId, DisplayOrder: rpc.N32(index)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceReorderRoomsResponse{Reordered: rpc.N32(len(m.RoomIds))}), nil
}

// SetRoomArchived archives a room (its link is retired and everyone in it stands up)
// or brings it back. Refused while presentations are scheduled in it.
func (s *Service) SetRoomArchived(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSetRoomArchivedRequest]) (*connect.Response[queryv1.JudgingAdminServiceSetRoomArchivedResponse], error) {
	m := req.Msg
	name := "that room"
	var room dbq.JudgingRoom
	var signedOut int
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if room, err = intake.LockRoom(ctx, tx, m.RoomId); err != nil {
			return err
		}
		name = room.Name
		if (room.ArchivedAt != nil) == m.Archived {
			return nil
		}
		changed = true
		if m.Archived {
			archived, err := intake.ArchiveLockedRoom(ctx, tx, room, userID(ctx), s.clock())
			room, signedOut = archived.Room, archived.SignedOut
			return err
		}
		// Its challenge may have moved into a group since it was archived.
		if err = assertRoomChallenge(ctx, tx, room.HackathonID, room.ChallengeID); err != nil {
			return err
		}
		room, err = dbq.New(tx).JudgingAdminRoomUnarchive(ctx, room.ID)
		return err
	})
	if db.IsUniqueViolation(err) {
		return nil, rpc.Conflict(fmt.Sprintf("Another active room in that building is called %s. Rename one of them first.", name))
	}
	if err != nil {
		return nil, err
	}

	if changed {
		action, severity := "judging.unarchiveRoom", dbq.SecuritySeverityInfo
		if m.Archived {
			action, severity = "judging.archiveRoom", dbq.SecuritySeverityWarn
		}
		s.record(ctx, action, room.ID, severity, map[string]any{"hackathonId": room.HackathonID, "guestsSignedOut": signedOut})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceSetRoomArchivedResponse{Room: roomView(room), SignedOut: rpc.N32(signedOut)}), nil
}

// ArchiveRooms archives many rooms at once, as SetRoomArchived does each. All or
// nothing: one room with presentations scheduled, or from another edition, refuses
// the lot.
func (s *Service) ArchiveRooms(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceArchiveRoomsRequest]) (*connect.Response[queryv1.JudgingAdminServiceArchiveRoomsResponse], error) {
	archived, err := intake.ArchiveRooms(ctx, s.pool, req.Msg.HackathonId, req.Msg.RoomIds, userID(ctx), s.clock())
	if err != nil {
		return nil, err
	}
	for _, a := range archived {
		s.record(ctx, "judging.archiveRoom", a.Room.ID, dbq.SecuritySeverityWarn, map[string]any{"hackathonId": a.Room.HackathonID, "guestsSignedOut": a.SignedOut})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceArchiveRoomsResponse{Archived: rpc.N32(len(archived))}), nil
}

// DeleteRoom deletes a room that hosts no scheduled presentation.
func (s *Service) DeleteRoom(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceDeleteRoomRequest]) (*connect.Response[queryv1.JudgingAdminServiceDeleteRoomResponse], error) {
	var room dbq.JudgingRoom
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if room, err = intake.LockRoom(ctx, tx, req.Msg.RoomId); err != nil {
			return err
		}
		scheduled, err := judging.RoomAppointmentCount(ctx, tx, room.ID)
		if err != nil {
			return err
		}
		if scheduled > 0 {
			return rpc.PreconditionFailed(fmt.Sprintf("%s has %s. Drop the schedule before deleting it, or archive it after the presentations move.", room.Name, jstext.Plural(scheduled, "scheduled presentation", "scheduled presentations")))
		}
		return dbq.New(tx).JudgingAdminRoomDelete(ctx, room.ID)
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, "judging.deleteRoom", room.ID, dbq.SecuritySeverityWarn, map[string]any{"hackathonId": room.HackathonID, "name": room.Name})
	return connect.NewResponse(&queryv1.JudgingAdminServiceDeleteRoomResponse{Deleted: true}), nil
}
