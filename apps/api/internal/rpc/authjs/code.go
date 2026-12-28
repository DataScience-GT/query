package authjs

import (
	"context"
	"crypto/subtle"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"golang.org/x/text/unicode/norm"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

const (
	codeTTL = 10 * time.Minute
	// maxCodeAttempts: six digits against five guesses is 1 in 200,000 per code.
	maxCodeAttempts = 5
	sessionTTL      = 30 * 24 * time.Hour
	// The longest address and code VerifyCode and CheckRate take as real.
	maxEmail, maxCode, maxIP = 320, 64, 64
)

// errBusy rolls the transaction back, so a request a cap refused spends none of
// the slots it took before it: posted repeatedly, it would shut sign-in off for
// everyone.
var errBusy = errors.New("codes are busy")

// identifierOf folds an address to the form the code rows are keyed on: Auth.js
// stores the identifier lowercased, so a capital letter must not matter.
func identifierOf(email string) string {
	return jstext.Trim(strings.ToLower(norm.NFKC.String(email)))
}

// IssueCode is the check-cap-and-store step of sending a sign-in email.
func (s *Service) IssueCode(ctx context.Context, req *connect.Request[queryv1.AuthServiceIssueCodeRequest]) (*connect.Response[queryv1.AuthServiceIssueCodeResponse], error) {
	identifier := req.Msg.Identifier
	clientIP := req.Msg.GetClientIp()
	now := s.now()
	outcome := queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_CODE

	// Check, drop and insert as one step per address: the advisory lock
	// serialises concurrent requests for the same identifier across instances,
	// so parallel sign-ins cannot all see "no recent code" and each send one.
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.AuthLockIdentifier(ctx, identifier); err != nil {
			return err
		}
		// A locked address is sent the link instead of a code: anyone can make the
		// wrong guesses for any address, so a lock must not keep its owner out.
		locked, err := q.AuthIsLockedOut(ctx, identifier)
		if err != nil {
			return err
		}
		// One code email per address per minute: a live code's expiry says when it
		// was issued. A repeat inside it sends nothing and keeps the code already
		// in the inbox.
		recent, err := q.AuthRecentCode(ctx, dbq.AuthRecentCodeParams{Identifier: identifier, Expires: now.Add(codeTTL - time.Minute)})
		if err != nil {
			return err
		}
		if !locked && recent {
			outcome = queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_RECENT
			return nil
		}

		// Whether the address has an account decides which caps it meets: a
		// made-up address costs an attacker nothing, so it answers to its
		// network's and its domain's caps and to a share of the deployment's
		// hour, and a person who has signed in before does not. The requester's
		// caps go first, then the address, then the deployment: one client
		// reaches its own limit before it can spend what everyone else needs.
		existing, err := q.AuthHasUserEmail(ctx, identifier)
		if err != nil {
			return err
		}
		take := func(key string, max int32, utcDay bool) (bool, error) {
			n, err := q.AuthTakeCodeSlot(ctx, dbq.AuthTakeCodeSlotParams{Key: key, UtcDay: utcDay, Max: max})
			return n > 0, err
		}
		caps := requesterCodeCaps(identifier, clientIP, existing)
		// The address's own caps are the same for every address.
		caps = append(caps,
			slot{"from:" + networkOf(clientIP) + " " + identifier, codesPerIdentifierPerHour},
			slot{identifier, codesPerIdentifierAllNetworksPerHour})
		if !existing {
			caps = append(caps, slot{newAddressKey, newAddressCodesPerHour})
		}
		caps = append(caps, slot{globalKey, globalCodesPerHour})
		for _, c := range caps {
			if ok, err := take(c.key, c.max, false); err != nil {
				return err
			} else if !ok {
				return errBusy
			}
		}
		// The address's day, from this network and from all of them.
		for _, c := range []slot{
			{"day-from:" + networkOf(clientIP) + " " + identifier, codesPerIdentifierPerDay},
			{"day:" + identifier, codesPerIdentifierAllNetworksPerDay},
		} {
			if ok, err := take(c.key, c.max, true); err != nil {
				return err
			} else if !ok {
				return errBusy
			}
		}
		// The network's day and the new addresses' share of the day go before the
		// shared one, so a refusal here spends nothing from it.
		if !existing && clientIP != "" {
			if ok, err := take("ip-day:"+networkOf(clientIP), newAddressCodesPerNetworkPerDay, true); err != nil {
				return err
			} else if !ok {
				return errBusy
			}
		}
		if !existing {
			if ok, err := take(newDailyKey, newAddressCodesPerDay, true); err != nil {
				return err
			} else if !ok {
				return errBusy
			}
		}
		// And the day's: the mailbox's quota is shared with every other mail the club sends.
		if ok, err := take(dailyKey, dailyCodesPerDay, true); err != nil {
			return err
		} else if !ok {
			return errBusy
		}

		// No code for a locked address: nothing to guess at.
		if locked {
			outcome = queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_LINK
			return nil
		}
		// Outstanding codes are dropped first: every extra live one multiplies the
		// odds of a blind guess against a six-digit secret.
		if err := q.AuthDropCodes(ctx, identifier); err != nil {
			return err
		}
		return q.AuthCreateToken(ctx, dbq.AuthCreateTokenParams{Identifier: identifier, Token: "custom:" + req.Msg.Code, Expires: now.Add(codeTTL)})
	})
	if errors.Is(err, errBusy) {
		outcome, err = queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_BUSY, nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceIssueCodeResponse{Outcome: outcome}), nil
}

