package discord

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
)

// Keeping what Discord holds in step with what the site knows. Roles come from
// Linked Roles metadata, which only the person's own token can change, so the
// token kept at link time (tokens.go) is what lets a removed judge, an ended
// volunteer term, a withdrawn hacker or an unlink actually take the role back. A
// link made before tokens were kept has none, and cannot be revoked here.

// SyncResult is how one person's sync ended.
type SyncResult string

const (
	Synced    SyncResult = "synced"
	Unchanged SyncResult = "unchanged"
	Off       SyncResult = "off"
	Unlinked  SyncResult = "unlinked"
	NoToken   SyncResult = "no_token"
	Revoked   SyncResult = "revoked"
	Failed    SyncResult = "failed"
)

const (
	// syncBatch is what one request syncs inline for a batch change: at most this
	// many people, and no longer than the budget. Whoever is left is already marked
	// pending, and the daily job picks them up.
	syncBatch    = 100
	inlineBudget = 15 * time.Second
	// SweepBatch is what one run of the daily job takes: at most this many people,
	// and no longer than the budget (the route it runs in has other work and a
	// caller that gives up). What it does not reach is still pending, and the next
	// day's run is first to it. The budget is what bounds a run; the count only
	// caps it. At 15 a day, ending an edition with 800 linked hackers took weeks.
	SweepBatch  = 200
	sweepBudget = 20 * time.Second
	// unreachable is what roles_sig holds for a link whose tokens are missing or
	// will not open (made before tokens were kept, or sealed under a secret since
	// changed). No sync can serve it, so it is not pending: it stays out of the
	// daily job rather than being tried, and taking a slot, every day. Linking
	// again repairs it.
	unreachable = "unreachable"
	// lockWait is how long a person's turn waits, so a holder that hangs does not
	// hold everyone behind it for ever.
	lockWait = "30s"
)

// withLock runs fn holding this person's Discord lock, so a sync, a link and an
// unlink for one person take turns. Without it they interleave: a refresh token
// is single use, so two runs that both refresh leave one with invalid_grant and
// the link dropped; and two reads of "what Discord has" can be written back in
// the wrong order, or a sync that read the old link can publish roles onto an
// account an unlink has just cleared.
//
// It is a transaction-scoped advisory lock, held on the transaction fn is given
// for the whole of derive, refresh, publish and write-back, across the Discord
// calls (each has an 8 second timeout). Everything inside must use that tx, never
// the pool: another connection that asked for the same lock would wait on this
// one forever. Calls made through tx that open a transaction of their own become
// savepoints.
//
// Network failures are caught at the call, so an unreachable Discord does not
// roll the transaction back: a rotated token pair stored a moment earlier stays
// stored.
func (d *Discord) withLock(ctx context.Context, userID string, fn func(tx pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "select set_config('lock_timeout', $1, true)", lockWait); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended($1, 0))", "discord:"+userID); err != nil {
			return err
		}
		return fn(tx)
	})
}

var errBotRolesStay = errors.New("discord: the bot could not take the roles off a revoked link")

// publish puts the metadata on Discord with the link's token. A refused access
// token is refreshed once and tried again.
// It also returns the access token it used, for the bot's join.
func (d *Discord) publish(ctx context.Context, c conn, l dbq.DiscordLink, m Metadata) (SyncResult, string, error) {
	row := l
	for _, force := range []bool{false, true} {
		tok, err := d.accessTokenFor(ctx, c, row, force, false)
		if err != nil {
			return "", "", err
		}
		if tok.reason != "" {
			return SyncResult(tok.reason), "", nil
		}
		row = tok.row
		res, err := d.api().putRoleConnection(ctx, tok.token, row.DiscordUsername, m)
		if err != nil {
			slog.WarnContext(ctx, "discord sync: publish did not reach Discord", "err", safeMessage(err))
			return Failed, "", nil
		}
		if res.ok() {
			return "published", tok.token, nil
		}
		if r := refused(ctx, "role-connection", res); r.status != 401 || force {
			return Failed, "", nil
		}
	}
	return Failed, "", nil
}

// zeroRoles clears every role the link published. Used before the link is
// unlinked or replaced by another Discord account. NoToken and Revoked mean there
// is nothing more this site can do for that account; Failed means it could not be
// reached and the caller should not go on.
func (d *Discord) zeroRoles(ctx context.Context, c conn, l dbq.DiscordLink) (SyncResult, error) {
	if !d.Ready() {
		return Off, nil
	}
	// The bot's roles go first, and need no token.
	if d.botOn() && !d.dropBotRoles(ctx, l.DiscordUserID) {
		return Failed, nil
	}
	if l.RolesSig != nil && *l.RolesSig == ZeroMetadata.Signature() {
		return "cleared", nil
	}
	res, _, err := d.publish(ctx, c, l, ZeroMetadata)
	if res == "published" {
		res = "cleared"
	}
	return res, err
}

