// Package discord serves query.v1.DiscordService.
package discord

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	domain "github.com/DataScience-GT/query/sites/backend/internal/discord"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Service is query.v1.DiscordService.
type Service struct {
	pool *pgxpool.Pool
	d    *domain.Discord
}

// New serves d, reading through pool.
func New(pool *pgxpool.Pool, d *domain.Discord) *Service { return &Service{pool: pool, d: d} }

func hackathon(h domain.Hackathon) *queryv1.DiscordServiceHackathon {
	return &queryv1.DiscordServiceHackathon{Id: h.ID, Name: h.Name}
}

// MyDiscord is which roles the person holds and the link status, with the lazily
// assigned flower. With a hackathon id, that edition. Without one (the judge page
// and the check-in desk have none), the newest live edition in which the person
// holds a role. Eligible means a role applies and they may link; an accepted
// hacker is eligible at once, without saying "I'm coming". Their flower is shown
// whether or not they link, because it is also their meal wave.
func (s *Service) MyDiscord(ctx context.Context, req *connect.Request[queryv1.DiscordServiceMyDiscordRequest]) (*connect.Response[queryv1.DiscordServiceMyDiscordResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	in, err := s.d.ContextFor(ctx, s.pool, userID, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	res := &queryv1.DiscordServiceMyDiscordResponse{Enabled: s.d.Enabled(), Roles: &queryv1.DiscordServiceRoles{}}
	if in == nil {
		return connect.NewResponse(res), nil
	}

	p, roles := in.Participant, in.Roles
	res.Hackathon = hackathon(in.Hackathon)
	res.Eligible = roles.Any()
	res.Roles = &queryv1.DiscordServiceRoles{Hacker: roles.Hacker, Judge: roles.Judge, Volunteer: roles.Volunteer}
	if p != nil && domain.IsAcceptedHacker(p.RegistrationStatus) {
		bloom := domain.BloomByKey(p.Bloom)
		if bloom == nil {
			key, err := domain.EnsureBloom(ctx, s.pool, in.Hackathon.ID, p.ID)
			if err != nil {
				return nil, err
			}
			bloom = domain.BloomByKey(&key)
		}
		if bloom != nil {
			res.FoodGroup = &queryv1.DiscordServiceBloom{Key: bloom.Key, Number: bloom.Number, Name: bloom.Name}
		}
	}
	link, err := domain.StoredLink(ctx, s.pool, userID, p)
	if err != nil {
		return nil, err
	}
	if link != nil {
		res.Linked, res.Username = true, link
	}
	if roles.Hacker && p != nil {
		res.Fasting = p.RamadanFasting != nil && *p.RamadanFasting == "Yes"
		res.RamadanOptIn = p.RamadanOptIn != nil && *p.RamadanOptIn
	}
	return connect.NewResponse(res), nil
}

// UnlinkDiscord takes the roles back, then clears what we stored: the person's
// link and, for a hacker, the copy on their registration. The roles are cleared
// on Discord first, with the token kept for it, so unlinking is not a way to keep
// a role while linking another account. If Discord cannot be reached the link
// stays and the person can try again.
func (s *Service) UnlinkDiscord(ctx context.Context, req *connect.Request[queryv1.DiscordServiceUnlinkDiscordRequest]) (*connect.Response[queryv1.DiscordServiceUnlinkDiscordResponse], error) {
	if !s.d.Unlink(ctx, rpc.CallerFrom(ctx).ID, req.Msg.HackathonId) {
		return nil, rpc.Refuse(connect.CodeInternal, "Discord did not answer, so your roles were not cleared. Try again in a moment.")
	}
	return connect.NewResponse(&queryv1.DiscordServiceUnlinkDiscordResponse{Ok: true}), nil
}

// tooOften spends one of the person's ten attempts an hour, from this address.
func tooOften(ctx context.Context, h http.Header, route, userID string) bool {
	shared := rpc.SharedFrom(ctx)
	if shared == nil {
		return false
	}
	ip := cmp.Or(h.Get(auth.ClientIPHeader), "unknown")
	return !shared.Consume(ctx, "discord-"+route+":"+userID+":"+ip, ratelimit.TenPerHour, 1).Allowed
}

// StartLink is the authorize URL for the connect route to send the browser to, or
// why there is none. It is also what Discord's Linked Roles verification URL
// reaches, which sends no query: the edition then defaults to the newest live one
// in which the signed-in user holds a role.
func (s *Service) StartLink(ctx context.Context, req *connect.Request[queryv1.DiscordServiceStartLinkRequest]) (*connect.Response[queryv1.DiscordServiceStartLinkResponse], error) {
	if !s.d.Ready() {
		return nil, rpc.Refuse(connect.CodeNotFound, "Not available")
	}
	userID := rpc.CallerFrom(ctx).ID
	refused := func(reason domain.LinkError) *connect.Response[queryv1.DiscordServiceStartLinkResponse] {
		r := string(reason)
		return connect.NewResponse(&queryv1.DiscordServiceStartLinkResponse{Reason: &r})
	}
	if tooOften(ctx, req.Header(), "connect", userID) {
		return refused(domain.RateLimited), nil
	}
	start, err := s.d.Start(ctx, userID, req.Msg.HackathonId, req.Msg.Ramadan, req.Msg.Then)
	if err != nil {
		return nil, err
	}
	if start == nil {
		return refused(domain.NotAccepted), nil
	}
	return connect.NewResponse(&queryv1.DiscordServiceStartLinkResponse{Url: &start.URL, State: &start.State}), nil
}

// CompleteLink is what Discord's redirect back to the callback route asks for:
// the state checked against the caller, the code exchanged, the link stored and
// the roles published. How it ended is the answer, not an error, so the route can
// send the person back to the page the role's card lives on.
func (s *Service) CompleteLink(ctx context.Context, req *connect.Request[queryv1.DiscordServiceCompleteLinkRequest]) (*connect.Response[queryv1.DiscordServiceCompleteLinkResponse], error) {
	if !s.d.Ready() {
		return nil, rpc.Refuse(connect.CodeNotFound, "Not available")
	}
	userID := rpc.CallerFrom(ctx).ID
	failure := func(reason domain.LinkError) *connect.Response[queryv1.DiscordServiceCompleteLinkResponse] {
		r := string(reason)
		return connect.NewResponse(&queryv1.DiscordServiceCompleteLinkResponse{Reason: &r})
	}
	if tooOften(ctx, req.Header(), "callback", userID) {
		return failure(domain.RateLimited), nil
	}
	m := req.Msg
	result, err := s.d.Complete(ctx, userID, m.State, m.Code, m.Denied)
	if err != nil {
		slog.ErrorContext(ctx, "discord link failed", "user", userID, "err", err.Error())
		return failure(domain.DiscordError), nil
	}
	res := &queryv1.DiscordServiceCompleteLinkResponse{Ok: result.OK}
	if result.Reason != "" {
		reason := string(result.Reason)
		res.Reason = &reason
	}
	if result.Hackathon != nil {
		res.Hackathon = hackathon(*result.Hackathon)
	}
	if result.Home != "" {
		home := string(result.Home)
		res.Home = &home
	}
	if result.RetryAfter > 0 {
		res.RetryAfter = &result.RetryAfter
	}
	if result.OK {
		res.Then, res.Username = &result.Then, &result.Username
		if result.Then == "invite" {
			invite := s.d.InviteURL()
			res.InviteUrl = &invite
		}
	}
	return connect.NewResponse(res), nil
}