// DiscardCode takes back a code whose email could not be sent: left in place it
// would make the retry inside the next minute send nothing and report success.
func (s *Service) DiscardCode(ctx context.Context, req *connect.Request[queryv1.AuthServiceDiscardCodeRequest]) (*connect.Response[queryv1.AuthServiceDiscardCodeResponse], error) {
	err := dbq.New(s.pool).AuthDropToken(ctx, dbq.AuthDropTokenParams{Identifier: req.Msg.Identifier, Token: "custom:" + req.Msg.Code})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceDiscardCodeResponse{}), nil
}

// ClearFailures ends an address's lock: the person who owns it signed in.
func (s *Service) ClearFailures(ctx context.Context, req *connect.Request[queryv1.AuthServiceClearFailuresRequest]) (*connect.Response[queryv1.AuthServiceClearFailuresResponse], error) {
	if err := dbq.New(s.pool).AuthClearFailures(ctx, identifierOf(req.Msg.Email)); err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AuthServiceClearFailuresResponse{}), nil
}

// recordFailure charges one wrong guess, and locks the address when they add up.
func recordFailure(ctx context.Context, q *dbq.Queries, identifier string) error {
	if err := q.AuthRecordFailure(ctx, identifier); err != nil {
		return err
	}
	return q.AuthLockIfFailed(ctx, identifier)
}

// VerifyCode checks a typed code and signs the address in on a match. Wrong
// guesses are charged and committed, so they count however the request ends.
func (s *Service) VerifyCode(ctx context.Context, req *connect.Request[queryv1.AuthServiceVerifyCodeRequest]) (*connect.Response[queryv1.AuthServiceVerifyCodeResponse], error) {
	identifier := identifierOf(req.Msg.Email)
	// Empty or overlong is neither a code nor an address: answered as a wrong
	// code, and not charged, so it costs no row.
	if identifier == "" || len(req.Msg.Email) > maxEmail || req.Msg.Code == "" || len(req.Msg.Code) > maxCode {
		return connect.NewResponse(&queryv1.AuthServiceVerifyCodeResponse{Status: queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_NO_LIVE_CODE}), nil
	}
	submitted := []byte("custom:" + req.Msg.Code)
	now := s.now()
	res := &queryv1.AuthServiceVerifyCodeResponse{}

	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// A lock ends by itself, and a sign-in by any method lifts it.
		if locked, err := q.AuthIsLockedOut(ctx, identifier); err != nil {
			return err
		} else if locked {
			res.Status = queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_PAUSED
			return nil
		}
		// The live code's row is locked first: concurrent guesses queue behind it
		// and each sees the attempts the one before left, so the cap holds
		// however the requests race.
		live, err := q.AuthLiveCode(ctx, identifier)
		if errors.Is(err, pgx.ErrNoRows) {
			// Not charged: nothing is being guessed at.
			res.Status = queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_NO_LIVE_CODE
			return nil
		}
		if err != nil {
			return err
		}
		own := dbq.AuthDropTokenParams{Identifier: identifier, Token: live.Token}
		wrong := func(drop bool) error {
			res.Status = queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_WRONG_CODE
			var err error
			if drop {
				err = q.AuthDropToken(ctx, own)
			} else {
				err = q.AuthBumpAttempts(ctx, dbq.AuthBumpAttemptsParams(own))
			}
			if err != nil {
				return err
			}
			return recordFailure(ctx, q, identifier)
		}
		if live.Attempts >= maxCodeAttempts {
			return wrong(true)
		}
		if subtle.ConstantTimeCompare([]byte(live.Token), submitted) != 1 {
			return wrong(live.Attempts+1 >= maxCodeAttempts)
		}

		// Consume the code. The right one, from whoever has the inbox: the
		// guessing is over.
		if err := q.AuthDropToken(ctx, own); err != nil {
			return err
		}
		if err := q.AuthClearFailures(ctx, identifier); err != nil {
			return err
		}
		if live.Expires.Before(now) {
			res.Status = queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_EXPIRED
			return nil
		}

		// Case-insensitive: OAuth sign-ups keep the case the provider sent.
		user, err := q.AuthUserByEmail(ctx, identifier)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			user, err = q.AuthCreateVerifiedUser(ctx, identifier)
		case err == nil && user.EmailVerified == nil:
			err = q.AuthMarkVerified(ctx, user.ID)
		}
		if err != nil {
			return err
		}
		expires := now.Add(sessionTTL)
		token, err := q.AuthCreateSessionNew(ctx, dbq.AuthCreateSessionNewParams{UserId: user.ID, Expires: expires})
		if err != nil {
			return err
		}
		// Auto-link the email account when missing.
		if has, err := q.AuthHasAccountFor(ctx, dbq.AuthHasAccountForParams{UserId: user.ID, Provider: "nodemailer"}); err != nil {
			return err
		} else if !has {
			err = q.AuthLinkAccount(ctx, dbq.AuthLinkAccountParams{UserID: user.ID, Type: "email", Provider: "nodemailer", ProviderAccountID: identifier})
			if err != nil {
				return err
			}
		}
		res.Status = queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_OK
		res.SessionToken = token
		res.SessionExpires = timestamppb.New(expires)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// Limits of the sign-in routes. They hold across instances when Redis is on.
