package judgingdesk

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// roomSummary is the room or table a guest was let into, or a member's current seat.
// It is nil when the room is gone.
func (s *Service) roomSummary(ctx context.Context, roomID string, challenges []dbq.JudgingChallenge) (*queryv1.JudgingDeskServiceRoom, error) {
	room, err := dbq.New(s.db).DeskRoom(ctx, roomID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return roomOf(challenges, labelOf(challenges), room.ID, room.Name, room.Kind, room.BuildingName, room.ChallengeID), nil
}

func roomOf(challenges []dbq.JudgingChallenge, labels map[string]string, id, name, kind string, building *string, challengeID string) *queryv1.JudgingDeskServiceRoom {
	mode := judging.EffectiveMode(challenges, challengeID)
	if mode == "" {
		mode = judging.ModeScheduled
	}
	return &queryv1.JudgingDeskServiceRoom{
		Id: id, Name: name, Kind: kind, BuildingName: building,
		ChallengeId: challengeID, ChallengeLabel: labels[challengeID], Mode: mode,
	}
}

// Context is who is at the desk, which edition, which room, and where judging stands.
func (s *Service) Context(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceContextRequest]) (*connect.Response[queryv1.JudgingDeskServiceContextResponse], error) {
	hackathonID := req.Msg.HackathonId
	principal, err := s.desk(ctx, req.Header(), hackathonID)
	if err != nil {
		return nil, err
	}
	canJudge := principal.CanJudge()
	if canJudge {
		if err := grade.ReconcileDueDrafts(ctx, s.db, hackathonID, rpc.Now()); err != nil {
			return nil, err
		}
	}

	q := dbq.New(s.db)
	hackathon, err := q.DeskHackathon(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That hackathon does not exist. Open the desk from the judging page.")
	}
	if err != nil {
		return nil, err
	}
	challenges, err := q.GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	switches, err := grade.JudgingSwitches(ctx, s.db, hackathonID)
	if err != nil {
		return nil, err
	}
	member := principal.Kind == judging.KindMember
	res := &queryv1.JudgingDeskServiceContextResponse{
		Kind:          principal.Kind,
		NeedsName:     !canJudge,
		Admitted:      member || principal.Admitted,
		Hackathon:     &queryv1.JudgingDeskServiceHackathon{Id: hackathon.ID, Name: hackathon.Name},
		State:         switches.State,
		ShowAllScores: member && switches.ShowAllScores,
		ServerNow:     rpc.TS(rpc.Now()),
	}
	if member {
		res.CheckIn = &queryv1.JudgingDeskServiceCheckIn{CheckedIn: principal.CheckedIn(), PassId: principal.RosterID}
	}
	if canJudge {
		res.Judge = &queryv1.JudgingDeskServiceJudge{Id: principal.JudgeID, DisplayName: principal.DisplayName}
	}

	// A guest sees their room's challenge; a table judge sees General's and, from a
	// seat in its room, a sponsor's.
	roomID, visible := principal.RoomID, map[string]bool(nil)
	if member {
		seat, err := grade.SeatOf(ctx, s.db, principal.JudgeID, challenges)
		if err != nil {
			return nil, err
		}
		roomID, visible = "", grade.MemberScope(challenges, seat)
		if seat != nil {
			roomID = seat.RoomID
		}
	} else {
		visible = grade.GuestScope(challenges, principal.RoomChallengeID)
	}
	if roomID != "" {
		if res.Room, err = s.roomSummary(ctx, roomID, challenges); err != nil {
			return nil, err
		}
	}
	for _, c := range challenges {
		if visible[c.ID] {
			res.Challenges = append(res.Challenges, &queryv1.JudgingDeskServiceContextChallenge{
				Id: c.ID, Label: c.Label, ParentId: c.ParentID, IsGeneral: c.IsGeneral, IsGroup: c.IsGroup, Mode: modeOf(challenges, c),
			})
		}
	}
	return connect.NewResponse(res), nil
}

// SetGuestName is the guest name gate: it creates the guest's judge row and seats
// them in the room their QR code opened.
func (s *Service) SetGuestName(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceSetGuestNameRequest]) (*connect.Response[queryv1.JudgingDeskServiceSetGuestNameResponse], error) {
	principal, err := s.desk(ctx, req.Header(), req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	name, err := text("display_name", req.Msg.DisplayName, 80, "Enter your name.", "Keep your name under 80 characters.")
	if err != nil {
		return nil, err
	}
	if principal.Kind != judging.KindGuest {
		return nil, rpc.BadRequest("You are signed in as a judge, so there is no guest name to set.")
	}
	named, err := judging.NameGuest(ctx, s.db, principal, strings.Join(jstext.Fields(name), " "), rpc.Now())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingDeskServiceSetGuestNameResponse{JudgeId: named.JudgeID, DisplayName: named.DisplayName}), nil
}

