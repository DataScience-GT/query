package clubevent

import (
	"cmp"
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// The cache keys of what is read here. Every write clears event*, which they all
// fall under.
const (
	allKey     = "events:list:all"
	publicKey  = "events:list:public"
	listTTL    = 30 * time.Second
	perUserTTL = 60 * time.Second
)

func myEventsKey(userID string) string { return "events:my:" + userID }
func myStatsKey(userID string) string  { return "events:stats:" + userID }

// noQR reports whether the caller may not hold a door QR code: the code checks
// anyone in from anywhere, and a bug tester does not get it.
func noQR(c *rpc.Caller) bool { return c.Admin != nil && auth.IsBugTester(c.Admin.Role) }

// ListAll is the latest 100 events with who made them and their check-ins, kept
// for 30 seconds on one key for every staff caller: on a plain miss the whole set
// of requests in flight ran this listing at once.
func (s *Service) ListAll(ctx context.Context, _ *connect.Request[queryv1.ClubEventServiceListAllRequest]) (*connect.Response[queryv1.ClubEventServiceListAllResponse], error) {
	rows, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), allKey, listTTL, s.q.ListAllEvents)
	if err != nil {
		return nil, err
	}
	// Blanked after the shared cache, so one role's view never leaks to another.
	blind := noQR(rpc.CallerFrom(ctx))
	items := make([]*queryv1.ClubEventServiceEvent, len(rows))
	for i, row := range rows {
		item := EventMessage(row.Event)
		item.CurrentCheckIns = &row.CurrentCheckIns
		item.CreatedBy = &queryv1.ClubEventServiceCreator{Name: row.CreatorName, Email: row.CreatorEmail}
		if blind {
			item.QrCode, item.CreatedBy.Email = "", ""
		}
		items[i] = item
	}
	return connect.NewResponse(&queryv1.ClubEventServiceListAllResponse{Items: items}), nil
}

// List is the latest 50 events as the public pages render them, kept for 30
// seconds on one key for every visitor. Its status is judged per call.
func (s *Service) List(ctx context.Context, _ *connect.Request[queryv1.ClubEventServiceListRequest]) (*connect.Response[queryv1.ClubEventServiceListResponse], error) {
	rows, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), publicKey, listTTL, func(ctx context.Context) ([]dbq.ListPublicEventsRow, error) {
		return s.q.ListPublicEvents(ctx, membership.NextTerm(membership.CurrentTerm(time.Now())))
	})
	if err != nil {
		return nil, err
	}
	now := time.Now()
	items := make([]*queryv1.ClubEventServicePublicEvent, len(rows))
	for i, row := range rows {
		status := "closed"
		if row.CheckInEnabled && !row.EventDate.Before(now.Add(-day)) {
			status = "open"
		}
		items[i] = &queryv1.ClubEventServicePublicEvent{
			Id: row.ID, Title: row.Title, Description: row.Description, Location: row.Location,
			EventDate: rpc.TS(row.EventDate), CheckInEnabled: row.CheckInEnabled, MaxCheckIns: row.MaxCheckIns,
			BootcampWeek: row.BootcampWeek, Kind: row.Kind, CurrentCheckIns: row.CurrentCheckIns, Status: status,
		}
		// A bootcamp session is for members; its room is for enrolled members, who read it
		// from their own check-in history, not from this public list.
		if row.Kind != nil && *row.Kind == "bootcamp" {
			items[i].Location = nil
		}
	}
	return connect.NewResponse(&queryv1.ClubEventServiceListResponse{Items: items}), nil
}

