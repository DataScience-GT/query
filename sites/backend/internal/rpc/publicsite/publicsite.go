// Package publicsite serves query.v1.PublicSiteService: what the signed-out
// marketing pages read.
package publicsite

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
)

// Service is query.v1.PublicSiteService.
type Service struct{ q *dbq.Queries }

// New reads through db.
func New(db dbq.DBTX) *Service { return &Service{q: dbq.New(db)} }

func timestamp(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

// Events is the next 20 club events and the last 20, split at since.
func (s *Service) Events(ctx context.Context, req *connect.Request[queryv1.PublicSiteServiceEventsRequest]) (*connect.Response[queryv1.PublicSiteServiceEventsResponse], error) {
	since := req.Msg.GetSince().AsTime()
	var (
		upcoming []dbq.PublicUpcomingEventsRow
		past     []dbq.PublicPastEventsRow
	)
	var g errgroup.Group
	g.Go(func() (err error) { upcoming, err = s.q.PublicUpcomingEvents(ctx, since); return err })
	g.Go(func() (err error) { past, err = s.q.PublicPastEvents(ctx, since); return err })
	if err := g.Wait(); err != nil {
		return nil, err
	}
	res := &queryv1.PublicSiteServiceEventsResponse{
		Upcoming: make([]*queryv1.PublicSiteServiceEvent, len(upcoming)),
		Past:     make([]*queryv1.PublicSiteServiceEvent, len(past)),
	}
	for i, r := range upcoming {
		res.Upcoming[i] = &queryv1.PublicSiteServiceEvent{Id: r.ID, Title: r.Title, Description: r.Description, Location: r.Location, EventDate: timestamp(r.EventDate), MaxCheckIns: r.MaxCheckIns, CurrentCheckIns: r.CurrentCheckIns}
	}
	for i, r := range past {
		res.Past[i] = &queryv1.PublicSiteServiceEvent{Id: r.ID, Title: r.Title, Description: r.Description, Location: r.Location, EventDate: timestamp(r.EventDate), MaxCheckIns: r.MaxCheckIns, CurrentCheckIns: r.CurrentCheckIns}
	}
	return connect.NewResponse(res), nil
}

// BootcampSessions is one term's sessions, oldest first.
func (s *Service) BootcampSessions(ctx context.Context, req *connect.Request[queryv1.PublicSiteServiceBootcampSessionsRequest]) (*connect.Response[queryv1.PublicSiteServiceBootcampSessionsResponse], error) {
	rows, err := s.q.PublicBootcampSessions(ctx, &req.Msg.Term)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.PublicSiteServiceBootcampSession, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.PublicSiteServiceBootcampSession{Id: r.ID, Title: r.Title, Location: r.Location, EventDate: timestamp(r.EventDate), BootcampWeek: r.BootcampWeek}
	}
	return connect.NewResponse(&queryv1.PublicSiteServiceBootcampSessionsResponse{Items: items}), nil
}

// ClubProjects is every published project in display order.
func (s *Service) ClubProjects(ctx context.Context, _ *connect.Request[queryv1.PublicSiteServiceClubProjectsRequest]) (*connect.Response[queryv1.PublicSiteServiceClubProjectsResponse], error) {
	rows, err := s.q.PublicClubProjects(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.PublicSiteServiceClubProject, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.PublicSiteServiceClubProject{
			Id: r.ID, Slug: r.Slug, Name: r.Name, Status: r.Status, LeadName: r.LeadName, Summary: r.Summary,
			Tech: r.Tech, RepoUrl: r.RepoUrl, JoinUrl: r.JoinUrl, CapacityNote: r.CapacityNote, Term: r.Term,
			InitiativeId: r.InitiativeID, SortOrder: r.SortOrder,
		}
	}
	return connect.NewResponse(&queryv1.PublicSiteServiceClubProjectsResponse{Items: items}), nil
}
