// Package team serves query.v1.TeamService: forming a team during an edition,
// handing in a project, and reading both back.
package team

import (
	"cmp"
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Service is query.v1.TeamService.
type Service struct {
	pool *pgxpool.Pool
	q    *dbq.Queries
	now  func() time.Time
}

// New reads and writes through pool.
func New(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool, q: dbq.New(pool), now: time.Now}
}

// defaultMaxMembers is a team's size when the request names none.
const defaultMaxMembers = 4

// CreateTeam makes a team with the caller as captain.
func (s *Service) CreateTeam(ctx context.Context, req *connect.Request[queryv1.TeamServiceCreateTeamRequest]) (*connect.Response[queryv1.TeamServiceCreateTeamResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	if _, err := s.checkTeamEditWindow(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	var team dbq.HackathonTeam
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Read inside the transaction so a double submit cannot both see no team.
		p, err := participant(ctx, q, m.HackathonId)
		if err != nil {
			return err
		}
		if err := checkAdmitted(p.RegistrationStatus); err != nil {
			return err
		}
		if p.TeamID != nil {
			return rpc.Conflict("You are already in a team for this hackathon.")
		}
		if err := requireNoLiveSoloSubmission(ctx, q, m.HackathonId, p.ID); err != nil {
			return err
		}
		team, err = q.TeamInsert(ctx, dbq.TeamInsertParams{
			HackathonID: m.HackathonId, Name: m.Name, Description: m.Description,
			CaptainID: rpc.CallerFrom(ctx).ID, MaxMembers: cmp.Or(m.GetMaxMembers(), defaultMaxMembers),
		})
		if err != nil {
			return err
		}
		// team_id IS NULL settles the race: the loser matches no row and rolls back the
		// team it just inserted.
		claimed, err := q.TeamClaimSeat(ctx, dbq.TeamClaimSeatParams{ID: p.ID, TeamID: team.ID})
		if err != nil {
			return err
		}
		if claimed == 0 {
			return seatRefused(ctx, q, m.HackathonId, "You are already in a team for this hackathon.")
		}
		return nil
	})
	if err != nil {
		return nil, failed("create team", err)
	}
	return connect.NewResponse(&queryv1.TeamServiceCreateTeamResponse{
		Id: team.ID, HackathonId: team.HackathonID, Name: team.Name, Description: team.Description,
		MaxMembers: team.MaxMembers, CaptainId: team.CaptainID, IsOpen: team.IsOpen,
		CreatedAt: rpc.TS(team.CreatedAt), UpdatedAt: rpc.TS(team.UpdatedAt),
	}), nil
}

