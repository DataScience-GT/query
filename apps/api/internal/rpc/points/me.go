package points

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	domain "github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// myParticipant is the caller's own registration for the edition. Points belong
// to a registration, not to the account, so every read starts here and nothing
// takes a participant id from the client.
func (s *Service) myParticipant(ctx context.Context, hackathonID string) (dbq.PointsParticipantOfUserRow, error) {
	p, err := dbq.New(s.db).PointsParticipantOfUser(ctx, dbq.PointsParticipantOfUserParams{HackathonID: hackathonID, UserID: rpc.CallerFrom(ctx).ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return p, rpc.NotFound("You are not registered for this hackathon.")
	}
	return p, err
}

// assertAccepted refuses a pending, waitlisted or rejected registration, which has
// nothing to show yet.
func assertAccepted(p dbq.PointsParticipantOfUserRow) error {
	if p.RegistrationStatus != "approved" && p.RegistrationStatus != "checked_in" {
		return rpc.Forbidden("Points open once your registration is accepted.")
	}
	return nil
}

// acceptedParticipant is myParticipant, once accepted.
func (s *Service) acceptedParticipant(ctx context.Context, hackathonID string) (dbq.PointsParticipantOfUserRow, error) {
	p, err := s.myParticipant(ctx, hackathonID)
	if err != nil {
		return p, err
	}
	return p, assertAccepted(p)
}

// MySummary is the caller's balance and every row behind it. Staff names and void
// reasons stay on the staff side.
func (s *Service) MySummary(ctx context.Context, req *connect.Request[queryv1.PointsServiceMySummaryRequest]) (*connect.Response[queryv1.PointsServiceMySummaryResponse], error) {
	p, err := s.acceptedParticipant(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	ledger, err := s.readLedger(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	res := &queryv1.PointsServiceMySummaryResponse{CheckedIn: p.RegistrationStatus == "checked_in", Balance: balanceOf(ledger.Balance)}
	for _, r := range ledger.Attendance {
		var points int32
		if r.PointsAwarded != nil {
			points = *r.PointsAwarded
		}
		res.Events = append(res.Events, &queryv1.PointsServiceMyEvent{
			Id: r.ID, EventId: r.EventID, EventName: r.EventName, EventStartTime: rpc.TS(r.EventStartTime), CheckedInAt: rpc.TS(r.CheckedInAt),
			Points: points, Method: r.Method,
		})
	}
	for _, r := range ledger.Adjustments {
		res.Adjustments = append(res.Adjustments, &queryv1.PointsServiceMyAdjustment{Id: r.ID, Delta: r.Delta, Reason: r.Reason, CreatedAt: rpc.TS(r.CreatedAt)})
	}
	for _, r := range ledger.Purchases {
		res.Purchases = append(res.Purchases, &queryv1.PointsServiceMyPurchase{
			Id: r.ID, ItemName: r.ItemName, Quantity: r.Quantity, UnitPrice: r.UnitPrice, Total: r.Total, CreatedAt: rpc.TS(r.CreatedAt), VoidedAt: rpc.TSPtr(r.VoidedAt),
		})
	}
	return connect.NewResponse(res), nil
}

// MyLeaderboard is the top of the board and where the caller stands on it. Other
// hackers appear as "First L." with no ids.
func (s *Service) MyLeaderboard(ctx context.Context, req *connect.Request[queryv1.PointsServiceMyLeaderboardRequest]) (*connect.Response[queryv1.PointsServiceMyLeaderboardResponse], error) {
	m := req.Msg
	p, err := s.acceptedParticipant(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	ranked, err := domain.RankedLeaderboard(ctx, s.db, m.HackathonId)
	if err != nil {
		return nil, err
	}
	limit := 10
	if m.Limit != nil {
		limit = int(*m.Limit)
	}
	res := &queryv1.PointsServiceMyLeaderboardResponse{Ranked: rpc.N32(len(ranked))}
	for i, r := range ranked {
		if i < limit {
			res.Entries = append(res.Entries, &queryv1.PointsServiceMyLeaderboardEntry{
				Rank: rpc.N32(r.Rank), Name: domain.LeaderboardName(r.Name), Earned: r.Balance.Earned, IsMe: r.ID == p.ID,
			})
		}
		// Left out until the caller is checked in: only arrivals are ranked.
		if r.ID == p.ID {
			res.Me = &queryv1.PointsServiceMyRank{Rank: rpc.N32(r.Rank), Earned: r.Balance.Earned}
		}
	}
	return connect.NewResponse(res), nil
}

// MyStore is the store's status and pickup location for every accepted hacker; the
// catalog only once they are checked in and the organisers have revealed it.
func (s *Service) MyStore(ctx context.Context, req *connect.Request[queryv1.PointsServiceMyStoreRequest]) (*connect.Response[queryv1.PointsServiceMyStoreResponse], error) {
	m := req.Msg
	p, err := s.acceptedParticipant(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	settings, err := q.PointsStoreSettings(ctx, m.HackathonId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(hackathonNotFound)
	}
	if err != nil {
		return nil, err
	}
	visible, open, location := settingsOf(settings)
	checkedIn := p.RegistrationStatus == "checked_in"
	res := &queryv1.PointsServiceMyStoreResponse{CatalogVisible: visible, Open: open, Location: location, CheckedIn: checkedIn}
	if !checkedIn || !visible {
		return connect.NewResponse(res), nil
	}

	balance, err := domain.ReadBalance(ctx, s.db, p.ID)
	if err != nil {
		return nil, err
	}
	items, err := q.PointsCatalog(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	res.Available = &balance.Available
	for _, i := range items {
		res.Items = append(res.Items, &queryv1.PointsServiceMyStoreItem{
			Id: i.ID, Name: i.Name, Description: i.Description, Price: i.Price,
			// Shown only where somebody is counting.
			Stock: i.Stock, SoldOut: domain.IsSoldOut(domain.Stocked{Stock: i.Stock, SoldOut: i.SoldOut}),
			PointsShort: domain.Short(i.Price, balance.Available),
		})
	}
	return connect.NewResponse(res), nil
}

// MyCheckIn is self check-in with the code shown at the event. Every refusal says
// what to do instead, since the hacker is standing in a doorway reading it. A
// banned hacker who kept their registration could otherwise keep collecting
// points, so it stops at the ban gate; the reads above stay open.
func (s *Service) MyCheckIn(ctx context.Context, req *connect.Request[queryv1.PointsServiceMyCheckInRequest]) (*connect.Response[queryv1.PointsServiceMyCheckInResponse], error) {
	m := req.Msg
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	userID := rpc.CallerFrom(ctx).ID
	// There are 31^6 codes; this keeps anyone from walking the space. Per user,
	// because a whole venue shares one address.
	if shared := rpc.SharedFrom(ctx); shared != nil {
		if r := shared.Consume(ctx, "points-code:"+userID, ratelimit.Limit{Max: 10, Refill: 0.1}, 1); !r.Allowed {
			return nil, rpc.Refuse(connect.CodeResourceExhausted, fmt.Sprintf("Too many scans. Wait %d seconds, then scan the event QR again.", r.RetryAfter))
		}
	}

	code := domain.NormalizeCode(m.Code)
	if code == "" {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "That is not an event QR. Scan the QR on the event screen.")
	}
	p, err := s.myParticipant(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	// Before the code lookup, so somebody who is not here cannot use this to learn
	// which codes are live.
	if p.RegistrationStatus != "checked_in" {
		if p.RegistrationStatus == "approved" {
			return nil, rpc.Forbidden("Check in at the registration desk first. Event QR codes work once you have arrived.")
		}
		return nil, rpc.Forbidden("Only checked-in hackers can collect event points.")
	}

	event, err := dbq.New(s.db).PointsEventByCode(ctx, dbq.PointsEventByCodeParams{HackathonID: m.HackathonId, CheckInCode: &code})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That QR is not for an event at this hackathon. Scan the QR on the event screen.")
	}
	if err != nil {
		return nil, err
	}
	if !event.SelfCheckIn {
		return nil, rpc.Forbidden(fmt.Sprintf("%s is not taking QR check-ins right now. Ask staff at the door to check you in.", event.Name))
	}
	at := time.Now()
	switch domain.SelfCheckInWindow(event.StartTime, event.EndTime, at) {
	case domain.WindowEarly:
		return nil, rpc.Forbidden(fmt.Sprintf("Check-in for %s opens 15 minutes before it starts.", event.Name))
	case domain.WindowEnded:
		return nil, rpc.Forbidden(fmt.Sprintf("%s has ended, so its QR no longer works.", event.Name))
	}

	// A refusal for the check-in rules is recorded for organisers, on the pool and
	// outside the transaction it rolled back. The hacker sees only the refusal.
	var pointsAwarded int32
	err = checkin.FlaggingRuleBreaks(ctx, s.db, m.HackathonId, func() error {
		var err error
		pointsAwarded, err = domain.RecordEventAttendance(ctx, s.db, at, domain.Attempt{
			Event:       domain.Event{ID: event.ID, Name: event.Name, Type: event.Type, Start: event.StartTime, End: event.EndTime, Points: event.Points},
			Participant: domain.ParticipantRef{ID: p.ID, Name: "You"},
			Method:      domain.MethodCode,
			ActorID:     userID,
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	// The public schedule shows how many people came.
	rpc.CacheFrom(ctx).Delete(eventsKey(m.HackathonId))
	return connect.NewResponse(&queryv1.PointsServiceMyCheckInResponse{EventName: event.Name, PointsAwarded: pointsAwarded}), nil
}
