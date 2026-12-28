package hackathonadmin

import (
	"context"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/team"
)

// Hackathon bans: staff can bar someone from taking part in hackathons
// (registering, the interest list, teams, submitting, judging) without touching
// their club membership. The ban is enforced by the access check; this only
// manages the list. A bug tester can read it and nothing else, like every admin
// write.

// checkEmail is an email as the ban list keys it: trimmed, lowercased, and an
// address of at most 320 characters. The violations are what zod said was wrong.
func checkEmail(raw string) (string, []rpc.Violation) {
	email := jstext.Trim(raw)
	var violations []rpc.Violation
	if !rpc.EmailPattern.MatchString(email) {
		violations = append(violations, rpc.Violation{Field: "email", Message: "Invalid email address"})
	}
	if jstext.UTF16Len(email) > 320 {
		violations = append(violations, rpc.Violation{Field: "email", Message: "Too big: expected string to have <=320 characters"})
	}
	return strings.ToLower(email), violations
}

// ListBans is the ban list, newest first, with the names of the people involved.
func (s *Service) ListBans(ctx context.Context, _ *connect.Request[queryv1.HackathonAdminServiceListBansRequest]) (*connect.Response[queryv1.HackathonAdminServiceListBansResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	rows, err := dbq.New(s.pool).BansList(ctx)
	if err != nil {
		return nil, err
	}
	res := &queryv1.HackathonAdminServiceListBansResponse{}
	for _, r := range rows {
		ban := &queryv1.HackathonAdminServiceBan{
			Id: r.ID, Email: r.Email, Name: r.AccountName, HasAccount: r.HasAccount, Reason: r.Reason,
			CreatedAt: timestamppb.New(r.CreatedAt),
		}
		if r.BannedByName != nil {
			ban.BannedBy = r.BannedByName
		} else {
			ban.BannedBy = r.BannedByEmail
		}
		res.Items = append(res.Items, ban)
	}
	return connect.NewResponse(res), nil
}

// BanFromHackathons bars an address. The ban and the rejection of existing
// applications are one write: a banned person's pending or accepted row would
// otherwise still be picked by a wave, mailed, or scanned in. The ban is by email
// and covers every hackathon, so it rejects in every hackathon that is still
// running; finished ones stay as the record of who took part. Their volunteer
// applications are declined the same way, or an approved one would keep the
// volunteer role. Their judge rows there are deactivated for the same reason.
func (s *Service) BanFromHackathons(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceBanFromHackathonsRequest]) (*connect.Response[queryv1.HackathonAdminServiceBanFromHackathonsResponse], error) {
	email, violations := checkEmail(req.Msg.Email)
	reason := jstext.Trim(req.Msg.Reason)
	if n := jstext.UTF16Len(reason); n < 3 {
		violations = append(violations, rpc.Violation{Field: "reason", Message: "Too small: expected string to have >=3 characters"})
	} else if n > 500 {
		violations = append(violations, rpc.Violation{Field: "reason", Message: "Too big: expected string to have <=500 characters"})
	}
	if len(violations) > 0 {
		return nil, rpc.Invalid(violations...)
	}
	staff := rpc.CallerFrom(ctx).ID

	var ban dbq.HackathonBan
	var rejected []dbq.BansRejectParticipantsRow
	var declined []string
	var judges []dbq.BansDeactivateJudgesRow
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		q := dbq.New(tx)
		if ban, err = q.BansUpsert(ctx, dbq.BansUpsertParams{Email: email, Reason: reason, BannedBy: &staff}); err != nil {
			return err
		}
		at := rpc.Now()
		if _, err = q.TeamLockOfEmail(ctx, email); err != nil {
			return err
		}
		if rejected, err = q.BansRejectParticipants(ctx, dbq.BansRejectParticipantsParams{Now: at, Email: email}); err != nil {
			return err
		}
		ids := pluck(rejected, func(r dbq.BansRejectParticipantsRow) string { return r.ID })
		if _, err = team.ReleaseRejected(ctx, q, ids, at); err != nil {
			return err
		}
		if declined, err = q.BansDeclineVolunteers(ctx, dbq.BansDeclineVolunteersParams{Reviewer: staff, Now: &at, Email: email}); err != nil {
			return err
		}
		if judges, err = q.BansDeactivateJudges(ctx, email); err != nil {
			return err
		}
		for _, j := range judges {
			if err = q.JudgeMirrorApproval(ctx, dbq.JudgeMirrorApprovalParams{Status: "pending", JudgeID: j.ID, HackathonID: j.HackathonID}); err != nil {
				return err
			}
			if err = checkin.CloseJudgeSeats(ctx, tx, j.HackathonID, j.UserID, at); err != nil {
				return err
			}
		}
		// Rejected, declined or deactivated, so a linked Discord account is owed a sync.
		owed := append(pluck(rejected, func(r dbq.BansRejectParticipantsRow) string { return r.UserID }), declined...)
		return domain.MarkRolesPending(ctx, tx, append(owed, pluck(judges, func(j dbq.BansDeactivateJudgesRow) string { return j.UserID })...))
	})
	if err != nil {
		return nil, err
	}

	c := rpc.CacheFrom(ctx)
	users := pluck(rejected, func(r dbq.BansRejectParticipantsRow) string { return r.UserID })
	for _, r := range rejected {
		EvictParticipantCaches(c, r.HackathonID, []string{r.UserID})
	}
	users = append(users, declined...)
	for _, j := range judges {
		// The sidebar reads this; without it the Judge tab stays until it expires.
		c.Delete(portalctx.Key(j.UserID))
		users = append(users, j.UserID)
	}
	// So any Discord roles they linked come back off.
	s.discord.SyncRolesFor(ctx, users, 0)
	auth.ForgetBan(c, email)
	s.warn(ctx, "hackathon.ban", email, map[string]any{"reason": reason})
	return connect.NewResponse(&queryv1.HackathonAdminServiceBanFromHackathonsResponse{
		Id: ban.ID, Email: ban.Email, Reason: ban.Reason, BannedBy: ban.BannedBy, CreatedAt: timestamppb.New(ban.CreatedAt),
	}), nil
}

// LiftHackathonBan removes a ban, and says whether there was one.
func (s *Service) LiftHackathonBan(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceLiftHackathonBanRequest]) (*connect.Response[queryv1.HackathonAdminServiceLiftHackathonBanResponse], error) {
	email, violations := checkEmail(req.Msg.Email)
	if len(violations) > 0 {
		return nil, rpc.Invalid(violations...)
	}
	removed, err := dbq.New(s.pool).BansLift(ctx, email)
	if err != nil {
		return nil, err
	}
	auth.ForgetBan(rpc.CacheFrom(ctx), email)
	if len(removed) > 0 {
		s.audit.Record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: "hackathon.unban", ResourceID: email})
	}
	return connect.NewResponse(&queryv1.HackathonAdminServiceLiftHackathonBanResponse{Lifted: len(removed) > 0}), nil
}
