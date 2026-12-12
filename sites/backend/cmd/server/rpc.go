package main

import (
	"cmp"
	"net/http"
	"os"
	"strings"

	"connectrpc.com/connect"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	domain "github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/guard"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/schedule"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/admin"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/authjs"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/bootcamp"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/clubevent"
	rpcdiscord "github.com/DataScience-GT/query/sites/backend/internal/rpc/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/hackathon"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/hackathonadmin"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/hackathoncheckin"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/hackathoncontent"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judge"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judgingadmin"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judgingdesk"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judginghacker"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judgingresults"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/judgingschedule"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/member"
	rpcpoints "github.com/DataScience-GT/query/sites/backend/internal/rpc/points"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/publicsite"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/resume"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/signin"
	rpcstatus "github.com/DataScience-GT/query/sites/backend/internal/rpc/status"
	rpcstripe "github.com/DataScience-GT/query/sites/backend/internal/rpc/stripe"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/subteam"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/team"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/user"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/volunteer"
	"github.com/DataScience-GT/query/sites/backend/internal/status"
	"github.com/DataScience-GT/query/sites/backend/internal/upstash"
)

// registerServices mounts every service on m. It returns an error when a method
// has no access option, so the server never starts with an unguarded one.
func registerServices(m *rpc.Mux, pool *pgxpool.Pool) error {
	d, mailer := domain.FromEnv(pool, os.Getenv), mail.FromEnv(os.Getenv)
	desk := checkin.New(pool, audit.New(pool), d)
	// Links in a notice outlive the request, so they use the configured address.
	origin := judging.PortalOrigin(cmp.Or(os.Getenv("NEXTAUTH_URL"), os.Getenv("AUTH_URL")))
	scheduler := judgingschedule.New(pool, audit.New(pool), schedule.NewRunner(os.Getenv))
	for _, newHandler := range []func(...connect.HandlerOption) (string, http.Handler){
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewUserServiceHandler(user.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewSignInServiceHandler(signin.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewAuthServiceHandler(authjs.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewStatusServiceHandler(rpcstatus.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewDiscordServiceHandler(rpcdiscord.New(pool, d), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewHackathonAdminServiceHandler(hackathonadmin.New(pool, d, mailer, os.Getenv), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewInitiativeServiceHandler(initiative.New(pool, mailer), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewSubteamServiceHandler(subteam.New(pool, mailer), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewAdminServiceHandler(admin.New(pool, d), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewStripeServiceHandler(rpcstripe.New(pool, rpcstripe.ConfigFromEnv(os.Getenv)), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewHackathonServiceHandler(hackathon.New(pool, d, mailer, os.Getenv), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewClubEventServiceHandler(clubevent.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewBootcampServiceHandler(bootcamp.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewHackathonContentServiceHandler(hackathoncontent.New(pool, mailer), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewTeamServiceHandler(team.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewHackathonCheckInServiceHandler(hackathoncheckin.New(pool, desk, audit.New(pool)), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewPointsServiceHandler(rpcpoints.New(pool, desk, audit.New(pool)), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewVolunteerServiceHandler(volunteer.New(pool, desk, d, mailer, origin), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewJudgeServiceHandler(judge.New(pool, desk, d, mailer, origin), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			// The itinerary re-balances the edition's judges when that is due, as the board does.
			return queryv1connect.NewJudgingDeskServiceHandler(judgingdesk.New(pool, os.Getenv("AUTH_SECRET"), scheduler.RebalanceIfDue), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewJudgingScheduleServiceHandler(scheduler, opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewJudgingAdminServiceHandler(judgingadmin.New(pool, mailer, os.Getenv), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewJudgingHackerServiceHandler(judginghacker.New(pool, mailer, os.Getenv), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewJudgingResultsServiceHandler(judgingresults.New(pool, mailer, os.Getenv), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewMemberServiceHandler(member.New(pool, audit.New(pool)), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewResumeServiceHandler(resume.New(pool), opts...)
		},
		func(opts ...connect.HandlerOption) (string, http.Handler) {
			return queryv1connect.NewPublicSiteServiceHandler(publicsite.New(pool), opts...)
		},
	} {
		if err := m.Register(newHandler); err != nil {
			return err
		}
	}
	return nil
}

// mountRPC serves the Connect services under rpc.Prefix, and the internal ones
// under rpc.InternalPrefix. rpc.Mux routes by the full path, so Gin hands it each
// whole subtree. A nil pool means no database, and every call is refused. It
// returns the cache the services read through, for a route that changes what they
// cache; it is nil without a pool.
func mountRPC(engine *gin.Engine, pool *pgxpool.Pool) (*cache.Cache, error) {
	cfg := rpc.Config{Log: os.Stdout, Flood: ratelimit.FloodFromEnv(os.Getenv)}
	if pool != nil {
		cfg.Store = auth.NewStore(pool)
		cfg.Sample = status.NewPoolRecorder(pool).Record
		cfg.Link = upstash.FromEnv(os.Getenv)
		cfg.Cache = cache.New(cache.Options{Link: cfg.Link})
		cfg.Events = guard.NewEvents(guard.AuditSink{DB: pool})
		cfg.Events.AfterFlush = audit.New(pool).MaybePrune
	}
	m := rpc.NewMux(cfg)
	if err := registerServices(m, pool); err != nil {
		return nil, err
	}
	engine.Any(rpc.Prefix+"/*path", gin.WrapH(m))
	engine.Any(rpc.InternalPrefix+"/*path", gin.WrapH(m))
	return cfg.Cache, nil
}

// plainPath answers 404 to a path that needs cleaning: an empty segment that is
// not the last, a "." or ".." segment (also percent-encoded), or an encoded
// slash. Gin routes a path as sent, so /rpc/../healthz would reach the /rpc
// handler, and the Next proxy builds the path from what a browser sent. Nothing
// is cleaned or redirected: the path is served as sent or not at all.
func plainPath(c *gin.Context) {
	segments := strings.Split(strings.TrimPrefix(strings.ToLower(c.Request.URL.EscapedPath()), "/"), "/")
	for i, segment := range segments {
		switch dots := strings.ReplaceAll(segment, "%2e", "."); {
		case dots == "." || dots == "..", segment == "" && i < len(segments)-1, strings.Contains(segment, "%2f"):
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
	}
}
