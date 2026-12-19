package team

import (
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/hackathoncontent"
)

// teamsTTL is how long the roster list is kept. It is short because the tab
// refetches after every join, leave and disband, and a write only clears the
// instance that served it.
const teamsTTL = 5 * time.Second

func teamsKey(hackathonID string) string { return "hackathon:" + hackathonID + ":teams" }

// Window is the team clock, so the page can disable what would be refused.
func (s *Service) Window(ctx context.Context, req *connect.Request[queryv1.TeamServiceWindowRequest]) (*connect.Response[queryv1.TeamServiceWindowResponse], error) {
	w, err := s.teamWindow(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.TeamServiceWindowResponse{
		ClosesAt: rpc.TS(w.closesAt), LeaveLocksAt: rpc.TS(w.leaveLocksAt),
		IsOpen: w.isOpen, CanCreate: w.canCreate, CanJoin: w.canJoin, CanLeave: w.canLeave,
	}), nil
}

// List is every team of an edition. It is deliberately not paged: the Teams tab
// finds the caller's own team by searching this list, so with a page size any
// member of an early team would fall off page one and lose the whole "Your Team"
// panel, Leave included. Bounded by a short cache instead.
func (s *Service) List(ctx context.Context, req *connect.Request[queryv1.TeamServiceListRequest]) (*connect.Response[queryv1.TeamServiceListResponse], error) {
	id := req.Msg.HackathonId
	if err := hackathoncontent.RequireVisible(ctx, s.q, id); err != nil {
		return nil, err
	}
	items, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), teamsKey(id), teamsTTL, func(ctx context.Context) ([]*queryv1.TeamServiceTeam, error) {
		return s.teams(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.TeamServiceListResponse{Items: ownSchoolsOnly(items, rpc.CallerFrom(ctx).ID)}), nil
}

// ownSchoolsOnly drops each member's school from every team but the caller's. The
// list is cached once for all callers, so a team that is not theirs is cloned
// before it is changed, never edited in place.
func ownSchoolsOnly(items []*queryv1.TeamServiceTeam, callerID string) []*queryv1.TeamServiceTeam {
	out := make([]*queryv1.TeamServiceTeam, len(items))
	for i, t := range items {
		out[i] = t
		if slices.ContainsFunc(t.Participants, func(m *queryv1.TeamServiceMember) bool { return m.UserId == callerID }) {
			continue
		}
		c := proto.Clone(t).(*queryv1.TeamServiceTeam)
		for _, m := range c.Participants {
			m.User.School = nil
		}
		out[i] = c
	}
	return out
}

// teams reads the teams with their captains and rosters. Any signed-in caller reads
// every team, so a seat carries neither the registration status, which names
// everyone rejected or waitlisted, nor the participant id, which is the entire
// content of that participant's pass QR.
func (s *Service) teams(ctx context.Context, hackathonID string) ([]*queryv1.TeamServiceTeam, error) {
	var (
		rows   []dbq.TeamListRow
		roster []dbq.TeamRosterRow
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { rows, err = s.q.TeamList(gctx, hackathonID); return })
	g.Go(func() (err error) { roster, err = s.q.TeamRoster(gctx, hackathonID); return })
	if err := g.Wait(); err != nil {
		return nil, err
	}
	seats := map[string][]*queryv1.TeamServiceMember{}
	for _, r := range roster {
		seats[*r.TeamID] = append(seats[*r.TeamID], &queryv1.TeamServiceMember{
			UserId: r.UserID, User: &queryv1.TeamServiceUser{Id: r.UserID, Name: r.UserName, Image: r.UserImage, School: r.UserSchool},
		})
	}
	teams := make([]*queryv1.TeamServiceTeam, len(rows))
	for i, r := range rows {
		t := r.HackathonTeam
		teams[i] = &queryv1.TeamServiceTeam{
			Id: t.ID, HackathonId: t.HackathonID, Name: t.Name, Description: t.Description, MaxMembers: t.MaxMembers,
			CaptainId: t.CaptainID, IsOpen: t.IsOpen, CreatedAt: rpc.TS(t.CreatedAt), UpdatedAt: rpc.TS(t.UpdatedAt),
			Captain:      &queryv1.TeamServiceUser{Id: t.CaptainID, Name: r.CaptainName, Image: r.CaptainImage},
			Participants: seats[t.ID],
			// Every seat row of the team is loaded above, so that is the roster size.
			CurrentMembers: int32(len(seats[t.ID])), //nolint:gosec // a team has at most a handful of seats.
		}
	}
	return teams, nil
}

