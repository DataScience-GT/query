package judginghacker

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// MyClaim is where the caller stands: checked in or not, the project they hold a
// place on, and, until they hold one, the places listed under their own email.
func (s *Service) MyClaim(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceMyClaimRequest]) (*connect.Response[queryv1.JudgingHackerServiceMyClaimResponse], error) {
	hackathonID, caller := req.Msg.HackathonId, userID(ctx)
	checkedIn, err := judging.IsCheckedIn(ctx, s.pool, hackathonID, caller)
	if err != nil {
		return nil, err
	}
	config, err := judging.ReadConfigFlags(ctx, s.pool, hackathonID)
	if err != nil {
		return nil, err
	}
	res := &queryv1.JudgingHackerServiceMyClaimResponse{
		CheckedIn: checkedIn, Published: config.ItineraryPublished, Emergency: config.EmergencyMode, ClaimsStarted: config.ClaimsStartedAt != nil,
	}
	if !checkedIn {
		return connect.NewResponse(res), nil
	}

	held, err := judging.FindHeldPlace(ctx, s.pool, hackathonID, caller)
	if err != nil {
		return nil, err
	}
	if held != nil && held.DeletedAt == nil {
		roster, err := judging.LoadRoster(ctx, s.pool, held.EntryID)
		if err != nil {
			return nil, err
		}
		res.Claim = &queryv1.JudgingHackerServiceHeldClaim{
			EntryId: held.EntryID, Title: held.Title, MemberId: held.MemberID,
			CanInvite: !config.EmergencyMode && judging.TeamSize(held.ParticipantCount, rpc.N32(len(roster))) < judging.MaxTeamSize,
		}
		// Emergency mode hides the team: the list may be what is broken.
		if !config.EmergencyMode {
			res.Claim.Team = &queryv1.JudgingHackerServiceTeam{}
			for _, m := range roster {
				res.Claim.Team.Members = append(res.Claim.Team.Members, &queryv1.JudgingHackerServiceTeamMember{
					Id: m.ID, Name: m.Name, Claimed: m.UserID != nil,
					IsYou: m.UserID != nil && *m.UserID == caller, AddedByTeammate: m.InvitedByID != nil,
				})
			}
		}
		return connect.NewResponse(res), nil
	}

	user, err := dbq.New(s.pool).UserEmailName(ctx, caller)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(res), nil
	}
	if err != nil {
		return nil, err
	}
	// Every sign-in path verifies the address, so a match is proof enough.
	listed, err := dbq.New(s.pool).HackerOffers(ctx, dbq.HackerOffersParams{HackathonID: hackathonID, Email: user.Email})
	if err != nil {
		return nil, err
	}
	for _, place := range listed {
		size, err := judging.RosterSize(ctx, s.pool, place.EntryID)
		if err != nil {
			return nil, err
		}
		res.Offers = append(res.Offers, &queryv1.JudgingHackerServiceOffer{
			MemberId: place.MemberID, Name: place.Name, EntryId: place.EntryID, Title: place.Title,
			TeamTooLarge: judging.TeamSize(place.ParticipantCount, size) > judging.MaxTeamSize,
		})
	}
	return connect.NewResponse(res), nil
}

// ClaimByEmail is the one-click path: a place listed under the caller's own email.
func (s *Service) ClaimByEmail(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceClaimByEmailRequest]) (*connect.Response[queryv1.JudgingHackerServiceClaimByEmailResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	m, caller := req.Msg, userID(ctx)
	if _, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId); err != nil {
		return nil, err
	}

	var claimed judging.ClaimedProject
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := judging.LockConfig(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		if err := judging.RequireCheckedIn(ctx, tx, m.HackathonId, caller); err != nil {
			return err
		}
		q := dbq.New(tx)
		user, err := q.UserEmailName(ctx, caller)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		hasUser := err == nil
		listed, err := q.HackerListedEmail(ctx, dbq.HackerListedEmailParams{ID: m.MemberId, HackathonID: m.HackathonId})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		found := err == nil
		// A missing place falls through to ClaimPlace's "no longer in judging".
		if found && (!hasUser || !judging.SameEmail(listed, user.Email)) {
			return rpc.Forbidden("That place is listed under a different email. Open the claim link an organizer sent to that address instead.")
		}
		claimed, err = judging.ClaimPlace(ctx, tx, judging.ClaimInput{HackathonID: m.HackathonId, MemberID: m.MemberId, UserID: caller, Now: rpc.Now()})
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingHackerServiceClaimByEmailResponse{EntryId: claimed.EntryID, Title: claimed.Title}), nil
}

