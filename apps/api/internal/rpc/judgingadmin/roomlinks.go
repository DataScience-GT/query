package judgingadmin

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/intake"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// GenerateRoomLink issues the room's QR link, retiring the old one and signing out the
// guests who came in through it. The first link locks the project list.
func (s *Service) GenerateRoomLink(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceGenerateRoomLinkRequest]) (*connect.Response[queryv1.JudgingAdminServiceGenerateRoomLinkResponse], error) {
	signer, err := judging.NewSigner(s.getenv("AUTH_SECRET"))
	if err != nil {
		return nil, err
	}
	var room dbq.JudgingRoom
	var issued judging.IssuedLink
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if room, err = intake.LockRoom(ctx, tx, req.Msg.RoomId); err != nil {
			return err
		}
		if room.ArchivedAt != nil {
			return rpc.BadRequest("Unarchive the room before giving it a QR link.")
		}
		issued, err = judging.IssueRoomLink(ctx, tx, room.ID, room.HackathonID, userID(ctx), s.clock())
		return err
	})
	if err != nil {
		return nil, err
	}

	severity := dbq.SecuritySeverityInfo
	if issued.Revoked.Sessions > 0 {
		severity = dbq.SecuritySeverityWarn
	}
	s.record(ctx, "judging.generateRoomLink", room.ID, severity, map[string]any{
		"hackathonId": room.HackathonID, "replaced": issued.Revoked.Links, "guestsSignedOut": issued.Revoked.Sessions,
	})
	return connect.NewResponse(&queryv1.JudgingAdminServiceGenerateRoomLinkResponse{
		LinkId: issued.ID, CreatedAt: rpc.TS(issued.CreatedAt), Url: signer.RoomLinkURL(issued.ID, judging.PortalOrigin(siteURL(s.getenv))),
		Replaced: issued.Revoked.Links > 0, GuestsSignedOut: rpc.N32(issued.Revoked.Sessions),
	}), nil
}

// GenerateRoomLinks issues a QR link to each listed room or table that has none, so a
// hall's tables need not be linked one at a time. One with a live link keeps it, so no
// printed code stops working. The first link locks the project list.
func (s *Service) GenerateRoomLinks(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceGenerateRoomLinksRequest]) (*connect.Response[queryv1.JudgingAdminServiceGenerateRoomLinksResponse], error) {
	m := req.Msg
	var issued int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := intake.LockEdition(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		rooms, err := dbq.New(tx).JudgingAdminRoomsWithoutLink(ctx, dbq.JudgingAdminRoomsWithoutLinkParams{HackathonID: m.HackathonId, RoomIds: m.RoomIds})
		if err != nil {
			return err
		}
		now := s.clock()
		for _, room := range rooms {
			if _, err := judging.IssueRoomLink(ctx, tx, room.ID, room.HackathonID, userID(ctx), now); err != nil {
				return err
			}
		}
		issued = len(rooms)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if issued > 0 {
		s.record(ctx, "judging.generateRoomLinks", m.HackathonId, "", map[string]any{"issued": issued})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceGenerateRoomLinksResponse{Issued: rpc.N32(issued)}), nil
}

// AdmitGuest lets a guest judge in. The room's code is posted on its door, so anyone
// can scan it and give a name; a guest cannot judge until an organizer says this
// person is who they should be. Saying it twice changes nothing.
func (s *Service) AdmitGuest(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceAdmitGuestRequest]) (*connect.Response[queryv1.JudgingAdminServiceAdmitGuestResponse], error) {
	now := s.clock()
	var admitted dbq.JudgingAdminGuestAdmitRow
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		admitted, err = dbq.New(tx).JudgingAdminGuestAdmit(ctx, dbq.JudgingAdminGuestAdmitParams{ID: req.Msg.SessionId, UserID: new(userID(ctx)), Now: now})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("That guest's session has ended. Ask them to scan the room's code again.")
		}
		// The seat a named guest was held back from. One not yet named takes theirs when
		// they give a name.
		if err == nil && admitted.JudgeID != nil {
			err = judging.SeatJudge(ctx, tx, *admitted.JudgeID, admitted.RoomID, admitted.HackathonID, now)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, "judging.admitGuest", admitted.ID, "", map[string]any{
		"hackathonId": admitted.HackathonID, "roomId": admitted.RoomID, "judgeId": admitted.JudgeID,
	})
	return connect.NewResponse(&queryv1.JudgingAdminServiceAdmitGuestResponse{SessionId: admitted.ID}), nil
}

// RevokeRoomLink retires the room's QR link and signs out its guest judges.
func (s *Service) RevokeRoomLink(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceRevokeRoomLinkRequest]) (*connect.Response[queryv1.JudgingAdminServiceRevokeRoomLinkResponse], error) {
	var room dbq.JudgingRoom
	var revoked judging.RevokedAccess
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if room, err = intake.LockRoom(ctx, tx, req.Msg.RoomId); err != nil {
			return err
		}
		revoked, err = judging.RevokeRoomAccess(ctx, tx, room.HackathonID, &room.ID, new(userID(ctx)), s.clock())
		return err
	})
	if err != nil {
		return nil, err
	}
	if revoked.Links+revoked.Sessions > 0 {
		s.record(ctx, "judging.revokeRoomLink", room.ID, dbq.SecuritySeverityWarn, map[string]any{
			"hackathonId": room.HackathonID, "links": revoked.Links, "guestsSignedOut": revoked.Sessions,
		})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceRevokeRoomLinkResponse{Revoked: revoked.Links > 0, GuestsSignedOut: rpc.N32(revoked.Sessions)}), nil
}