// Rooms is the open rooms and tables to sit at. A guest sees only their own.
func (s *Service) Rooms(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceRoomsRequest]) (*connect.Response[queryv1.JudgingDeskServiceRoomsResponse], error) {
	hackathonID := req.Msg.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, false)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	challenges, err := q.GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	seat, err := grade.SeatOf(ctx, s.db, judge.JudgeID, challenges)
	if err != nil {
		return nil, err
	}
	track := ""
	if judge.Kind == judging.KindMember {
		found, err := q.DeskPreferredTrack(ctx, dbq.DeskPreferredTrackParams{UserID: judge.UserID, HackathonID: hackathonID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if found != nil {
			track = *found
		}
	}
	find := dbq.DeskRoomsParams{HackathonID: hackathonID}
	if judge.Kind == judging.KindGuest {
		find.OnlyRoom = &judge.RoomID
	}
	rows, err := q.DeskRooms(ctx, find)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingDeskServiceRoomsResponse{}
	if seat != nil {
		res.CurrentRoomId = &seat.RoomID
	}
	labels := labelOf(challenges)
	for _, row := range rows {
		room := roomOf(challenges, labels, row.ID, row.Name, row.Kind, row.BuildingName, row.ChallengeID)
		// The room serves the track the judge applied for, by its challenge or the
		// group that challenge sits in.
		if track != "" {
			names := []string{labels[row.ChallengeID]}
			if root := judging.RootOf(challenges, row.ChallengeID); root != nil {
				names = append(names, root.Label)
			}
			room.YourTrack = slices.ContainsFunc(names, func(label string) bool { return label != "" && judging.SameLabel(label, track) })
		}
		res.Rooms = append(res.Rooms, room)
	}
	return connect.NewResponse(res), nil
}

// JoinRoom seats a member judge at a room or table.
func (s *Service) JoinRoom(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceJoinRoomRequest]) (*connect.Response[queryv1.JudgingDeskServiceJoinRoomResponse], error) {
	hackathonID := req.Msg.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, true)
	if err != nil {
		return nil, err
	}
	if judge.Kind != judging.KindMember {
		return nil, rpc.Forbidden(guestsStay)
	}
	roomID, err := dbq.New(s.db).DeskOpenRoom(ctx, dbq.DeskOpenRoomParams{ID: req.Msg.RoomId, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That room or table is not open for judging. Pick another from the list.")
	}
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		return judging.SeatJudge(ctx, tx, judge.JudgeID, roomID, hackathonID, rpc.Now())
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingDeskServiceJoinRoomResponse{RoomId: roomID}), nil
}

// LeaveRoom ends a member judge's seat.
func (s *Service) LeaveRoom(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceLeaveRoomRequest]) (*connect.Response[queryv1.JudgingDeskServiceLeaveRoomResponse], error) {
	judge, err := s.judge(ctx, req.Header(), req.Msg.HackathonId, false)
	if err != nil {
		return nil, err
	}
	if judge.Kind != judging.KindMember {
		return nil, rpc.Forbidden(guestsStay)
	}
	closed, err := dbq.New(s.db).DeskLeaveRoom(ctx, dbq.DeskLeaveRoomParams{JudgeID: judge.JudgeID, At: rpc.Now()})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingDeskServiceLeaveRoomResponse{Left: closed > 0}), nil
}

// Heartbeat tells organizers the judge is still in the room. It is on the exit gate
// so a judge who was checked out can still call it, and for them it ends the seat
// instead of keeping it alive.
func (s *Service) Heartbeat(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceHeartbeatRequest]) (*connect.Response[queryv1.JudgingDeskServiceHeartbeatResponse], error) {
	judge, err := s.judge(ctx, req.Header(), req.Msg.HackathonId, false)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	checkedIn := judge.CheckedIn()
	var roomID string
	if checkedIn {
		roomID, err = q.DeskKeepSeat(ctx, dbq.DeskKeepSeatParams{JudgeID: judge.JudgeID, At: rpc.Now()})
	} else {
		_, err = q.DeskEndSeat(ctx, dbq.DeskEndSeatParams{JudgeID: judge.JudgeID, At: rpc.Now()})
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	res := &queryv1.JudgingDeskServiceHeartbeatResponse{}
	if roomID != "" {
		res.RoomId = &roomID
	}
	return connect.NewResponse(res), nil
}

// Announcements is the edition-wide message and the judge's room's, edition-wide
// first. Guests see only messages organizers marked for them.
func (s *Service) Announcements(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceAnnouncementsRequest]) (*connect.Response[queryv1.JudgingDeskServiceAnnouncementsResponse], error) {
	hackathonID := req.Msg.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, false)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	find := dbq.DeskAnnouncementsParams{HackathonID: hackathonID, GuestsOnly: judge.Kind == judging.KindGuest}
	if judge.Kind == judging.KindGuest {
		find.RoomID = &judge.RoomID
	} else {
		roomID, err := q.DeskSeatRoom(ctx, judge.JudgeID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			find.RoomID = &roomID
		}
	}
	rows, err := q.DeskAnnouncements(ctx, find)
	if err != nil {
		return nil, err
	}
	// The edition's message first, each group oldest first.
	slices.SortStableFunc(rows, func(a, b dbq.DeskAnnouncementsRow) int {
		return boolInt(a.RoomID != nil) - boolInt(b.RoomID != nil)
	})

	res := &queryv1.JudgingDeskServiceAnnouncementsResponse{}
	for _, row := range rows {
		res.Items = append(res.Items, &queryv1.JudgingDeskServiceAnnouncement{
			Id: row.ID, Message: row.Message, IsUrgent: row.IsUrgent, RoomId: row.RoomID, RoomName: row.RoomName, CreatedAt: rpc.TS(row.CreatedAt),
		})
	}
	return connect.NewResponse(res), nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
