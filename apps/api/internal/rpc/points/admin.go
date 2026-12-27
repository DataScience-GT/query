package points

import (
	"cmp"
	"context"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	domain "github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
)

const notRegistered = "That person is not registered for this hackathon."

// AdminAdjust adds or takes away points by hand. The participant is locked the way
// a purchase locks it, so a deduction and a purchase for the same person are
// decided one after the other.
func (s *Service) AdminAdjust(ctx context.Context, req *connect.Request[queryv1.PointsServiceAdminAdjustRequest]) (*connect.Response[queryv1.PointsServiceAdminAdjustResponse], error) {
	m := req.Msg
	var form initiative.Form
	reason := form.Text("reason", m.Reason, 1, 300, "Say why, so the hacker can see it on their history")
	if err := form.Err(); err != nil {
		return nil, err
	}
	actor := rpc.CallerFrom(ctx).ID

	var adjustment dbq.HackathonPointAdjustment
	var balance domain.Balance
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		id, err := q.PointsLockParticipant(ctx, dbq.PointsLockParticipantParams{ID: m.ParticipantId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound(notRegistered)
		}
		if err != nil {
			return err
		}
		if adjustment, err = q.PointsInsertAdjustment(ctx, dbq.PointsInsertAdjustmentParams{
			HackathonID: m.HackathonId, ParticipantID: id, Delta: m.Delta, Reason: reason, ActorID: &actor,
		}); err != nil {
			return err
		}
		balance, err = domain.ReadBalance(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}

	severity := dbq.SecuritySeverityInfo
	if m.Delta < 0 {
		severity = dbq.SecuritySeverityWarn
	}
	s.record(ctx, audit.Entry{UserID: actor, Action: "points.adjust", ResourceID: m.ParticipantId, Severity: severity, Metadata: map[string]any{
		"hackathonId": m.HackathonId, "adjustmentId": adjustment.ID, "delta": m.Delta, "reason": reason,
	}})
	return connect.NewResponse(&queryv1.PointsServiceAdminAdjustResponse{
		Adjustment: &queryv1.PointsServiceAdjustment{
			Id: adjustment.ID, HackathonId: adjustment.HackathonID, ParticipantId: adjustment.ParticipantID,
			Delta: adjustment.Delta, Reason: adjustment.Reason, ActorId: adjustment.ActorID, CreatedAt: rpc.TS(adjustment.CreatedAt),
		},
		Balance: balanceOf(balance),
	}), nil
}

// unnamed stands for a person whose only name is an address.
const unnamed = "Unnamed"

// AdminLedger is everything behind one person's balance, with the names of the
// staff who made each row.
func (s *Service) AdminLedger(ctx context.Context, req *connect.Request[queryv1.PointsServiceAdminLedgerRequest]) (*connect.Response[queryv1.PointsServiceAdminLedgerResponse], error) {
	m := req.Msg
	p, err := dbq.New(s.db).PointsParticipant(ctx, dbq.PointsParticipantParams{ID: m.ParticipantId, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(notRegistered)
	}
	if err != nil {
		return nil, err
	}
	ledger, err := s.readLedger(ctx, p.ID)
	if err != nil {
		return nil, err
	}

	var ids []string
	for _, r := range ledger.Attendance {
		if r.CheckedInByID != nil {
			ids = append(ids, *r.CheckedInByID)
		}
	}
	for _, r := range ledger.Adjustments {
		if r.ActorID != nil {
			ids = append(ids, *r.ActorID)
		}
	}
	for _, r := range ledger.Purchases {
		if r.ActorID != nil {
			ids = append(ids, *r.ActorID)
		}
		if r.VoidedByID != nil {
			ids = append(ids, *r.VoidedByID)
		}
	}
	// A bug tester gets the ledger without anyone's address.
	blind := rpc.IsBugTester(ctx)
	names := map[string]string{}
	if len(ids) > 0 {
		actors, err := dbq.New(s.db).PointsUserNames(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, a := range actors {
			names[a.ID] = a.Email
			if a.Name != nil && *a.Name != "" {
				names[a.ID] = *a.Name
			}
			if blind {
				names[a.ID] = cmp.Or(rpc.HideAddress(names[a.ID]), unnamed)
			}
		}
	}
	nameOf := func(id *string) *string {
		if id == nil {
			return nil
		}
		if name, ok := names[*id]; ok {
			return &name
		}
		return nil
	}

	res := &queryv1.PointsServiceAdminLedgerResponse{
		Participant: &queryv1.PointsServiceLedgerParticipant{
			Id: p.ID, Name: fullName(p.FirstName, p.LastName, p.AccountName, p.Email), Email: p.Email, RegistrationStatus: p.RegistrationStatus,
		},
		Balance: balanceOf(ledger.Balance),
	}
	if blind {
		res.Participant.Email, res.Participant.Name = "", cmp.Or(rpc.HideAddress(res.Participant.Name), unnamed)
	}
	for _, r := range ledger.Attendance {
		res.Attendance = append(res.Attendance, &queryv1.PointsServiceLedgerAttendance{
			Id: r.ID, EventId: r.EventID, EventName: r.EventName, EventStartTime: rpc.TS(r.EventStartTime), CheckedInAt: rpc.TS(r.CheckedInAt),
			PointsAwarded: r.PointsAwarded, Method: r.Method, CheckedInById: r.CheckedInByID, CheckedInByName: nameOf(r.CheckedInByID),
		})
	}
	for _, r := range ledger.Adjustments {
		res.Adjustments = append(res.Adjustments, &queryv1.PointsServiceLedgerAdjustment{
			Id: r.ID, Delta: r.Delta, Reason: r.Reason, ActorId: r.ActorID, CreatedAt: rpc.TS(r.CreatedAt), ActorName: nameOf(r.ActorID),
		})
	}
	for _, r := range ledger.Purchases {
		res.Purchases = append(res.Purchases, &queryv1.PointsServiceLedgerPurchase{
			Id: r.ID, ItemName: r.ItemName, UnitPrice: r.UnitPrice, Quantity: r.Quantity, Total: r.Total, ActorId: r.ActorID,
			CreatedAt: rpc.TS(r.CreatedAt), VoidedAt: rpc.TSPtr(r.VoidedAt), VoidedById: r.VoidedByID, VoidReason: r.VoidReason, Restocked: r.Restocked,
			ActorName: nameOf(r.ActorID), VoidedByName: nameOf(r.VoidedByID),
		})
	}
	return connect.NewResponse(res), nil
}

// AdminLeaderboard is the whole board with full names and spending.
func (s *Service) AdminLeaderboard(ctx context.Context, req *connect.Request[queryv1.PointsServiceAdminLeaderboardRequest]) (*connect.Response[queryv1.PointsServiceAdminLeaderboardResponse], error) {
	ranked, err := domain.RankedLeaderboard(ctx, s.db, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.PointsServiceAdminLeaderboardEntry, len(ranked))
	for i, r := range ranked {
		items[i] = &queryv1.PointsServiceAdminLeaderboardEntry{
			Rank: rpc.N32(r.Rank), ParticipantId: r.ID, Name: domain.FullName(r.Name, r.Email), Email: r.Email,
			Earned: r.Balance.Earned, Spent: r.Balance.Spent, Available: r.Balance.Available,
		}
		if rpc.IsBugTester(ctx) {
			items[i].Email, items[i].Name = "", cmp.Or(rpc.HideAddress(items[i].Name), unnamed)
		}
	}
	return connect.NewResponse(&queryv1.PointsServiceAdminLeaderboardResponse{Items: items}), nil
}

// AdminAttendance is how each event's check-ins arrived and what they paid out.
func (s *Service) AdminAttendance(ctx context.Context, req *connect.Request[queryv1.PointsServiceAdminAttendanceRequest]) (*connect.Response[queryv1.PointsServiceAdminAttendanceResponse], error) {
	rows, err := dbq.New(s.db).PointsEventAttendanceReport(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.PointsServiceEventAttendance, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.PointsServiceEventAttendance{
			EventId: r.EventID, Name: r.Name, Type: r.Type, StartTime: rpc.TS(r.StartTime), EndTime: rpc.TS(r.EndTime), Points: r.Points,
			SelfCheckIn: r.SelfCheckIn, HasCode: r.HasCode, Total: r.Total, ByScan: r.ByScan, ByCode: r.ByCode, ByManual: r.ByManual,
			PointsAwarded: r.PointsAwarded,
		}
	}
	return connect.NewResponse(&queryv1.PointsServiceAdminAttendanceResponse{Items: items}), nil
}