func (d *Discord) syncOne(ctx context.Context, c conn, userID string) (SyncResult, error) {
	q := dbq.New(c)
	l, err := q.DiscordLinkOfUser(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Unlinked, nil
	}
	if err != nil {
		return "", err
	}

	// The same edition the link flow would pick, so a sync and a fresh link
	// publish the same thing.
	in, err := d.ContextFor(ctx, c, userID, nil)
	if err != nil {
		return "", err
	}
	metadata := ZeroMetadata
	if in != nil && in.Roles.Any() {
		hacker, err := HackerPayloadFor(ctx, c, in, nil)
		if err != nil {
			return "", err
		}
		metadata = MetadataFor(in.Roles, hacker)
	}
	signature := metadata.Signature()
	if l.RolesSig != nil && *l.RolesSig == signature {
		// Still a try: the daily job takes the oldest try first, and a volunteer
		// whose staff term ended but who still volunteers at a live edition stays
		// on its list. Untouched, fifteen of them would fill every run. The time
		// only: writing the signature back could undo a pending mark made since.
		now := d.now()
		return Unchanged, q.SetSyncAttempted(ctx, dbq.SetSyncAttemptedParams{UserID: userID, DiscordUserID: l.DiscordUserID, SyncAttemptedAt: &now})
	}

	result, access, err := d.publish(ctx, c, l, metadata)
	if err != nil {
		return result, err
	}
	if result == Revoked && d.botOn() && !d.dropBotRoles(ctx, l.DiscordUserID) {
		// The link was dropped when the token was refused. Failing the turn rolls
		// that back, so the next try finds the link and removes the roles.
		return "", errBotRolesStay
	}
	if result == Revoked {
		return result, nil
	}
	// A link with no usable token still has its roles kept in step: the bot needs
	// the bot token, not the person's.
	if (result == "published" || result == NoToken) && d.botOn() && !d.botRoles(ctx, l.DiscordUserID, access, metadata) {
		result = Failed
	}
	// What the link now says Discord has. A sync that did not land leaves it
	// pending (null), so the daily job tries again; nothing reads as done that is
	// not. A link with no usable token is set aside instead: trying it again
	// cannot help. With the bot it is in step like any other, and keeps its
	// signature, so the daily job still finds a volunteer whose term ends.
	var sig *string
	switch {
	case result == "published", result == NoToken && d.botOn():
		sig = &signature
	case result == NoToken:
		s := unreachable
		sig = &s
	}
	now := d.now()
	written, err := q.SetSyncResult(ctx, dbq.SetSyncResultParams{UserID: userID, DiscordUserID: l.DiscordUserID, RolesSig: sig, SyncAttemptedAt: &now, ReadEpoch: l.RolesEpoch})
	if err == nil && written == 0 {
		// Marked pending after this sync read the link (the epoch moved): the mark
		// stays, and only the try is recorded.
		err = q.SetSyncAttempted(ctx, dbq.SetSyncAttemptedParams{UserID: userID, DiscordUserID: l.DiscordUserID, SyncAttemptedAt: &now})
	}
	if result == "published" {
		result = Synced
	}
	return result, err
}

// MarkRolesPending marks people's links as owing a sync. Call it inside the
// transaction of the change that can revoke their roles, so the debt exists
// whenever the change does, however many people it touched and whether or not
// this request gets to Discord. People with no link are untouched.
func MarkRolesPending(ctx context.Context, c dbq.DBTX, userIDs []string) error {
	if len(userIDs) == 0 {
		return nil
	}
	return dbq.New(c).MarkDiscordRolesPending(ctx, slices.Compact(slices.Sorted(slices.Values(userIDs))))
}

// MarkEditionRolesPending marks every linked person who holds a role for one
// edition as owing a sync, for when the edition ends. That is its participants,
// its judges, those approved to volunteer at it, and the volunteer staff tier,
// whose role follows whichever editions are live. It returns the ones it marked.
// Call it inside the transaction of the status change, like MarkRolesPending; the
// daily job clears whoever the request does not reach.
func MarkEditionRolesPending(ctx context.Context, c dbq.DBTX, hackathonID string) ([]string, error) {
	return dbq.New(c).MarkEditionRolesPending(ctx, hackathonID)
}

// MarkStatusChangePending marks who an edition's status change from one status
// to another can move a role for: everyone, as MarkEditionRolesPending, when it
// ends or reopens, otherwise only its approved volunteers and the volunteer staff
// tier, whose role is all that opening or closing registration decides.
func MarkStatusChangePending(ctx context.Context, c dbq.DBTX, hackathonID, from, to string) ([]string, error) {
	if IsOverEdition(from) != IsOverEdition(to) {
		return MarkEditionRolesPending(ctx, c, hackathonID)
	}
	return dbq.New(c).MarkEditionVolunteersPending(ctx, hackathonID)
}

