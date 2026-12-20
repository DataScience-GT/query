package discord

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/jstime"
)

// Options configure a Discord. The zero value is the feature off.
type Options struct {
	// Config is the Discord application; nil is the feature off.
	Config *Config
	// Bot assigns the server roles directly; nil leaves them to Linked Roles.
	Bot *Bot
	// Secret is what the stored tokens and the signed state are keyed from. Empty
	// means nothing can be read or written, and every sync is off.
	Secret string
	// API is Discord's address; empty is DefaultAPI.
	API string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Origin is the site's public origin, which the redirect URI hangs from.
	Origin string
}

// Discord is the Discord link. It holds no state of its own: what is shared
// between instances, and between one person's calls, lives in the database.
type Discord struct {
	pool *pgxpool.Pool
	opts Options
}

// New is a Discord that reads and writes through pool.
func New(pool *pgxpool.Pool, o Options) *Discord {
	if o.API == "" {
		o.API = DefaultAPI
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Discord{pool: pool, opts: o}
}

// FromEnv is a Discord configured from the environment.
func FromEnv(pool *pgxpool.Pool, getenv func(string) string) *Discord {
	return New(pool, Options{Config: ConfigFromEnv(getenv), Bot: BotFromEnv(getenv), Secret: TokenSecret(getenv), Origin: siteOrigin(getenv)})
}

// Enabled reports whether the site has Discord settings.
func (d *Discord) Enabled() bool { return d.opts.Config != nil }

// Ready reports whether a link can be made or a token read: the settings and the
// secret are both there.
func (d *Discord) Ready() bool { return d.opts.Config != nil && d.opts.Secret != "" }

// InviteURL is the server invite a first link goes on to.
func (d *Discord) InviteURL() string {
	if d.opts.Config == nil {
		return ""
	}
	return d.opts.Config.InviteURL
}

// RedirectURI is where Discord sends the person back. It does not change.
func (d *Discord) RedirectURI() string { return d.opts.Origin + "/api/discord/callback" }

func (d *Discord) now() time.Time { return jstime.Millis(d.opts.Now()) }

func (d *Discord) api() api { return api{base: d.opts.API, cfg: *d.opts.Config} }

// detached is ctx without its cancellation, for work that has to finish once it
// has begun: the change that asked for it has committed, and a person closing the
// tab must not leave Discord holding roles the site has taken back. The pool has
// no acquire timeout, so the deadline is what bounds it.
func detached(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
}
