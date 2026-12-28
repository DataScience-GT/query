package hackathon

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// The interest list is for an edition announced but not yet taking
// registrations. It is its own table rather than a participant row with a new
// status: an interested person has agreed to nothing, and putting them in the
// participants table would have every count, export and capacity check treat them
// as a registration. Converting is a staff decision, not a default.

// interestLimit is editing your answers, which is normal, against hammering the
// upsert, which is not. Per person, since the row is keyed that way.
var interestLimit = ratelimit.Limit{Max: 20, Refill: 0.05}

// GetUpcoming is the edition the public landing page is about. /hacklytics is the
// only public entrance to the hackathon, so `open` and `in_progress` belong here
// too: filtering to announced alone blanked the page the moment registration
// opened. Soonest first, so announcing the year after next does not displace the
// one being promoted. Once the event is over the page still has to resolve, and a
// finished edition stands in when nothing is ahead of it.
//
// It is the most-read query on the site and its answer changes about twice a
// year, kept under `hackathons:` so edition writes already clear it. The empty
// answer is cached too: between editions that is the answer, most of the year.
// The TTL is short because registration_open depends on the time.
func (s *Service) GetUpcoming(ctx context.Context, _ *connect.Request[queryv1.HackathonServiceGetUpcomingRequest]) (*connect.Response[queryv1.HackathonServiceGetUpcomingResponse], error) {
	value, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "hackathons:upcoming", volatileTTL, func(ctx context.Context) (*queryv1.HackathonServiceUpcoming, error) {
		h, err := s.q.AheadHackathon(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			// Between editions: the one that just finished, not the oldest on record.
			h, err = s.q.LatestFinishedHackathon(ctx)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &queryv1.HackathonServiceUpcoming{
			Id: h.ID, Name: h.Name, Description: h.Description, Location: h.Location,
			StartDate: rpc.TS(h.StartDate), EndDate: rpc.TS(h.EndDate), Theme: h.Theme, WebsiteUrl: h.WebsiteUrl,
			// The page shows an interest form or a register button off this: the two
			// states are the same edition at different moments. Exactly what Register
			// accepts, since it refuses any status but open and a passed deadline.
			Status: h.Status, RegistrationOpen: open(h, s.now()), RegistrationDeadline: rpc.TSPtr(h.RegistrationDeadline),
		}, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceGetUpcomingResponse{Value: value}), nil
}

// MyInterest is whether the caller is already on the list, and what they told us.
func (s *Service) MyInterest(ctx context.Context, req *connect.Request[queryv1.HackathonServiceMyInterestRequest]) (*connect.Response[queryv1.HackathonServiceMyInterestResponse], error) {
	row, err := s.q.InterestOf(ctx, dbq.InterestOfParams{HackathonID: req.Msg.HackathonId, UserID: rpc.CallerFrom(ctx).ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.HackathonServiceMyInterestResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceMyInterestResponse{Value: &queryv1.HackathonServiceInterest{
		Id: row.ID, HackathonId: row.HackathonID, UserId: row.UserID, School: row.School, Country: row.Country,
		GraduationYear: row.GraduationYear, Experience: row.Experience,
		RegistrationOpenEmailSentAt: rpc.TSPtr(row.RegistrationOpenEmailSentAt), RegistrationOpenEmailClaimedAt: rpc.TSPtr(row.RegistrationOpenEmailClaimedAt),
		RegistrationOpenEmailFailedAt: rpc.TSPtr(row.RegistrationOpenEmailFailedAt),
		CreatedAt:                     rpc.TS(row.CreatedAt), UpdatedAt: rpc.TS(row.UpdatedAt),
	}}), nil
}

// RegisterInterest joins the list, or edits the caller's entry. A draft edition is
// not public, so it answers the way a made-up id does rather than confirming that
// staff are planning something. An edition that has opened sends people to
// register rather than quietly taking a second, weaker signal.
func (s *Service) RegisterInterest(ctx context.Context, req *connect.Request[queryv1.HackathonServiceRegisterInterestRequest]) (*connect.Response[queryv1.HackathonServiceRegisterInterestResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	in, userID := req.Msg, rpc.CallerFrom(ctx).ID
	var violations []rpc.Violation
	trim := func(field string, v *string, limit int) *string {
		if v == nil {
			return nil
		}
		t := jstext.Trim(*v)
		if utf8.RuneCountInString(t) > limit {
			violations = append(violations, rpc.Violation{Field: field, Message: tooBig(limit)})
		}
		return blankToNil(t)
	}
	school, country := trim("school", in.School, 200), trim("country", in.Country, 100)
	if len(violations) > 0 {
		return nil, rpc.Invalid(violations...)
	}

	if shared := rpc.SharedFrom(ctx); shared != nil && !shared.Consume(ctx, "interest:"+userID, interestLimit, 1).Allowed {
		return nil, rpc.Refuse(connect.CodeResourceExhausted, "Too many changes. Try again in a minute.")
	}
	target, err := s.q.InterestTarget(ctx, in.HackathonId)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (!target.IsPublic || target.Status == "draft") {
		return nil, rpc.NotFound("That hackathon is not accepting interest.")
	}
	if err != nil {
		return nil, err
	}
	switch target.Status {
	case "announced":
	case "open":
		return nil, rpc.BadRequest("Registration is open — you can sign up properly now.")
	default:
		return nil, rpc.BadRequest("This hackathon is no longer collecting interest.")
	}

	err = s.q.UpsertInterest(ctx, dbq.UpsertInterestParams{
		HackathonID: in.HackathonId, UserID: userID, School: school, Country: country,
		GraduationYear: in.GraduationYear, Experience: in.Experience, UpdatedAt: s.now(),
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceRegisterInterestResponse{OnList: true}), nil
}

// WithdrawInterest leaves the list. Leaving twice is not an error.
func (s *Service) WithdrawInterest(ctx context.Context, req *connect.Request[queryv1.HackathonServiceWithdrawInterestRequest]) (*connect.Response[queryv1.HackathonServiceWithdrawInterestResponse], error) {
	err := s.q.DeleteInterest(ctx, dbq.DeleteInterestParams{HackathonID: req.Msg.HackathonId, UserID: rpc.CallerFrom(ctx).ID})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceWithdrawInterestResponse{}), nil
}

// RegistrationOpenEmailStatus is how many people are waiting to be told
// registration opened, and how many already were, so the admin screen can say
// what the send would do first.
func (s *Service) RegistrationOpenEmailStatus(ctx context.Context, req *connect.Request[queryv1.HackathonServiceRegistrationOpenEmailStatusRequest]) (*connect.Response[queryv1.HackathonServiceRegistrationOpenEmailStatusResponse], error) {
	c, err := s.q.InterestEmailCounts(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	// Not total less the rest: the banned and the already registered are not mailed.
	pending, err := s.q.InterestMailRemaining(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceRegistrationOpenEmailStatusResponse{
		Total: c.Total, Sent: c.Sent, Failed: c.Failed, Pending: pending,
	}), nil
}

// registerURL checks the link the notice's button points at: it becomes an href,
// so a script or data scheme would ship a clickable payload to every interested
// hacker. z.string().url().refine(isWebUrl).max(500), in zod's order.
func registerURL(v *string) []rpc.Violation {
	if v == nil {
		return nil
	}
	var out []rpc.Violation
	add := func(message string) { out = append(out, rpc.Violation{Field: "register_url", Message: message}) }
	protocol, ok := jstext.URLProtocol(*v)
	if !ok {
		add("Invalid URL")
	}
	if !ok || protocol != "http:" && protocol != "https:" {
		add("The register link must start with http:// or https://")
	}
	if utf8.RuneCountInString(*v) > 500 {
		add(tooBig(500))
	}
	return out
}

// NotifyRegistrationOpen tells the interest list that registration opened. The
// list exists for this one moment and nothing sent it. Each person is marked as
// their mail goes, before the next is attempted, so a closed tab or an impatient
// second click resumes rather than mailing anyone twice. One call mails at most one
// claimed batch; the answer says how many are left.
func (s *Service) NotifyRegistrationOpen(ctx context.Context, req *connect.Request[queryv1.HackathonServiceNotifyRegistrationOpenRequest]) (*connect.Response[queryv1.HackathonServiceNotifyRegistrationOpenResponse], error) {
	in := req.Msg
	if v := registerURL(in.RegisterUrl); v != nil {
		return nil, rpc.Invalid(v...)
	}
	h, err := s.q.GetHackathon(ctx, in.HackathonId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Hackathon not found")
	}
	if err != nil {
		return nil, err
	}
	// Telling the list to go and register while registration is shut is the one
	// failure this message cannot recover from: everyone who acts on it lands on a
	// closed page.
	if h.Status != "open" && h.Status != "in_progress" {
		return nil, rpc.BadRequest("Registration is not open for this hackathon yet, so there is nothing to announce.")
	}

	// The send goes on when the caller hangs up: the claim and the per-recipient
	// marks assume it finishes, and a send cut short would mark a good address failed.
	ctx = context.WithoutCancel(ctx)
	now := s.now()
	cutoff := now.Add(-mail.ClaimTimeout)
	claimed, err := s.q.ClaimInterestRecipients(ctx, dbq.ClaimInterestRecipientsParams{
		Now: &now, HackathonID: in.HackathonId, ClaimCutoff: &cutoff, RecipientLimit: mail.MaxRecipientsPerCall,
	})
	if err != nil {
		return nil, err
	}
	var pending []dbq.InterestRecipientsRow
	if len(claimed) > 0 {
		if pending, err = s.q.InterestRecipients(ctx, claimed); err != nil {
			return nil, err
		}
	}

	var (
		mu     sync.Mutex
		sent   int32
		failed []string
		// limited is set when the mail account is out of quota: every send after that
		// fails too, so none is started.
		limited     atomic.Bool
		unreachable atomic.Bool
	)
	registerLink := ""
	if in.RegisterUrl != nil {
		registerLink = *in.RegisterUrl
	}
	fanout.ForEach(pending, s.emailConcurrency, func(row dbq.InterestRecipientsRow, _ int) {
		if row.Email == "" {
			return
		}
		err := s.mail.Send(ctx, mail.RegistrationOpen(mail.RegistrationOpenParams{To: row.Email, HackathonName: h.Name, RegisterURL: registerLink}))
		if err == nil {
			// Stamped straight after the send, not batched at the end: a crash half-way
			// through would otherwise re-mail everyone already reached.
			if err := s.q.MarkInterestMailed(ctx, dbq.MarkInterestMailedParams{ID: row.ID, RegistrationOpenEmailSentAt: new(s.now())}); err != nil {
				slog.ErrorContext(ctx, "registration-open mark failed", "interest", row.ID, "err", err)
			}
			mu.Lock()
			sent++
			mu.Unlock()
			return
		}
		// Not marked failed: that is permanent, and this address is fine. It stays
		// pending for the next send, once the quota is back.
		if mail.Limited(err) {
			limited.Store(true)
			return
		}
		// Nor is this about the address: the send never got as far as naming it.
		if mail.AccountWide(err) {
			unreachable.Store(true)
			slog.ErrorContext(ctx, "registration-open stopped: mail server not reached", "err", err)
			return
		}
		mu.Lock()
		failed = append(failed, row.Email)
		mu.Unlock()
		// Marked failed rather than left pending: left pending, a permanently bad
		// address is re-attempted every batch and the send never reports finished.
		if err := s.q.MarkInterestMailFailed(ctx, dbq.MarkInterestMailFailedParams{ID: row.ID, RegistrationOpenEmailFailedAt: new(s.now())}); err != nil {
			slog.ErrorContext(ctx, "registration-open mark failed", "interest", row.ID, "err", err)
		}
		// The only record of which address the provider rejected.
		slog.ErrorContext(ctx, "registration-open notice failed", "email", row.Email, "err", err.Error())
	}, func() bool { return limited.Load() || unreachable.Load() })

	// Hand back the claim on everyone this send never reached, or a retry within
	// the claim timeout finds nothing to send.
	if limited.Load() || unreachable.Load() {
		if err := s.q.ReleaseInterestClaims(ctx, claimed); err != nil {
			return nil, err
		}
	}
	// Counted, not inferred from the batch size: "fewer than the cap" reported done
	// while recipients that had just failed were still unsent.
	remaining, err := s.q.InterestMailRemaining(ctx, in.HackathonId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceNotifyRegistrationOpenResponse{
		Sent: sent, Failed: failed, Limited: limited.Load(), Unreachable: unreachable.Load(), Remaining: remaining, Done: remaining == 0,
	}), nil
}

// ListInterest is the list itself, for staff.
func (s *Service) ListInterest(ctx context.Context, req *connect.Request[queryv1.HackathonServiceListInterestRequest]) (*connect.Response[queryv1.HackathonServiceListInterestResponse], error) {
	if err := rpc.RefuseBugTester(ctx); err != nil {
		return nil, err
	}
	rows, err := s.q.ListInterest(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.HackathonServiceInterestPerson, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.HackathonServiceInterestPerson{
			UserId: r.UserID, Name: r.Name, Email: r.Email, School: r.School, Country: r.Country,
			GraduationYear: r.GraduationYear, Experience: r.Experience, CreatedAt: rpc.TS(r.CreatedAt),
		}
	}
	return connect.NewResponse(&queryv1.HackathonServiceListInterestResponse{Items: items}), nil
}

// InterestCount is how many people asked to be told about this edition. The admin
// card used to show registrations, which is zero while the event is only
// announced, so a live interest list looked unlinked.
func (s *Service) InterestCount(ctx context.Context, req *connect.Request[queryv1.HackathonServiceInterestCountRequest]) (*connect.Response[queryv1.HackathonServiceInterestCountResponse], error) {
	n, err := s.q.InterestCount(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceInterestCountResponse{Value: n}), nil
}