// SubmissionWindow is the submission clock for one edition, so /submit can say
// whether it is open before somebody fills the form in. It is the computation
// SubmitProject enforces with, so the two cannot drift.
func (s *Service) SubmissionWindow(ctx context.Context, req *connect.Request[queryv1.TeamServiceSubmissionWindowRequest]) (*connect.Response[queryv1.TeamServiceSubmissionWindowResponse], error) {
	h, err := s.hackathon(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	w := newSubmissionWindow(baseTime(h), s.now())
	return connect.NewResponse(&queryv1.TeamServiceSubmissionWindowResponse{
		OpensAt: rpc.TS(w.opensAt), EditsCloseAt: rpc.TS(w.editsCloseAt), ClosesAt: rpc.TS(w.closesAt),
		IsOpen: w.isOpen, NotYetOpen: w.notYetOpen, CanEditExisting: w.canEditExisting, Cancelled: h.Status == "cancelled",
	}), nil
}

// MySubmission is the one project the caller owns, so the form is filled from
// exactly the record a resubmit overwrites. Without it a solo hacker sees a blank
// form over a live submission and a typo fix wipes the links already filed.
func (s *Service) MySubmission(ctx context.Context, req *connect.Request[queryv1.TeamServiceMySubmissionRequest]) (*connect.Response[queryv1.TeamServiceMySubmissionResponse], error) {
	id := req.Msg.HackathonId
	p, err := s.q.TeamParticipant(ctx, dbq.TeamParticipantParams{HackathonID: id, UserID: rpc.CallerFrom(ctx).ID})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err != nil {
		return connect.NewResponse(&queryv1.TeamServiceMySubmissionResponse{}), nil
	}
	own, found, err := ownProject(ctx, s.q, id, p.TeamID, p.ID)
	if err != nil || !found {
		return connect.NewResponse(&queryv1.TeamServiceMySubmissionResponse{}), err
	}
	// Whether the project made it into judging, so the submit page can send the team
	// to their judging times instead of leaving them guessing.
	inJudging, err := s.q.TeamHasLiveEntry(ctx, own.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.TeamServiceMySubmissionResponse{Value: project(own), InJudging: inJudging}), nil
}

// MyProjects is every project the caller owns, across editions. Reading off the
// team relation alone leaves a solo hacker's submissions invisible.
func (s *Service) MyProjects(ctx context.Context, _ *connect.Request[queryv1.TeamServiceMyProjectsRequest]) (*connect.Response[queryv1.TeamServiceMyProjectsResponse], error) {
	rows, err := s.q.TeamMyProjects(ctx, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.TeamServiceProject, len(rows))
	for i, r := range rows {
		items[i] = project(r.HackathonProject)
		if r.TeamRefID != nil {
			items[i].Team = &queryv1.TeamServiceTeamRef{Id: *r.TeamRefID, Name: *r.TeamRefName}
		}
	}
	return connect.NewResponse(&queryv1.TeamServiceMyProjectsResponse{Items: items}), nil
}

// project leaves submitted_by_id out: it is a participant id, and so the entire
// content of that participant's event pass QR, and on a team entry it belongs to
// the captain rather than the caller.
func project(p dbq.HackathonProject) *queryv1.TeamServiceProject {
	return &queryv1.TeamServiceProject{
		Id: p.ID, HackathonId: p.HackathonID, TeamId: p.TeamID, Name: p.Name, Description: p.Description,
		Technologies: p.Technologies, Tracks: p.Tracks, Challenges: p.Challenges, IsCreateX: p.IsCreateX,
		TeamMembers: p.TeamMembers, GithubUrl: p.GithubUrl, DemoUrl: p.DemoUrl, VideoUrl: p.VideoUrl, Slides: p.Slides,
		Status: p.Status, Score: p.Score, Ranking: p.Ranking, SubmittedAt: rpc.TSPtr(p.SubmittedAt),
		WithdrawnByAdminAt: rpc.TSPtr(p.WithdrawnByAdminAt), CreatedAt: rpc.TS(p.CreatedAt), UpdatedAt: rpc.TS(p.UpdatedAt),
	}
}