// PreviewClaim is what a claim link would claim, shown before the hacker confirms.
// Names only: a forwarded link must not hand out the team's email addresses.
func (s *Service) PreviewClaim(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServicePreviewClaimRequest]) (*connect.Response[queryv1.JudgingHackerServicePreviewClaimResponse], error) {
	m, caller := req.Msg, userID(ctx)
	token, err := trimmed("token", m.Token, 20, 128)
	if err != nil {
		return nil, err
	}
	at := rpc.Now()
	hackathon, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if err := judging.RequireCheckedIn(ctx, s.pool, m.HackathonId, caller); err != nil {
		return nil, err
	}

	link, err := dbq.New(s.pool).HackerClaimLinkPreview(ctx, dbq.HackerClaimLinkPreviewParams{Token: &token, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.BadRequest(linkUnusable)
	}
	if err != nil {
		return nil, err
	}
	if !judging.ClaimLinkUsable(judging.ClaimLink{Token: link.Token, ConsumedAt: link.ConsumedAt, ExpiresAt: link.ExpiresAt}, hackathon.EndDate, at) {
		return nil, rpc.BadRequest(linkUnusable)
	}

	roster, err := judging.LoadRoster(ctx, s.pool, link.EntryID)
	if err != nil {
		return nil, err
	}
	held, err := judging.FindHeldPlace(ctx, s.pool, m.HackathonId, caller)
	if err != nil {
		return nil, err
	}
	heldElsewhere := ""
	if held != nil && held.MemberID != link.MemberID && held.DeletedAt == nil {
		heldElsewhere = held.Title
	}
	_, refusal := judging.DecideClaim(&judging.ClaimTarget{
		UserID: link.UserID, EntryDeleted: link.DeletedAt != nil, TeamSize: judging.TeamSize(link.ParticipantCount, rpc.N32(len(roster))),
	}, caller, heldElsewhere)

	res := &queryv1.JudgingHackerServicePreviewClaimResponse{
		EntryId: link.EntryID, Title: link.Title, HackathonName: hackathon.Name,
		Place: &queryv1.JudgingHackerServicePlace{MemberId: link.MemberID, Name: link.Name},
	}
	for _, member := range roster {
		res.Members = append(res.Members, &queryv1.JudgingHackerServicePreviewMember{Id: member.ID, Name: member.Name, Claimed: member.UserID != nil})
	}
	if refusal != nil {
		var ce *connect.Error
		if !errors.As(refusal, &ce) {
			return nil, refusal
		}
		message := ce.Message()
		res.Refusal = &message
	}
	return connect.NewResponse(res), nil
}

// ClaimByToken claims the place a claim link names.
func (s *Service) ClaimByToken(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceClaimByTokenRequest]) (*connect.Response[queryv1.JudgingHackerServiceClaimByTokenResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	m, caller := req.Msg, userID(ctx)
	token, err := trimmed("token", m.Token, 20, 128)
	if err != nil {
		return nil, err
	}
	at := rpc.Now()
	hackathon, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}

	var claimed judging.ClaimedProject
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := judging.LockConfig(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		if err := judging.RequireCheckedIn(ctx, tx, m.HackathonId, caller); err != nil {
			return err
		}
		link, err := dbq.New(tx).HackerClaimLinkByToken(ctx, dbq.HackerClaimLinkByTokenParams{Token: &token, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.BadRequest(linkUnusable)
		}
		if err != nil {
			return err
		}
		if !judging.ClaimLinkUsable(judging.ClaimLink{Token: link.Token, ConsumedAt: link.ConsumedAt, ExpiresAt: link.ExpiresAt}, hackathon.EndDate, at) {
			return rpc.BadRequest(linkUnusable)
		}
		claimed, err = judging.ClaimPlace(ctx, tx, judging.ClaimInput{HackathonID: m.HackathonId, MemberID: link.MemberID, UserID: caller, Now: at})
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingHackerServiceClaimByTokenResponse{EntryId: claimed.EntryID, Title: claimed.Title}), nil
}

// inviteLimit is ten invitations in a row, then one every six seconds.
var inviteLimit = ratelimit.Limit{Max: 10, Refill: 10.0 / 60}

// resendLimit is three claim emails to one teammate, then one every twenty
// minutes: every send spends the mail account's daily quota, which sign-in codes share.
var resendLimit = ratelimit.Limit{Max: 3, Refill: 3.0 / 3600}

// Invite is a claimed hacker adding a checked-in teammate by the email they sign in
// with. The teammate gets a place on the team list and a claim link; the place is
// theirs once they open it, or claim it from their Judging tab, since the email
// matches.
func (s *Service) Invite(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceInviteRequest]) (*connect.Response[queryv1.JudgingHackerServiceInviteResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	m, caller := req.Msg, userID(ctx)
	email := strings.ToLower(jstext.Trim(m.Email))
	var bad []rpc.Violation
	if !rpc.EmailPattern.MatchString(email) {
		bad = append(bad, rpc.Violation{Field: "email", Message: "Enter a valid email."})
	}
	if len(email) > 255 {
		bad = append(bad, rpc.Violation{Field: "email", Message: "value length must be at most 255 characters"})
	}
	if bad != nil {
		return nil, rpc.Invalid(bad...)
	}

	// Per user: a campus shares one address, and the lookup below answers
	// "is this email a checked-in hacker" however carefully it is worded.
	if shared := rpc.SharedFrom(ctx); shared != nil && !shared.Consume(ctx, "judging-invite:"+caller, inviteLimit, 1).Allowed {
		return nil, rpc.Refuse(connect.CodeResourceExhausted, "Too many invitations in a row. Wait a minute, then try again.")
	}

	hackathon, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}
	at := rpc.Now()
	if !hackathon.EndDate.After(at) {
		return nil, rpc.PreconditionFailed("The event has ended, so teams can no longer change.")
	}

	var reserved struct {
		memberID, token, email, title string
		added                         bool
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		config, err := judging.LockConfig(ctx, tx, m.HackathonId)
		if err != nil {
			return err
		}
		if config.EmergencyMode {
			return rpc.PreconditionFailed("Team changes are paused while organizers run judging from the posted list. Ask at the help desk.")
		}
		if err := judging.RequireCheckedIn(ctx, tx, m.HackathonId, caller); err != nil {
			return err
		}
		held, err := judging.FindHeldPlace(ctx, tx, m.HackathonId, caller)
		if err != nil {
			return err
		}
		if held == nil || held.DeletedAt != nil {
			return rpc.Forbidden("Claim your project before adding teammates.")
		}

		roster, err := judging.LoadRoster(ctx, tx, held.EntryID)
		if err != nil {
			return err
		}
		accounts, err := dbq.New(tx).HackerAccountsByEmail(ctx, email)
		if err != nil {
			return err
		}
		// Two accounts on one address is ambiguous; neither gets the place.
		var account *dbq.HackerAccountsByEmailRow
		if len(accounts) == 1 {
			account = &accounts[0]
		}

		var invitee *judging.Invitee
		if account != nil {
			checkedIn, err := judging.IsCheckedIn(ctx, tx, m.HackathonId, account.ID)
			if err != nil {
				return err
			}
			theirs, err := judging.FindHeldPlace(ctx, tx, m.HackathonId, account.ID)
			if err != nil {
				return err
			}
			invitee = &judging.Invitee{CheckedIn: checkedIn}
			switch {
			case theirs == nil || theirs.DeletedAt != nil:
			case theirs.EntryID == held.EntryID:
				invitee.HeldProject = judging.HeldThis
			default:
				invitee.HeldProject = judging.HeldOther
			}
		}

		var listed *dbq.JudgingRosterRow
		if i := slices.IndexFunc(roster, func(member dbq.JudgingRosterRow) bool { return judging.SameEmail(member.Email, email) }); i >= 0 {
			listed = &roster[i]
		}
		size := judging.TeamSize(held.ParticipantCount, rpc.N32(len(roster)))
		action, err := judging.DecideInvite(judging.InviteInput{
			TeamSize: size, Invitee: invitee, Listed: listed != nil, ListedClaimed: listed != nil && listed.UserID != nil,
		})
		if err != nil {
			return err
		}
		if shared := rpc.SharedFrom(ctx); action == judging.InviteResend && shared != nil && !shared.Consume(ctx, "judging-resend:"+listed.ID, resendLimit, 1).Allowed {
			return rpc.Refuse(connect.CodeResourceExhausted, "They were emailed a moment ago. Check their inbox, or wait a few minutes before resending.")
		}

		q := dbq.New(tx)
		var memberID string
		if action == judging.InviteResend {
			memberID = listed.ID
		} else {
			top := int32(-1)
			for _, member := range roster {
				top = max(top, member.DisplayOrder)
			}
			name := ""
			if account.Name != nil {
				name = jstext.Trim(*account.Name)
			}
			if name == "" {
				name = account.Email
			}
			if memberID, err = q.HackerMemberInsert(ctx, dbq.HackerMemberInsertParams{
				EntryID: held.EntryID, HackathonID: m.HackathonId, Name: name, Email: account.Email, DisplayOrder: top + 1, InvitedByID: &caller,
			}); err != nil {
				return err
			}
			if err := q.HackerEntryParticipants(ctx, dbq.HackerEntryParticipantsParams{ID: held.EntryID, ParticipantCount: size + 1, Now: at}); err != nil {
				return err
			}
		}

		if _, err := judging.LockPlaceForLink(ctx, tx, m.HackathonId, memberID); err != nil {
			return err
		}
		token, err := judging.IssueClaimToken(ctx, tx, m.HackathonId, memberID, hackathon.EndDate)
		if err != nil {
			return err
		}
		reserved.memberID, reserved.token, reserved.email, reserved.title, reserved.added = memberID, token, account.Email, held.Title, action == judging.InviteAdd
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Sent after the commit: the place is held whatever the mail server does, and
	// adding the same address again resends. The send and its stamp finish even if
	// the caller hangs up.
	sendCtx := context.WithoutCancel(ctx)
	invitedBy := "A teammate"
	if name := rpc.CallerFrom(ctx).Name; name != nil {
		invitedBy = *name
	}
	err = s.mail.Send(sendCtx, mail.JudgingClaim(mail.JudgingClaimParams{
		To: reserved.email, HackathonName: hackathon.Name, ProjectTitle: reserved.title,
		ClaimURL: s.claimURL(m.HackathonId, reserved.token), InvitedBy: invitedBy,
	}))
	if err == nil {
		err = dbq.New(s.pool).HackerClaimLinkSent(sendCtx, dbq.HackerClaimLinkSentParams{MemberID: reserved.memberID, Now: rpc.Now()})
	}
	if err != nil {
		// Deliberate server-side logging: the only record of the failed send.
		slog.Error("judging: teammate claim email failed", "hackathon", m.HackathonId, "err", err)
		return connect.NewResponse(&queryv1.JudgingHackerServiceInviteResponse{
			Added: reserved.added, Emailed: false,
			Message: "Their place is held, but the email did not send. They can claim it from their Judging tab, or add the same address again to resend.",
		}), nil
	}
	message := "They were already on the team list. The claim email went out again."
	if reserved.added {
		message = "Added. They have an email with a link to claim their place, or can claim it from their Judging tab."
	}
	return connect.NewResponse(&queryv1.JudgingHackerServiceInviteResponse{Added: reserved.added, Emailed: true, Message: message}), nil
}
