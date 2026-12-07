package discord

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
)

// The Discord tokens kept on a link, so a role can be taken back later. Only ever
// read here and in sync.go; nothing returns them to a caller.

// skew is how long before a token runs out it is refreshed.
const skew = time.Minute

func (d *Discord) seal(plain, userID string) (*string, error) {
	s, err := SealToken(plain, d.opts.Secret, userID)
	return &s, err
}

// sealed are the encrypted columns for a token set.
type sealed struct {
	access, refresh *string
	expiresAt       *time.Time
}

func (d *Discord) sealTokens(t tokenSet, userID string) (s sealed, err error) {
	if s.access, err = d.seal(t.access, userID); err != nil {
		return s, err
	}
	if t.refresh != "" {
		if s.refresh, err = d.seal(t.refresh, userID); err != nil {
			return s, err
		}
	}
	s.expiresAt = t.expiresAt
	return s, nil
}

// dropLink forgets the link: the link row, and the copy on a registration. Used
// when Discord says the person withdrew the connection, so there is nothing left
// to keep up to date.
func (d *Discord) dropLink(ctx context.Context, c conn, row dbq.DiscordLink) error {
	return pgx.BeginFunc(ctx, c, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.DropLinkOfAccount(ctx, dbq.DropLinkOfAccountParams{UserID: row.UserID, DiscordUserID: &row.DiscordUserID, UpdatedAt: d.now()}); err != nil {
			return err
		}
		return q.DeleteDiscordLinkOfAccount(ctx, dbq.DeleteDiscordLinkOfAccountParams{UserID: row.UserID, DiscordUserID: row.DiscordUserID})
	})
}

// Why no access token could be had for a link.
const (
	noToken = "no_token"
	revoked = "revoked"
	failed  = "failed"
)

type accessToken struct {
	token string
	row   dbq.DiscordLink
	// reason is why there is no token, or empty.
	reason string
}

func samePtr(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

// accessTokenFor is a working access token for the link, refreshing and storing
// the rotated pair when the stored one is near its end (or force, because Discord
// refused it). noToken is a link with none stored, or none that opens: made before
// tokens were kept, or sealed under a secret since changed. revoked is Discord
// saying the person withdrew the connection; the link is dropped.
func (d *Discord) accessTokenFor(ctx context.Context, c conn, row dbq.DiscordLink, force, retried bool) (accessToken, error) {
	access, hasAccess := OpenToken(row.AccessTokenEnc, d.opts.Secret, row.UserID)
	if !force && hasAccess && row.TokenExpiresAt != nil && row.TokenExpiresAt.Sub(d.now()) > skew {
		return accessToken{token: access, row: row}, nil
	}
	refresh, ok := OpenToken(row.RefreshTokenEnc, d.opts.Secret, row.UserID)
	if !ok {
		return accessToken{reason: noToken}, nil
	}

	// A network failure is a refresh that did not happen, not an error to return:
	// the caller is inside a transaction that must still commit.
	res, err := d.api().refresh(ctx, refresh)
	if err != nil {
		slog.WarnContext(ctx, "discord sync: refresh did not reach Discord", "err", safeMessage(err))
		return accessToken{reason: failed}, nil
	}
	if !res.ok() {
		r := refused(ctx, "refresh", res)
		if r.status != http.StatusBadRequest || r.err != "invalid_grant" {
			return accessToken{reason: failed}, nil
		}
		// A refresh token is single use: a run that got there first rotated it.
		// Only a token nobody replaced is really dead.
		latest, err := dbq.New(c).DiscordLinkOfUser(ctx, row.UserID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return accessToken{}, err
		}
		if err == nil && !retried && latest.DiscordUserID == row.DiscordUserID && !samePtr(latest.RefreshTokenEnc, row.RefreshTokenEnc) {
			return d.accessTokenFor(ctx, c, latest, force, true)
		}
		if err := d.dropLink(ctx, c, row); err != nil {
			return accessToken{}, err
		}
		return accessToken{reason: revoked}, nil
	}

	var body tokenBody
	if json.Unmarshal(res.body, &body) != nil {
		return accessToken{reason: failed}, nil
	}
	tokens := body.read(d.now())
	if tokens == nil {
		return accessToken{reason: failed}, nil
	}
	if tokens.refresh == "" {
		tokens.refresh = refresh
	}
	s, err := d.sealTokens(*tokens, row.UserID)
	if err != nil {
		return accessToken{}, err
	}
	err = dbq.New(c).StoreRotatedTokens(ctx, dbq.StoreRotatedTokensParams{
		UserID: row.UserID, DiscordUserID: row.DiscordUserID, AccessTokenEnc: s.access, RefreshTokenEnc: s.refresh, TokenExpiresAt: s.expiresAt,
	})
	if err != nil {
		return accessToken{}, err
	}
	row.AccessTokenEnc, row.RefreshTokenEnc, row.TokenExpiresAt = s.access, s.refresh, s.expiresAt
	return accessToken{token: tokens.access, row: row}, nil
}