// SyncRoles re-derives what the person holds now and publishes it, or all zeros
// when they hold nothing. Call it after the change that could revoke or grant a
// role has committed. It never fails into that change: it logs, and the only
// record that Discord was not updated is the log and the pending mark.
func (d *Discord) SyncRoles(ctx context.Context, userID string) SyncResult {
	if !d.Ready() {
		return Off
	}
	ctx, cancel := detached(ctx)
	defer cancel()
	var result SyncResult
	err := d.withLock(ctx, userID, func(tx pgx.Tx) (err error) {
		result, err = d.syncOne(ctx, tx, userID)
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "discord sync failed", "user", userID, "err", safeMessage(err))
		// The locked turn rolled back, so say a sync is still owed.
		_ = MarkRolesPending(ctx, d.pool, []string{userID})
		return Failed
	}
	return result
}

// SyncRolesFor is the same for many people (a batch status change, a ban). Only
// people with a link are touched, a few at a time, at most 100 of them and for no
// longer than the budget (zero is 15 seconds). The change that called this has
// already marked every one of them pending, so whoever is not reached is left to
// the daily job.
func (d *Discord) SyncRolesFor(ctx context.Context, userIDs []string, budget time.Duration) {
	if !d.Ready() || len(userIDs) == 0 {
		return
	}
	if budget == 0 {
		budget = inlineBudget
	}
	stopAt := d.opts.Now().Add(budget)
	linked, err := dbq.New(d.pool).LinkedUsers(ctx, dbq.LinkedUsersParams{Limit: syncBatch, UserIds: slices.Compact(slices.Sorted(slices.Values(userIDs)))})
	if err != nil {
		slog.ErrorContext(ctx, "discord batch sync failed", "err", safeMessage(err))
		return
	}
	for i := 0; i < len(linked) && d.opts.Now().Before(stopAt); i += 5 {
		var wg sync.WaitGroup
		for _, id := range linked[i:min(i+5, len(linked))] {
			wg.Go(func() { d.SyncRoles(ctx, id) })
		}
		wg.Wait()
	}
}

// SweepOptions bound one run of the daily job. Zero values are the defaults.
type SweepOptions struct {
	// Limit is people per run.
	Limit int32
	// Budget is wall-clock time per run.
	Budget time.Duration
}

// SweepExpired is the daily sweep. Two kinds of link are owed a sync: those marked
// pending (a change that could revoke their roles that this site has not yet told
// Discord about, because the request ran out of time or Discord was down) and
// volunteers whose published volunteer is still 1 although their term has expired
// or been switched off, which has no event of its own. Capped, and the link tried
// longest ago goes first, so one that keeps failing cannot hold the rest.
func (d *Discord) SweepExpired(ctx context.Context, o SweepOptions) (checked, synced int) {
	if !d.Ready() {
		return 0, 0
	}
	if o.Limit == 0 {
		o.Limit = SweepBatch
	}
	if o.Budget == 0 {
		o.Budget = sweepBudget
	}
	now := d.now()
	ids, err := dbq.New(d.pool).ExpiredDiscordLinks(ctx, dbq.ExpiredDiscordLinksParams{Limit: o.Limit, Now: &now, WithBot: d.botOn()})
	if err != nil {
		slog.ErrorContext(ctx, "discord sweep failed", "err", safeMessage(err))
		return 0, 0
	}
	stopAt := d.opts.Now().Add(o.Budget)
	for _, id := range ids {
		if !d.opts.Now().Before(stopAt) {
			break
		}
		checked++
		if d.SyncRoles(ctx, id) == Synced {
			synced++
		}
	}
	return checked, synced
}

// Unlink clears the roles on Discord with the stored token, then forgets the link
// (and the copy on each of the person's registrations). It reports false when Discord
// could not be reached to clear them, and then nothing was deleted, so the person
// is not left holding roles the site can no longer take back. A link with no
// stored token is deleted regardless: there is nothing to clear it with.
func (d *Discord) Unlink(ctx context.Context, userID string) bool {
	ctx, cancel := detached(ctx)
	defer cancel()
	done := false
	// Clearing the roles and forgetting the link are one turn: a sync that started
	// before cannot publish onto the account after it is cleared.
	err := d.withLock(ctx, userID, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		l, err := q.DiscordLinkOfUser(ctx, userID)
		switch {
		case err == nil:
			res, err := d.zeroRoles(ctx, tx, l)
			if err != nil {
				return err
			}
			if res == Failed {
				return nil
			}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if err := q.ClearParticipantDiscord(ctx, dbq.ClearParticipantDiscordParams{UserID: userID, UpdatedAt: d.now()}); err != nil {
			return err
		}
		done = true
		return q.DeleteDiscordLink(ctx, userID)
	})
	if err != nil {
		slog.ErrorContext(ctx, "discord unlink failed", "user", userID, "err", safeMessage(err))
		return false
	}
	return done
}
