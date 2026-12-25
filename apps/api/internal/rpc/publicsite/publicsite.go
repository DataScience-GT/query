// Package publicsite serves query.v1.PublicSiteService: what the signed-out
// marketing pages read.
package publicsite

import (
	"cmp"
	"context"
	"slices"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sync/errgroup"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/clubproject"
)

// Service is query.v1.PublicSiteService.
type Service struct {
	q *dbq.Queries
	// Now is the clock. A test sets it; New leaves time.Now.
	Now func() time.Time
}

// New reads through db.
func New(db dbq.DBTX) *Service { return &Service{q: dbq.New(db), Now: time.Now} }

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
		res.Upcoming[i] = &queryv1.PublicSiteServiceEvent{Id: r.ID, Title: r.Title, Description: r.Description, Location: r.Location, EventDate: rpc.TS(r.EventDate), MaxCheckIns: r.MaxCheckIns, CurrentCheckIns: r.CurrentCheckIns}
	}
	for i, r := range past {
		res.Past[i] = &queryv1.PublicSiteServiceEvent{Id: r.ID, Title: r.Title, Description: r.Description, Location: r.Location, EventDate: rpc.TS(r.EventDate), MaxCheckIns: r.MaxCheckIns, CurrentCheckIns: r.CurrentCheckIns}
	}
	return connect.NewResponse(res), nil
}

// BootcampSessions is one term's sessions, oldest first. No term is the semester
// running, which the response names. One not started yet shows none.
func (s *Service) BootcampSessions(ctx context.Context, req *connect.Request[queryv1.PublicSiteServiceBootcampSessionsRequest]) (*connect.Response[queryv1.PublicSiteServiceBootcampSessionsResponse], error) {
	current := membership.CurrentTerm(s.Now())
	term := cmp.Or(req.Msg.Term, current)
	if membership.CompareTerms(term, current) > 0 {
		return connect.NewResponse(&queryv1.PublicSiteServiceBootcampSessionsResponse{Term: term}), nil
	}
	rows, err := s.q.PublicBootcampSessions(ctx, &term)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.PublicSiteServiceBootcampSession, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.PublicSiteServiceBootcampSession{Id: r.ID, Title: r.Title, EventDate: rpc.TS(r.EventDate), BootcampWeek: r.BootcampWeek}
	}
	return connect.NewResponse(&queryv1.PublicSiteServiceBootcampSessionsResponse{Items: items, Term: term}), nil
}

// ClubProjects is every published project in display order, less the cards of a
// semester nobody has opened.
func (s *Service) ClubProjects(ctx context.Context, _ *connect.Request[queryv1.PublicSiteServiceClubProjectsRequest]) (*connect.Response[queryv1.PublicSiteServiceClubProjectsResponse], error) {
	term := membership.ProjectsTerm(s.Now())
	opened, err := s.q.ClubProjectOpenedTerms(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.PublicClubProjects(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.PublicSiteServiceClubProject, 0, len(rows))
	for _, r := range rows {
		if !clubproject.Listed(r.Term, term, opened) {
			continue
		}
		items = append(items, &queryv1.PublicSiteServiceClubProject{
			Id: r.ID, Slug: r.Slug, Name: r.Name, Status: r.Status, LeadName: r.LeadName, Summary: r.Summary,
			Tech: r.Tech, RepoUrl: r.RepoUrl, JoinUrl: r.JoinUrl, CapacityNote: r.CapacityNote, Term: r.Term,
			InitiativeId: r.InitiativeID, SortOrder: r.SortOrder,
		})
	}
	return connect.NewResponse(&queryv1.PublicSiteServiceClubProjectsResponse{Items: items, Term: term, Open: slices.Contains(opened, term)}), nil
}
