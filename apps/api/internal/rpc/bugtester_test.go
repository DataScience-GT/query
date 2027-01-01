package rpc_test

import (
	"context"
	"net/http"
	"testing"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/clubevent"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/hackathon"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/hackathonadmin"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/hackathoncheckin"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/points"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/resume"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/subteam"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// Lists of people and their personal data are not for bug testers.
func TestBugTestersAreRefusedListsOfPeople(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	rec := audit.New(pool)
	desk := checkin.New(pool, rec, nil)
	srv := rpctest.Start(t, pool,
		func(o ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewResumeServiceHandler(resume.New(pool), o...)
		},
		func(o ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewSubteamServiceHandler(subteam.New(pool, nil), o...)
		},
		func(o ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewHackathonAdminServiceHandler(hackathonadmin.New(pool, nil, nil, func(string) string { return "" }), o...)
		},
		func(o ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewClubEventServiceHandler(clubevent.New(pool), o...)
		},
		func(o ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewHackathonCheckInServiceHandler(hackathoncheckin.New(pool, desk, rec), o...)
		},
		func(o ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewPointsServiceHandler(points.New(pool, desk, rec), o...)
		},
		func(o ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewHackathonServiceHandler(hackathon.New(pool, nil, nil, func(string) string { return "" }), o...)
		},
		func(o ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewInitiativeServiceHandler(initiative.New(pool, nil, nil), o...)
		},
	)
	rpctest.User(t, pool, "tester")
	rpctest.Admin(t, pool, "tester", "bug_tester")

	as := rpctest.As("tester")
	resumes := queryv1connect.NewResumeServiceClient(http.DefaultClient, srv.URL, as)
	subteams := queryv1connect.NewSubteamServiceClient(http.DefaultClient, srv.URL, as)
	admin := queryv1connect.NewHackathonAdminServiceClient(http.DefaultClient, srv.URL, as)
	events := queryv1connect.NewClubEventServiceClient(http.DefaultClient, srv.URL, as)
	checkIns := queryv1connect.NewHackathonCheckInServiceClient(http.DefaultClient, srv.URL, as)
	store := queryv1connect.NewPointsServiceClient(http.DefaultClient, srv.URL, as)
	editions := queryv1connect.NewHackathonServiceClient(http.DefaultClient, srv.URL, as)
	initiatives := queryv1connect.NewInitiativeServiceClient(http.DefaultClient, srv.URL, as)

	const id = "6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b"
	const staffOnly, deskOnly = "Admin access required", "Event staff access required"
	for _, c := range []struct {
		name, message string
		call          func(context.Context) error
	}{
		{"resume book", staffOnly, func(ctx context.Context) error {
			_, err := resumes.AdminList(ctx, connect.NewRequest(&queryv1.ResumeServiceAdminListRequest{}))
			return err
		}},
		{"subteam applicants", staffOnly, func(ctx context.Context) error {
			_, err := subteams.Applicants(ctx, connect.NewRequest(&queryv1.SubteamServiceApplicantsRequest{SubteamId: id}))
			return err
		}},
		{"subteam roster", staffOnly, func(ctx context.Context) error {
			_, err := subteams.Roster(ctx, connect.NewRequest(&queryv1.SubteamServiceRosterRequest{SubteamId: id}))
			return err
		}},
		{"bans", staffOnly, func(ctx context.Context) error {
			_, err := admin.ListBans(ctx, connect.NewRequest(&queryv1.HackathonAdminServiceListBansRequest{}))
			return err
		}},
		{"club event attendees", staffOnly, func(ctx context.Context) error {
			_, err := events.Attendees(ctx, connect.NewRequest(&queryv1.ClubEventServiceAttendeesRequest{EventId: id}))
			return err
		}},
		{"hackathon event attendees", deskOnly, func(ctx context.Context) error {
			_, err := checkIns.GetEventAttendees(ctx, connect.NewRequest(&queryv1.HackathonCheckInServiceGetEventAttendeesRequest{HackathonId: id, EventId: id}))
			return err
		}},
		{"store lookup", deskOnly, func(ctx context.Context) error {
			_, err := store.StoreLookupParticipant(ctx, connect.NewRequest(&queryv1.PointsServiceStoreLookupParticipantRequest{HackathonId: id, ParticipantId: id}))
			return err
		}},
		{"interest list", staffOnly, func(ctx context.Context) error {
			_, err := editions.ListInterest(ctx, connect.NewRequest(&queryv1.HackathonServiceListInterestRequest{HackathonId: id}))
			return err
		}},
		{"project leaders", staffOnly, func(ctx context.Context) error {
			_, err := initiatives.ListLeaders(ctx, connect.NewRequest(&queryv1.InitiativeServiceListLeadersRequest{}))
			return err
		}},
	} {
		rpctest.Refused(t, c.name, c.call(t.Context()), connect.CodePermissionDenied, c.message)
	}
}