// A whole venue shares one client address, so the per-client ones must not bite
// before the database caps do.
var (
	signInEmailLimit = ratelimit.Limit{Max: 2 * codesPerKnownNetworkPerHour, Refill: 2 * codesPerKnownNetworkPerHour / 3600.0}
	verifyEmailLimit = ratelimit.Limit{Max: 5, Refill: 0.05}
	verifyIPLimit    = ratelimit.Limit{Max: 2 * codesPerKnownNetworkPerHour, Refill: 0.2}
)

// CheckRate spends from the limits of the sign-in routes. A code guess spends the
// client's limit first and the address's only when the client's allowed it: the
// address's is what bounds the guess rate, and a client already refused must not
// be able to keep someone else's bucket empty. A refusal by the address's limit
// counts as a failure against an address with a live code, so a bucket someone keeps empty ends
// in the lock that sends its owner the sign-in link.
func (s *Service) CheckRate(ctx context.Context, req *connect.Request[queryv1.AuthServiceCheckRateRequest]) (*connect.Response[queryv1.AuthServiceCheckRateResponse], error) {
	shared := rpc.SharedFrom(ctx)
	if shared == nil {
		return connect.NewResponse(&queryv1.AuthServiceCheckRateResponse{Allowed: true}), nil
	}
	ip := req.Msg.ClientIp[:min(len(req.Msg.ClientIp), maxIP)]
	email := req.Msg.Email[:min(len(req.Msg.Email), maxEmail)]
	allowed := true
	switch req.Msg.Kind {
	case queryv1.AuthRateKind_AUTH_RATE_KIND_SIGNIN_EMAIL:
		allowed = shared.Consume(ctx, "signin-email:"+ip, signInEmailLimit, 1).Allowed
	case queryv1.AuthRateKind_AUTH_RATE_KIND_VERIFY_EMAIL:
		identifier := identifierOf(email)
		if allowed = shared.Consume(ctx, "verify-ip:"+ip, verifyIPLimit, 1).Allowed; allowed {
			allowed = shared.Consume(ctx, "verify-email:"+identifier, verifyEmailLimit, 1).Allowed
			// Empty or overlong is no address, and is not charged, as in VerifyCode.
			if !allowed && identifier != "" && len(req.Msg.Email) <= maxEmail {
				err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
					q := dbq.New(tx)
					// Charged only while a code is live, as VerifyCode does: with
					// none, nothing is being guessed at, and anyone could otherwise
					// lock any address or fill the table with made-up ones.
					if _, err := q.AuthLiveCode(ctx, identifier); errors.Is(err, pgx.ErrNoRows) {
						return nil
					} else if err != nil {
						return err
					}
					return recordFailure(ctx, q, identifier)
				})
				if err != nil {
					return nil, err
				}
			}
		}
	}
	return connect.NewResponse(&queryv1.AuthServiceCheckRateResponse{Allowed: allowed}), nil
}
