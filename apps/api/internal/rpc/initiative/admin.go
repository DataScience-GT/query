package initiative

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// ListProposals is the review queue, oldest first.
func (s *Service) ListProposals(ctx context.Context, _ *connect.Request[queryv1.InitiativeServiceListProposalsRequest]) (*connect.Response[queryv1.InitiativeServiceListProposalsResponse], error) {
	rows, err := dbq.New(s.db).InitiativeListProposals(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.InitiativeServiceQueuedProposal, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.InitiativeServiceQueuedProposal{
			Id: r.ID, Title: r.Title, Summary: r.Summary, Description: r.Description, Commitment: r.Commitment,
			MaxMembers: r.MaxMembers, Status: r.Status, CreatedAt: rpc.TS(r.CreatedAt),
			ProposerId: r.ProposerID, ProposerName: r.ProposerName, ProposerEmail: r.ProposerEmail,
		}
		if rpc.IsBugTester(ctx) {
			items[i].ProposerEmail, items[i].ProposerName = "", rpc.HideAddressPtr(items[i].ProposerName)
		}
	}
	return connect.NewResponse(&queryv1.InitiativeServiceListProposalsResponse{Items: items}), nil
}

// ReviewProposal approves or declines a proposal. Approving does two things at
// once, so they share a transaction: the initiative becomes a draft and the
// proposer becomes a project leader. Doing only the first leaves somebody owning
// an initiative they cannot reach.
func (s *Service) ReviewProposal(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceReviewProposalRequest]) (*connect.Response[queryv1.InitiativeServiceReviewProposalResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	f := &Form{}
	note := f.Optional("note", m.Note, 1000)
	if err := f.Err(); err != nil {
		return nil, err
	}
	approve := m.Decision == "approve"
	var proposerID, proposerEmail, title string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		proposal, err := q.InitiativeByID(ctx, m.Id)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Proposal not found.")
		}
		if err != nil {
			return err
		}
		if proposal.Status != "proposed" {
			return rpc.BadRequest("That proposal has already been reviewed.")
		}
		status, reviewedAt := "declined", rpc.Now()
		if approve {
			status = "draft"
		}
		// Status is in the UPDATE's WHERE too: two admins deciding at once both pass
		// the read above, and only one of them may apply.
		_, err = q.InitiativeReview(ctx, dbq.InitiativeReviewParams{
			ID: proposal.ID, Status: status, ReviewedAt: &reviewedAt, ReviewedByID: &c.ID, ReviewNote: note,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.BadRequest("That proposal has already been reviewed.")
		}
		if err != nil {
			return err
		}
		if approve {
			if err := appoint(ctx, q, proposal.LeaderUserID, c.ID, reviewedAt); err != nil {
				return err
			}
		}
		user, err := q.UserEmailName(ctx, proposal.LeaderUserID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		proposerID, proposerEmail, title = proposal.LeaderUserID, user.Email, proposal.Title
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Outside the transaction: the role gate and the sidebar both cache, and
	// evicting before commit would let a concurrent read re-warm the old answer.
	if approve {
		forgetLeader(ctx, proposerID)
	}
	// Also outside, and best-effort: the decision is made either way.
	if proposerEmail != "" {
		e := mail.InitiativeDecisionParams{To: proposerEmail, InitiativeTitle: title, Accepted: approve, Kind: "proposal"}
		if note != nil {
			e.Note = *note
		}
		s.send(ctx, mail.InitiativeDecision(e))
	}
	return connect.NewResponse(&queryv1.InitiativeServiceReviewProposalResponse{Id: m.Id, Decision: m.Decision}), nil
}

// appoint makes userID a project leader. Re-approving somebody whose role was
// revoked restores it rather than colliding with the unique index.
func appoint(ctx context.Context, q *dbq.Queries, userID, by string, at time.Time) error {
	existing, err := q.InitiativeLeaderByUser(ctx, userID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return q.InitiativeLeaderInsert(ctx, dbq.InitiativeLeaderInsertParams{UserID: userID, AppointedBy: &by})
	case err != nil:
		return err
	case !existing.IsActive:
		return q.InitiativeLeaderSetActive(ctx, dbq.InitiativeLeaderSetActiveParams{ID: existing.ID, IsActive: true, UpdatedAt: at})
	}
	return nil
}

// ListLeaders is every project leader, active or revoked.
func (s *Service) ListLeaders(ctx context.Context, _ *connect.Request[queryv1.InitiativeServiceListLeadersRequest]) (*connect.Response[queryv1.InitiativeServiceListLeadersResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	rows, err := dbq.New(s.db).InitiativeListLeaders(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.InitiativeServiceLeader, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.InitiativeServiceLeader{
			Id: r.ID, UserId: r.UserID, Name: r.Name, Email: r.Email, Image: r.Image,
			IsActive: r.IsActive, CreatedAt: rpc.TS(r.CreatedAt),
		}
	}
	return connect.NewResponse(&queryv1.InitiativeServiceListLeadersResponse{Items: items}), nil
}

// SetLeader appoints or revokes a leader. The row is kept on a revoke, so an
// appointment stays on the record.
func (s *Service) SetLeader(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceSetLeaderRequest]) (*connect.Response[queryv1.InitiativeServiceSetLeaderResponse], error) {
	m := req.Msg
	q := dbq.New(s.db)
	if _, err := q.UserEmailName(ctx, m.UserId); errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("User not found")
	} else if err != nil {
		return nil, err
	}
	existing, err := q.InitiativeLeaderByUser(ctx, m.UserId)
	switch {
	case err == nil:
		err = q.InitiativeLeaderSetActive(ctx, dbq.InitiativeLeaderSetActiveParams{ID: existing.ID, IsActive: m.IsLeader, UpdatedAt: rpc.Now()})
	case errors.Is(err, pgx.ErrNoRows) && m.IsLeader:
		by := rpc.CallerFrom(ctx).ID
		err = q.InitiativeLeaderInsert(ctx, dbq.InitiativeLeaderInsertParams{UserID: m.UserId, AppointedBy: &by})
	case errors.Is(err, pgx.ErrNoRows):
		err = nil
	}
	if err != nil {
		return nil, err
	}
	// The gate caches for a minute and the sidebar reads the portal context; both
	// have to go or the change does not show until they lapse.
	forgetLeader(ctx, m.UserId)
	return connect.NewResponse(&queryv1.InitiativeServiceSetLeaderResponse{UserId: m.UserId, IsLeader: m.IsLeader}), nil
}