// JoinTeam takes a seat on an open team that has room.
func (s *Service) JoinTeam(ctx context.Context, req *connect.Request[queryv1.TeamServiceJoinTeamRequest]) (*connect.Response[queryv1.TeamServiceJoinTeamResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	if _, err := s.checkTeamEditWindow(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		p, err := participant(ctx, q, m.HackathonId)
		if err != nil {
			return err
		}
		if err := checkAdmitted(p.RegistrationStatus); err != nil {
			return err
		}
		if p.TeamID != nil {
			return rpc.Conflict("You are already in a team.")
		}
		if err := requireNoLiveSoloSubmission(ctx, q, m.HackathonId, p.ID); err != nil {
			return err
		}
		// Locked, so two joiners cannot both count the last seat as free.
		team, err := q.TeamLock(ctx, dbq.TeamLockParams{ID: m.TeamId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Team not found.")
		}
		if err != nil {
			return err
		}
		if !team.IsOpen {
			return rpc.Forbidden("This team is closed.")
		}
		if n, err := q.TeamCountMembers(ctx, team.ID); err != nil {
			return err
		} else if n >= team.MaxMembers {
			return rpc.Forbidden("This team is full.")
		}
		// team_id IS NULL carries the check above into the write, so a racing join
		// loses here instead of moving the user off the team it seated.
		joined, err := q.TeamClaimSeat(ctx, dbq.TeamClaimSeatParams{ID: p.ID, TeamID: team.ID})
		if err != nil {
			return err
		}
		if joined == 0 {
			return seatRefused(ctx, q, m.HackathonId, "You are already in a team.")
		}
		return nil
	})
	if err != nil {
		return nil, failed("join team", err)
	}
	return connect.NewResponse(&queryv1.TeamServiceJoinTeamResponse{Success: true}), nil
}

// LeaveTeam gives up the caller's seat. The captain of a team with nobody else
// disbands it. Rosters lock earlier than the team window closes.
func (s *Service) LeaveTeam(ctx context.Context, req *connect.Request[queryv1.TeamServiceLeaveTeamRequest]) (*connect.Response[queryv1.TeamServiceLeaveTeamResponse], error) {
	m := req.Msg
	w, err := s.checkTeamEditWindow(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if !w.canLeave {
		return nil, rpc.Forbidden("Teams are locked. You cannot leave a team within 12 hours of the project deadline.")
	}
	userID := rpc.CallerFrom(ctx).ID
	p, err := s.q.TeamParticipant(ctx, dbq.TeamParticipantParams{HackathonID: m.HackathonId, UserID: userID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if errors.Is(err, pgx.ErrNoRows) || p.TeamID == nil {
		return nil, rpc.NotFound("You are not in a team.")
	}

	var message *string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Locked, so the member count below is current: a join commits its seat under
		// this row's lock, and deleting the team around a join still in flight dropped
		// that member silently.
		team, err := q.TeamLock(ctx, dbq.TeamLockParams{ID: *p.TeamID, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Team not found.")
		}
		if err != nil {
			return err
		}
		if team.CaptainID != userID {
			// Give up the seat. A second Leave matches no row and is a no-op.
			return q.TeamGiveUpSeat(ctx, dbq.TeamGiveUpSeatParams{ID: p.ID, TeamID: team.ID})
		}
		n, err := q.TeamCountMembers(ctx, team.ID)
		if err != nil {
			return err
		}
		if n > 1 {
			// Names only what exists. There is no ownership transfer, and telling a
			// stuck captain to do something the product cannot do leaves them no move.
			return rpc.Forbidden("The captain cannot leave a team that still has other members. Disband the team, or ask a teammate to leave first.")
		}
		if err := requireWithdrawnTeamProject(ctx, q, team, "leave"); err != nil {
			return err
		}
		done := "Team disbanded."
		message = &done
		return deleteTeam(ctx, q, team)
	})
	if err != nil {
		return nil, failed("leave team", err)
	}
	return connect.NewResponse(&queryv1.TeamServiceLeaveTeamResponse{Success: true, Message: message}), nil
}

// requireWithdrawnTeamProject: disbanding takes the team's project with it, so a
// submission has to be withdrawn deliberately, not as a side effect.
func requireWithdrawnTeamProject(ctx context.Context, q *dbq.Queries, team dbq.HackathonTeam, action string) error {
	project, err := q.TeamProject(ctx, dbq.TeamProjectParams{HackathonID: team.HackathonID, TeamID: team.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if project.Status != "draft" {
		return rpc.Forbidden("Your team has a submitted project. It must be withdrawn before you can " + action + ".")
	}
	return nil
}

// deleteTeam removes a team and its project. The foreign key on a participant's
// team sets it to null, so every seat is free again.
func deleteTeam(ctx context.Context, q *dbq.Queries, team dbq.HackathonTeam) error {
	if err := q.TeamDeleteProjects(ctx, team.ID); err != nil {
		return err
	}
	return q.TeamDelete(ctx, team.ID)
}

// DisbandTeam deletes a team, for its captain. It empties a roster just as leaving
// does, so it shuts at the same lock.
func (s *Service) DisbandTeam(ctx context.Context, req *connect.Request[queryv1.TeamServiceDisbandTeamRequest]) (*connect.Response[queryv1.TeamServiceDisbandTeamResponse], error) {
	m := req.Msg
	w, err := s.checkTeamEditWindow(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if !w.canLeave {
		return nil, rpc.Forbidden("Teams are locked. You cannot disband a team within 12 hours of the project deadline.")
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// The lock a join's seat claim also takes: a join still in flight finishes first
		// or finds no team, instead of landing on a deleted one.
		team, err := q.TeamLock(ctx, dbq.TeamLockParams{ID: m.TeamId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Team not found.")
		}
		if err != nil {
			return err
		}
		seated, err := holdsSeat(ctx, q, m.HackathonId, team.ID)
		if err != nil {
			return err
		}
		if !seated || team.CaptainID != rpc.CallerFrom(ctx).ID {
			return rpc.Forbidden("Only the captain can disband the team.")
		}
		if err := requireWithdrawnTeamProject(ctx, q, team, "disband the team"); err != nil {
			return err
		}
		return deleteTeam(ctx, q, team)
	})
	if err != nil {
		return nil, failed("disband team", err)
	}
	return connect.NewResponse(&queryv1.TeamServiceDisbandTeamResponse{Success: true}), nil
}

// SetOpen lets the captain stop new joins without disbanding. JoinTeam already
// refuses a closed team; this is the only writer of the flag.
func (s *Service) SetOpen(ctx context.Context, req *connect.Request[queryv1.TeamServiceSetOpenRequest]) (*connect.Response[queryv1.TeamServiceSetOpenResponse], error) {
	m := req.Msg
	if _, err := s.checkTeamEditWindow(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Locked, so a rejection that closes the team cannot land between the check
		// and the write.
		team, err := q.TeamLock(ctx, dbq.TeamLockParams{ID: m.TeamId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Team not found.")
		}
		if err != nil {
			return err
		}
		seated, err := holdsSeat(ctx, q, m.HackathonId, team.ID)
		if err != nil {
			return err
		}
		if !seated || team.CaptainID != rpc.CallerFrom(ctx).ID {
			return rpc.Forbidden("Only the captain can open or close the team.")
		}
		return q.TeamSetOpen(ctx, dbq.TeamSetOpenParams{ID: team.ID, IsOpen: m.IsOpen, Now: jstime.Millis(s.now())})
	})
	if err != nil {
		return nil, failed("update team", err)
	}
	// Not under the evicts the other writes declare: the namespace pattern would
	// sweep team:* and leave the cached roster list showing the old flag.
	rpc.CacheFrom(ctx).Delete(teamsKey(m.HackathonId))
	return connect.NewResponse(&queryv1.TeamServiceSetOpenResponse{Success: true}), nil
}
