package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultAPI is Discord's API. Tests point an API at a local server instead and
// nothing else in this package names it.
const DefaultAPI = "https://discord.com/api/v10"

// callTimeout bounds each Discord call, so a slow Discord cannot hold a person's
// click or the lock one person's changes take turns on.
const callTimeout = 8 * time.Second

// client never follows a redirect to another host: Discord has no reason to send
// one, and the request carries a client secret or a user's token.
var client = &http.Client{Timeout: callTimeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}}

// LinkError is why a link did not go through. The route turns it into the
// ?discord=error&reason= the page reads.
type LinkError string

const (
	NotAccepted   LinkError = "not_accepted"
	BadCode       LinkError = "bad_code"
	RateLimited   LinkError = "rate_limited"
	DiscordDenied LinkError = "discord_denied"
	DiscordError  LinkError = "discord_error"
	AlreadyLinked LinkError = "already_linked"
	BadState      LinkError = "bad_state"
	Cancelled     LinkError = "cancelled"
)

func failureFor(status int) LinkError {
	switch status {
	case http.StatusTooManyRequests:
		return RateLimited
	case http.StatusUnauthorized, http.StatusForbidden:
		return DiscordDenied
	}
	return DiscordError
}

// api is the few Discord HTTP calls the link and the role sync share.
type api struct {
	base string
	cfg  Config
}

// tokenSet is what Discord hands back for a code or a refresh token.
type tokenSet struct {
	access, refresh string
	expiresAt       *time.Time
}

type tokenBody struct {
	AccessToken  string   `json:"access_token"`
	RefreshToken string   `json:"refresh_token"`
	ExpiresIn    *float64 `json:"expires_in"`
}

// read is the token set in a body, or nil when it has no access token.
func (b tokenBody) read(now time.Time) *tokenSet {
	if b.AccessToken == "" {
		return nil
	}
	t := &tokenSet{access: b.AccessToken, refresh: b.RefreshToken}
	if b.ExpiresIn != nil {
		at := now.Add(time.Duration(*b.ExpiresIn*1000) * time.Millisecond).Truncate(time.Millisecond)
		t.expiresAt = &at
	}
	return t
}

// reply is one answer from Discord: its status and body, read in full.
type reply struct {
	status int
	body   []byte
}

func (r reply) ok() bool { return r.status >= 200 && r.status < 300 }

// do sends one request with the call timeout. A network failure is an error; any
// answer, whatever its status, is a reply.
func (a api) do(ctx context.Context, method, path string, header http.Header, body []byte) (reply, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, bytes.NewReader(body))
	if err != nil {
		return reply{}, err
	}
	req.Header = header
	res, err := client.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return reply{res.StatusCode, b}, err
}

func form(v url.Values) (http.Header, []byte) {
	return http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, []byte(v.Encode())
}

// refusal is a refused Discord call: it logs the step, status and Discord's error
// body (never a token; the bodies of failed calls carry only an error code and
// message), and reads retry_after and error from the same body.
type refusal struct {
	status     int
	retryAfter int32
	err        string
}

func refused(ctx context.Context, step string, r reply) refusal {
	text := string(r.body)
	if len(text) > 300 {
		text = text[:300]
	}
	slog.WarnContext(ctx, "discord call refused", "step", step, "status", r.status, "body", text)
	out := refusal{status: r.status}
	var body struct {
		RetryAfter *float64 `json:"retry_after"`
		Error      any      `json:"error"`
	}
	if json.Unmarshal(r.body, &body) == nil {
		if r.status == http.StatusTooManyRequests && body.RetryAfter != nil {
			out.retryAfter = int32(math.Ceil(*body.RetryAfter))
		}
		if s, ok := body.Error.(string); ok {
			out.err = s
		}
	}
	return out
}

// exchangeCode trades the code Discord sent back for tokens.
func (a api) exchangeCode(ctx context.Context, code, redirectURI string) (reply, error) {
	h, b := form(url.Values{
		"client_id": {a.cfg.ClientID}, "client_secret": {a.cfg.ClientSecret},
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirectURI},
	})
	return a.do(ctx, http.MethodPost, "/oauth2/token", h, b)
}

// refresh trades a refresh token for a new access token (and a rotated refresh token).
func (a api) refresh(ctx context.Context, refreshToken string) (reply, error) {
	h, b := form(url.Values{
		"client_id": {a.cfg.ClientID}, "client_secret": {a.cfg.ClientSecret},
		"grant_type": {"refresh_token"}, "refresh_token": {refreshToken},
	})
	return a.do(ctx, http.MethodPost, "/oauth2/token", h, b)
}

// me is the account the access token is for.
func (a api) me(ctx context.Context, accessToken string) (reply, error) {
	return a.do(ctx, http.MethodGet, "/users/@me", http.Header{"Authorization": {"Bearer " + accessToken}}, nil)
}

// putRoleConnection publishes the person's Linked Roles metadata with their own token.
func (a api) putRoleConnection(ctx context.Context, accessToken, platformUsername string, m Metadata) (reply, error) {
	body, err := json.Marshal(map[string]any{
		"platform_name": "Hacklytics", "platform_username": platformUsername, "metadata": m,
	})
	if err != nil {
		return reply{}, err
	}
	h := http.Header{"Authorization": {"Bearer " + accessToken}, "Content-Type": {"application/json"}}
	return a.do(ctx, http.MethodPut, "/users/@me/applications/"+url.PathEscape(a.cfg.ClientID)+"/role-connection", h, body)
}

// safeMessage is an error's text for a log, cut short.
func safeMessage(err error) string {
	s := err.Error()
	if len(s) > 300 {
		s = s[:300]
	}
	return strings.TrimSpace(s)
}
