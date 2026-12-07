// Package stripe serves query.v1.StripeService, which takes membership payments
// and ties a stored payment to an account, and the Stripe webhook.
package stripe

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf16"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	stripego "github.com/stripe/stripe-go/v87"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/guard"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
	"github.com/DataScience-GT/query/sites/backend/internal/metrics"
	"github.com/DataScience-GT/query/sites/backend/internal/portalctx"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Config is what the service reads of the environment.
type Config struct {
	// Client talks to Stripe. It is nil without STRIPE_SECRET_KEY.
	Client         *stripego.Client
	SecretKey      string
	PublishableKey string
	WebhookSecret  string
	// SiteOrigin is where the portal is served: a buyer may only be sent back to it.
	SiteOrigin string
	// Mock records a paid payment and grants the membership with no money moving.
	Mock bool
}

// ConfigFromEnv reads the Stripe settings. Mock mode needs STRIPE_MOCK_MODE=true
// and a local run, which is one whose AUTH_URL is http://: the TypeScript switched
// the flag off under NODE_ENV=production, Go has no NODE_ENV, and a deployment that
// forgot the difference must fail closed, not mint free memberships.
func ConfigFromEnv(getenv func(string) string) Config {
	c := Config{
		SecretKey:      getenv("STRIPE_SECRET_KEY"),
		PublishableKey: getenv("NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY"),
		WebhookSecret:  getenv("STRIPE_WEBHOOK_SECRET"),
		SiteOrigin:     judging.PortalOrigin(getenv("AUTH_URL")),
		Mock:           getenv("STRIPE_MOCK_MODE") == "true" && strings.HasPrefix(getenv("AUTH_URL"), "http://"),
	}
	if c.SecretKey != "" {
		c.Client = stripego.NewClient(c.SecretKey)
	}
	return c
}

// Service is query.v1.StripeService.
type Service struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	cfg   Config
	audit *audit.Recorder
	now   func() time.Time
}

// New reads and writes through pool.
func New(pool *pgxpool.Pool, cfg Config) *Service {
	return &Service{pool: pool, q: dbq.New(pool), cfg: cfg, audit: audit.New(pool), now: time.Now}
}

const (
	msgUnavailable     = "Payment service is currently unavailable. Please try again later."
	msgTempUnavailable = "Payment service is temporarily unavailable. Please try again later."
	msgNoPayment       = "No payment found with that email. Please check the email you used during checkout."
	msgAlreadyLinked   = "This payment has already been linked to an account."
	membershipType     = "membership"
)

// unavailable is how every Stripe failure reaches a member: the response must not
// leak whether the key is missing, invalid or in the wrong mode.
func unavailable(message string) error { return rpc.Refuse(connect.CodeUnavailable, message) }

// securityEvent records a refusal the officers should see.
func securityEvent(ctx context.Context, identifier, details string) {
	rpc.EventsFrom(ctx).Record(guard.Event{Type: guard.ValidationError, Identifier: identifier, Details: details})
}

// requireStripe is the Stripe client for taking a new payment. Members see a
// generic outage, and the cause goes to the security log.
func (s *Service) requireStripe(ctx context.Context, userID string) (*stripego.Client, error) {
	if s.cfg.SecretKey != "" && s.cfg.PublishableKey != "" {
		// Secret and publishable keys must be the same Stripe mode. An intent minted
		// with a test secret cannot be confirmed by a live publishable key, and
		// Stripe.js reports that as a vague client-side error. A restricted key
		// (rk_live_) is a live key too.
		secretIsLive := strings.HasPrefix(s.cfg.SecretKey, "sk_live") || strings.HasPrefix(s.cfg.SecretKey, "rk_live")
		if secretIsLive != strings.HasPrefix(s.cfg.PublishableKey, "pk_live") {
			securityEvent(ctx, "stripe-config", "Stripe unavailable: secret and publishable keys are for different modes (live vs test)")
			return nil, unavailable(msgUnavailable)
		}
	}
	if s.cfg.Client == nil {
		securityEvent(ctx, userID, "Stripe unavailable: STRIPE_SECRET_KEY is not set on this deployment")
		return nil, unavailable(msgUnavailable)
	}
	return s.cfg.Client, nil
}

// user is the account row the payment flows read: the name and the email. A person
// with no row reads as empty, as the TypeScript read an undefined row.
type user struct{ email, name string }

func (s *Service) user(ctx context.Context, q *dbq.Queries, id string) (user, error) {
	row, err := q.UserEmailName(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return user{}, nil
	}
	if err != nil {
		return user{}, err
	}
	u := user{email: row.Email}
	if row.Name != nil {
		u.name = *row.Name
	}
	return u, nil
}

// splitOnSpace is name.split(" ") read as a first and last name: the first
// piece, and every later piece joined by a space, or "Member" when that is empty.
// It is not membership.SplitName, which splits on any run of white space and
// differs for a name with two spaces in a row, which the checkout stored as is.
// An empty first piece stays empty when keepEmptyFirst is set, because the confirm
// step read it with ?? and the others with ||.
func splitOnSpace(name string, keepEmptyFirst bool) (first, last string) {
	parts := strings.Split(name, " ")
	first = parts[0]
	if first == "" && !keepEmptyFirst {
		first = "Member"
	}
	if last = strings.Join(parts[1:], " "); last == "" {
		last = "Member"
	}
	return first, last
}

// nameOrMember is user?.name || "Member".
func nameOrMember(u user) string {
	if u.name == "" {
		return "Member"
	}
	return u.name
}

// utf16Len is the length JavaScript gives a string, which zod's length rules count.
func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// grant gives the person the term a payment bought. It joins the transaction tx
// as a savepoint, or runs alone on the pool.
func (s *Service) grant(ctx context.Context, db membership.DB, g membership.Grant) error {
	return membership.CreateOrUpdateMembership(ctx, db, g, s.now())
}

// granted counts a grant that went through.
func granted(source string, plan membership.Plan) {
	metrics.MembershipGrants.WithLabelValues(source, string(plan)).Inc()
}

// clearCaches evicts everything that reports a membership. A method that names its
// eviction in the contract is covered there; this is for the member's own keys.
func clearCaches(ctx context.Context, userID string) {
	portalctx.ClearMembershipCaches(rpc.CacheFrom(ctx), userID)
}

// stamp is the time a row is written at, in whole milliseconds as a JavaScript
// Date holds it.
func (s *Service) stamp() time.Time { return jstime.Millis(s.now()) }
