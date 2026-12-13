package judgingadmin

import (
	"context"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging/intake"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
)

// Each reset takes the hackathon's name typed out. The rules and the rows are
// intake's; this checks the typed name is there at all and writes the audit row.

// confirmation is the typed name: one to 255 characters once trimmed.
func confirmation(typed string) (string, error) {
	var form initiative.Form
	name := form.Text("confirmation", typed, 1, 255, "")
	return name, form.Err()
}

// DropEvaluations removes every evaluation, draft and computed placing.
func (s *Service) DropEvaluations(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceDropEvaluationsRequest]) (*connect.Response[queryv1.JudgingAdminServiceDropEvaluationsResponse], error) {
	id := req.Msg.HackathonId
	typed, err := confirmation(req.Msg.Confirmation)
	if err != nil {
		return nil, err
	}
	out, err := intake.DropEvaluations(ctx, s.pool, id, typed)
	if err != nil {
		return nil, err
	}
	evictResults(ctx, id)
	s.record(ctx, "judging.dropEvaluations", id, dbq.SecuritySeverityCritical, map[string]any{
		"evaluations": out.Evaluations, "drafts": out.Drafts, "placements": out.Placements,
	})
	return connect.NewResponse(&queryv1.JudgingAdminServiceDropEvaluationsResponse{
		Evaluations: rpc.N32(out.Evaluations), Drafts: rpc.N32(out.Drafts), Placements: rpc.N32(out.Placements),
	}), nil
}

// ResetProjects removes every project, from both sources, and the challenges they brought.
func (s *Service) ResetProjects(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceResetProjectsRequest]) (*connect.Response[queryv1.JudgingAdminServiceResetProjectsResponse], error) {
	id := req.Msg.HackathonId
	typed, err := confirmation(req.Msg.Confirmation)
	if err != nil {
		return nil, err
	}
	out, err := intake.ResetProjects(ctx, s.pool, id, typed, s.now())
	if err != nil {
		return nil, err
	}
	evictResults(ctx, id)
	s.record(ctx, "judging.resetProjects", id, dbq.SecuritySeverityCritical, map[string]any{"entries": out.Entries, "challenges": out.Challenges})
	return connect.NewResponse(&queryv1.JudgingAdminServiceResetProjectsResponse{Entries: rpc.N32(out.Entries), Challenges: rpc.N32(out.Challenges)}), nil
}

// DropRooms removes every room and announcement. Buildings stay for the next set of rooms.
func (s *Service) DropRooms(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceDropRoomsRequest]) (*connect.Response[queryv1.JudgingAdminServiceDropRoomsResponse], error) {
	id := req.Msg.HackathonId
	typed, err := confirmation(req.Msg.Confirmation)
	if err != nil {
		return nil, err
	}
	out, err := intake.DropRooms(ctx, s.pool, id, typed)
	if err != nil {
		return nil, err
	}
	s.record(ctx, "judging.dropRooms", id, dbq.SecuritySeverityCritical, map[string]any{"rooms": out.Rooms, "announcements": out.Announcements})
	return connect.NewResponse(&queryv1.JudgingAdminServiceDropRoomsResponse{Rooms: rpc.N32(out.Rooms), Announcements: rpc.N32(out.Announcements)}), nil
}

// ResetSetup puts the challenge tree and rubric back to how a new edition starts.
func (s *Service) ResetSetup(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceResetSetupRequest]) (*connect.Response[queryv1.JudgingAdminServiceResetSetupResponse], error) {
	id := req.Msg.HackathonId
	typed, err := confirmation(req.Msg.Confirmation)
	if err != nil {
		return nil, err
	}
	out, err := intake.ResetSetup(ctx, s.pool, id, typed, s.now())
	if err != nil {
		return nil, err
	}
	s.record(ctx, "judging.resetSetup", id, dbq.SecuritySeverityCritical, map[string]any{"groups": out.Groups, "rubricItems": out.RubricItems})
	return connect.NewResponse(&queryv1.JudgingAdminServiceResetSetupResponse{Groups: rpc.N32(out.Groups), RubricItems: rpc.N32(out.RubricItems)}), nil
}

// ResetLaunch undoes what hackers were shown and what they claimed.
func (s *Service) ResetLaunch(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceResetLaunchRequest]) (*connect.Response[queryv1.JudgingAdminServiceResetLaunchResponse], error) {
	id := req.Msg.HackathonId
	typed, err := confirmation(req.Msg.Confirmation)
	if err != nil {
		return nil, err
	}
	out, err := intake.ResetLaunch(ctx, s.pool, id, typed, s.now())
	if err != nil {
		return nil, err
	}
	s.record(ctx, "judging.resetLaunch", id, dbq.SecuritySeverityCritical, map[string]any{"claimLinks": out.ClaimLinks, "unclaimedMembers": out.UnclaimedMembers})
	return connect.NewResponse(&queryv1.JudgingAdminServiceResetLaunchResponse{ClaimLinks: rpc.N32(out.ClaimLinks), UnclaimedMembers: rpc.N32(out.UnclaimedMembers)}), nil
}

// ResetAll removes everything judging holds for the edition, then seeds the starter groups again.
func (s *Service) ResetAll(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceResetAllRequest]) (*connect.Response[queryv1.JudgingAdminServiceResetAllResponse], error) {
	id := req.Msg.HackathonId
	typed, err := confirmation(req.Msg.Confirmation)
	if err != nil {
		return nil, err
	}
	out, err := intake.ResetAll(ctx, s.pool, id, typed, s.now())
	if err != nil {
		return nil, err
	}
	evictResults(ctx, id)
	s.record(ctx, "judging.resetAll", id, dbq.SecuritySeverityCritical, map[string]any{
		"entries": out.Entries, "challenges": out.Challenges, "rooms": out.Rooms, "judges": out.Judges,
		"evaluations": out.Evaluations, "drafts": out.Drafts, "scheduleDropped": out.ScheduleDropped,
	})
	return connect.NewResponse(&queryv1.JudgingAdminServiceResetAllResponse{
		Entries: rpc.N32(out.Entries), Challenges: rpc.N32(out.Challenges), Rooms: rpc.N32(out.Rooms), Judges: rpc.N32(out.Judges),
		Evaluations: rpc.N32(out.Evaluations), Drafts: rpc.N32(out.Drafts), ScheduleDropped: out.ScheduleDropped,
	}), nil
}