// GetById is one event with everyone who checked in, newest first.
func (s *Service) GetById(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceGetByIdRequest]) (*connect.Response[queryv1.ClubEventServiceGetByIdResponse], error) {
	event, err := s.q.EventByID(ctx, req.Msg.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Event not found")
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.q.EventCheckInsWithPeople(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	checkIns := make([]*queryv1.ClubEventServiceCheckInRow, len(rows))
	for i, r := range rows {
		checkIns[i] = &queryv1.ClubEventServiceCheckInRow{
			Id: r.ID, EventId: r.EventID, UserId: r.UserID, MemberId: r.MemberID, CheckInMethod: r.CheckInMethod,
			CheckedInAt: rpc.TS(r.CheckedInAt),
			User:        &queryv1.ClubEventServiceUser{Id: r.UserID, Name: r.UserName, Email: r.UserEmail, Image: r.UserImage},
		}
		if r.MemberFirstName != nil && r.MemberLastName != nil {
			checkIns[i].Member = &queryv1.ClubEventServiceMemberName{FirstName: *r.MemberFirstName, LastName: *r.MemberLastName}
		}
	}
	// The door QR checks anyone in from anywhere; a bug tester does not get it, or
	// the attendees' addresses.
	out := EventMessage(event)
	if noQR(rpc.CallerFrom(ctx)) {
		out.QrCode = ""
		for _, checkIn := range checkIns {
			checkIn.User.Email, checkIn.User.Name = "", rpc.HideAddressPtr(checkIn.User.Name)
		}
	}
	// Every check-in row is loaded above, so that is the count.
	n := int32(len(checkIns)) //nolint:gosec // The rows of one event fit an int32.
	out.CurrentCheckIns = &n
	return connect.NewResponse(&queryv1.ClubEventServiceGetByIdResponse{Event: out, CheckIns: checkIns}), nil
}

// Attendees is the roster behind the scanner, so a mis-scan can be seen and undone.
func (s *Service) Attendees(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceAttendeesRequest]) (*connect.Response[queryv1.ClubEventServiceAttendeesResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	var (
		rows     []dbq.EventAttendeesRow
		matching int32
	)
	var g errgroup.Group
	g.Go(func() (err error) {
		rows, err = s.q.EventAttendees(ctx, dbq.EventAttendeesParams{EventID: m.EventId, Limit: cmp.Or(m.GetLimit(), 50), Offset: m.GetOffset()})
		return err
	})
	g.Go(func() (err error) {
		matching, err = s.q.CountEventCheckIns(ctx, m.EventId)
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, err
	}
	attendees := make([]*queryv1.ClubEventServiceCheckInRow, len(rows))
	for i, r := range rows {
		attendees[i] = &queryv1.ClubEventServiceCheckInRow{
			Id: r.ID, EventId: r.EventID, UserId: r.UserID, MemberId: r.MemberID, CheckInMethod: r.CheckInMethod,
			CheckedInAt: rpc.TS(r.CheckedInAt),
			User:        &queryv1.ClubEventServiceUser{Id: r.UserID, Name: r.UserName, Email: r.UserEmail},
		}
	}
	return connect.NewResponse(&queryv1.ClubEventServiceAttendeesResponse{Attendees: attendees, Matching: matching}), nil
}

// MyEvents is the caller's last 50 check-ins, kept for 60 seconds.
func (s *Service) MyEvents(ctx context.Context, _ *connect.Request[queryv1.ClubEventServiceMyEventsRequest]) (*connect.Response[queryv1.ClubEventServiceMyEventsResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	rows, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), myEventsKey(userID), perUserTTL, func(ctx context.Context) ([]dbq.MyEventCheckInsRow, error) {
		return s.q.MyEventCheckIns(ctx, userID)
	})
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.ClubEventServiceCheckInRow, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.ClubEventServiceCheckInRow{
			Id: r.ID, EventId: r.EventID, UserId: r.UserID, MemberId: r.MemberID, CheckInMethod: r.CheckInMethod,
			CheckedInAt: rpc.TS(r.CheckedInAt),
			Event: &queryv1.ClubEventServiceEventSummary{
				Id: r.EventRowID, Title: r.Title, Description: r.Description, Location: r.Location,
				EventDate: rpc.TS(r.EventDate), Kind: r.Kind,
			},
		}
	}
	return connect.NewResponse(&queryv1.ClubEventServiceMyEventsResponse{Items: items}), nil
}

// MyStats is how many events the caller has been to, kept for 60 seconds.
func (s *Service) MyStats(ctx context.Context, _ *connect.Request[queryv1.ClubEventServiceMyStatsRequest]) (*connect.Response[queryv1.ClubEventServiceMyStatsResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	total, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), myStatsKey(userID), perUserTTL, func(ctx context.Context) (int32, error) {
		return s.q.MyEventCount(ctx, userID)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.ClubEventServiceMyStatsResponse{TotalEvents: total}), nil
}
