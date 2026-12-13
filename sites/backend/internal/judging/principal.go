package judging

import (
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Who is sitting at the judge desk. Two kinds of judge:
//
//	member  a signed-in portal user with an approved judge row for the edition, or
//	        any active staff admin. Their judging_judge row is created the first
//	        time they reach the desk.
//	guest   someone who scanned a room's QR code without such an account. The scan
//	        starts a guest session (cookie = raw token, database = its sha256);
//	        typing a name creates their judging_judge row and seats them in that
//	        room. A guest judges only the room's challenge and what sits below it,
//	        and the session ends when the link is revoked, the room archived, or
//	        eight hours pass. Scanning another room's code from the same browser
//	        moves them to a new session for the same judge row.

// What a guest sees until an organizer lets them in, and when the session is over.
const (
	GuestNotAdmitted  = "Waiting for an organizer to let you in."
	GuestSessionEnded = "Your guest judging session has ended. Scan the QR code at your room or table again to keep judging."
)

// What a member judge sees when staff have not checked them in. Staff can open the
// desk without applying, but they have no pass to show.
const (
	JudgeNotCheckedIn = "Check in at the registration desk before you start judging."
	JudgeNotOnRoster  = "You are not on this edition's judge roster. Ask an organizer to add you as a judge, then check in at the registration desk."
)

// The two kinds of principal.
const (
	KindMember = "member"
	KindGuest  = "guest"
)

// Principal is who is at the desk. Fields marked member or guest are set for that
// kind only.
type Principal struct {
	Kind        string
	HackathonID string
	// JudgeID and DisplayName are the judging_judge row: always set for a member,
	// and empty for a guest who has not given a name.
	JudgeID, DisplayName string

	// UserID is the portal account of a member.
	UserID string
	// RosterID is the judge roster row (judge.id) behind a member, which is also
	// what their check-in pass carries. Nil for staff judging with no roster row.
	RosterID *string
	// CheckedInAt is when staff checked the member in at the registration desk.
	CheckedInAt *time.Time

	// SessionID, LinkID and RoomID are the guest's session, the link it came in
	// through and that link's room. RoomChallengeID is the challenge the room serves.
	SessionID, LinkID, RoomID, RoomChallengeID string
	// Admitted says an organizer has let this guest in. Anyone who holds the room's
	// code gets a session, so until then the guest cannot judge.
	Admitted bool
	// AccountIDs are the portal accounts this guest has shown: the one signed in
	// when the code was scanned, and the one signed in now. A guest is on a
	// project's team when any of them is.
	AccountIDs []string
}

// CanJudge says the principal is a judge: any member, or a guest who has given a
// name.
func (p *Principal) CanJudge() bool { return p.JudgeID != "" && p.DisplayName != "" }

// CheckedIn says whether the person at the desk has been seen at the registration
// desk. Guests are let in by an organizer instead (Admitted), so they pass here.
// Staff are judges like anyone: with no roster row they have nothing to check in,
// so they do not pass either.
func (p *Principal) CheckedIn() bool { return p.Kind == KindGuest || p.CheckedInAt != nil }

// AssertCheckedIn is the one gate in front of everything a member judge writes at
// the desk. Reads stay open so the judge can see the desk and their pass.
func (p *Principal) AssertCheckedIn() error {
	if p.CheckedIn() {
		return nil
	}
	if p.Kind == KindMember && p.RosterID == nil {
		return rpc.Refuse(connect.CodePermissionDenied, JudgeNotOnRoster)
	}
	return rpc.Refuse(connect.CodePermissionDenied, JudgeNotCheckedIn)
}

// DB is the pool: reads on it, and transactions from Begin.
type DB interface {
	dbq.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// MemberInput names a portal user and an edition. UserName is the session's name,
// the fallback for a staff judge's display name.
type MemberInput struct{ UserID, HackathonID, UserName string }

// ResolveMemberJudge is the member judge the user is for this edition, or nil when
// they are neither an approved judge nor staff. It creates their judging_judge row
// on first use.
func ResolveMemberJudge(ctx context.Context, db dbq.DBTX, in MemberInput, now time.Time) (*Principal, error) {
	q := dbq.New(db)
	rostered, err := q.JudgingRosteredJudge(ctx, dbq.JudgingRosteredJudgeParams{UserID: in.UserID, HackathonID: in.HackathonID})
	onRoster := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	if !onRoster {
		admin, err := q.ActiveAdmin(ctx, in.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !auth.IsStaff(admin.Role) || auth.Expired(&admin, now) {
			return nil, nil
		}
	}

	find := dbq.JudgingMemberJudgeParams{HackathonID: in.HackathonID, UserID: &in.UserID}
	judge, err := q.JudgingMemberJudge(ctx, find)
	if errors.Is(err, pgx.ErrNoRows) {
		// Staff reach this with an edition id from the URL; a roster row already
		// proves the edition exists. A missing one would otherwise fail the foreign
		// key as a 500.
		if !onRoster {
			if _, err := AssertHackathonExists(ctx, db, in.HackathonID); err != nil {
				return nil, err
			}
		}
		displayName := "Judge"
		if rostered.Name != nil && jstext.Trim(*rostered.Name) != "" {
			displayName = jstext.Trim(*rostered.Name)
		} else if jstext.Trim(in.UserName) != "" {
			displayName = jstext.Trim(in.UserName)
		}
		var inserted dbq.JudgingMemberJudgeInsertRow
		inserted, err = q.JudgingMemberJudgeInsert(ctx, dbq.JudgingMemberJudgeInsertParams{
			HackathonID: in.HackathonID, UserID: &in.UserID, DisplayName: displayName,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// A parallel first request created it between the read and the insert.
			judge, err = q.JudgingMemberJudge(ctx, find)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, errors.New("a member judge row was neither found nor created")
			}
		} else {
			judge = dbq.JudgingMemberJudgeRow(inserted)
		}
	}
	if err != nil {
		return nil, err
	}

	p := &Principal{Kind: KindMember, HackathonID: in.HackathonID, UserID: in.UserID, JudgeID: judge.ID, DisplayName: judge.DisplayName}
	if onRoster {
		p.RosterID = &rostered.ID
		p.CheckedInAt = rostered.CheckedInAt
	}
	return p, nil
}

// resolveGuestSession is the live guest session a raw cookie token belongs to, or
// nil.
func resolveGuestSession(ctx context.Context, db dbq.DBTX, token string, now time.Time) (*Principal, error) {
	row, err := dbq.New(db).JudgingLiveGuestSession(ctx, dbq.JudgingLiveGuestSessionParams{TokenHash: HashGuestToken(token), Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// A session from before judges had to sign in has no account to check against the
	// teams, so it no longer judges: the guest scans again, signed in.
	if row.UserID == nil {
		return nil, nil
	}
	p := &Principal{
		Kind: KindGuest, HackathonID: row.HackathonID,
		SessionID: row.SessionID, LinkID: row.LinkID, RoomID: row.RoomID, RoomChallengeID: row.RoomChallengeID,
		Admitted: row.AdmittedAt != nil, AccountIDs: []string{},
	}
	if row.JudgeID != nil {
		p.JudgeID = *row.JudgeID
	}
	if row.DisplayName != nil {
		p.DisplayName = *row.DisplayName
	}
	p.AccountIDs = append(p.AccountIDs, *row.UserID)
	return p, nil
}

// DeskInput says who is asking for the desk of an edition. UserID is empty when
// signed out. GuestToken is the guest cookie's value, which the Next server sends
// in x-query-judge-guest.
type DeskInput struct{ HackathonID, UserID, UserName, GuestToken string }

// ResolveDeskPrincipal is the desk principal for a request: the signed-in member
// judge if there is one, otherwise the guest the cookie belongs to, as long as the
// guest's room is in this edition. It is nil when neither applies.
func ResolveDeskPrincipal(ctx context.Context, db dbq.DBTX, in DeskInput, now time.Time) (*Principal, error) {
	if in.UserID != "" {
		member, err := ResolveMemberJudge(ctx, db, MemberInput{UserID: in.UserID, HackathonID: in.HackathonID, UserName: in.UserName}, now)
		if err != nil || member != nil {
			return member, err
		}
	}
	if in.GuestToken == "" {
		return nil, nil
	}
	guest, err := resolveGuestSession(ctx, db, in.GuestToken, now)
	if err != nil || guest == nil || guest.HackathonID != in.HackathonID {
		return nil, err
	}
	// Signed in as someone who is not a judge: their account counts too, whether or
	// not they were signed in when they scanned.
	if in.UserID != "" && !slices.Contains(guest.AccountIDs, in.UserID) {
		guest.AccountIDs = append(guest.AccountIDs, in.UserID)
	}
	return guest, nil
}

// SeatJudge seats a judge in a room: it closes whatever room they were in and opens
// a presence in this one. Sitting down where they already are only refreshes the
// heartbeat. Run it inside a transaction.
func SeatJudge(ctx context.Context, tx dbq.DBTX, judgeID, roomID, hackathonID string, now time.Time) error {
	q := dbq.New(tx)
	// One open presence per judge. Locking the judge row first makes two seatings
	// at once take turns instead of tripping the unique index.
	if _, err := q.JudgingJudgeLock(ctx, judgeID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	open, err := q.JudgingPresenceOpen(ctx, judgeID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err == nil {
		if open.RoomID == roomID {
			return q.JudgingPresenceTouch(ctx, dbq.JudgingPresenceTouchParams{ID: open.ID, LastSeenAt: now})
		}
		if err := q.JudgingPresenceLeave(ctx, dbq.JudgingPresenceLeaveParams{ID: open.ID, Now: now}); err != nil {
			return err
		}
	}
	return q.JudgingPresenceJoin(ctx, dbq.JudgingPresenceJoinParams{JudgeID: judgeID, RoomID: roomID, HackathonID: hackathonID, JoinedAt: now})
}

// NamedGuest is the judge a guest became by giving a name.
type NamedGuest struct{ JudgeID, DisplayName string }

// NameGuest gives a guest a name: it creates their judge row and seats them in the
// room their link opened. A second call (a double tap, two tabs) returns the judge
// the first one created.
func NameGuest(ctx context.Context, db DB, guest *Principal, displayName string, now time.Time) (NamedGuest, error) {
	var named NamedGuest
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		session, err := q.JudgingGuestSessionForNaming(ctx, dbq.JudgingGuestSessionForNamingParams{ID: guest.SessionID, ExpiresAt: now})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.Refuse(connect.CodeUnauthenticated, GuestSessionEnded)
		}
		if err != nil {
			return err
		}

		if session.JudgeID != nil {
			existing, err := q.JudgingJudgeByID(ctx, *session.JudgeID)
			if err == nil {
				named = NamedGuest{existing.ID, existing.DisplayName}
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}

		judge, err := q.JudgingGuestJudgeInsert(ctx, dbq.JudgingGuestJudgeInsertParams{HackathonID: guest.HackathonID, DisplayName: displayName})
		if err != nil {
			return err
		}
		if err := q.JudgingGuestSessionName(ctx, dbq.JudgingGuestSessionNameParams{ID: guest.SessionID, JudgeID: &judge.ID, Now: now}); err != nil {
			return err
		}
		// A seat tells the board the room is staffed and open to presentations, so a
		// guest takes one when an organizer lets them in, not for giving a name.
		if session.AdmittedAt != nil {
			if err := SeatJudge(ctx, tx, judge.ID, session.RoomID, guest.HackathonID, now); err != nil {
				return err
			}
		}
		named = NamedGuest{judge.ID, judge.DisplayName}
		return nil
	})
	return named, err
}

// What a scan of a room's QR code came to.
const (
	// ActivationInvalid is a bad signature, a revoked link or an archived room.
	ActivationInvalid = "invalid"
	// ActivationMember is a member judge, now seated in the room if staff have
	// checked them in.
	ActivationMember = "member"
	// ActivationGuest is a guest, with a session.
	ActivationGuest = "guest"
)

// Activation is the result of ActivateRoomLink.
type Activation struct {
	Kind        string
	HackathonID string
	RoomID      string
	// Token is the cookie to set for a guest, or empty when the browser already
	// holds a live session for this link and keeps it. ExpiresAt is when that
	// session ends.
	Token     string
	ExpiresAt *time.Time
}

// ActivateInput is a scanned link and who scanned it. UserID and UserName are the
// signed-in user's, empty when signed out. GuestToken is the guest cookie the
// browser sent, if any.
type ActivateInput struct{ LinkID, Sig, UserID, UserName, GuestToken string }

// carriedGuest is the judge a guest browser already is in this edition: the named
// session its cookie holds, live or lapsed within GuestCarryOver.
type carriedGuest struct {
	sessionID, judgeID string
	userID             *string
	admittedAt         *time.Time
	admittedByID       *string
}

// carried is nil for an unnamed session, one bound to another account, another edition's session, one an
// organiser revoked, or one that lapsed longer ago.
func carried(ctx context.Context, db dbq.DBTX, token, hackathonID, userID string, now time.Time) (*carriedGuest, error) {
	row, err := dbq.New(db).JudgingGuestSessionByToken(ctx, HashGuestToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row.JudgeID == nil || row.UserID == nil || *row.UserID != userID || row.RevokedAt != nil || row.HackathonID != hackathonID || now.Sub(row.ExpiresAt) > GuestCarryOver {
		return nil, nil
	}
	return &carriedGuest{row.ID, *row.JudgeID, row.UserID, row.AdmittedAt, row.AdmittedByID}, nil
}

// ActivateRoomLink is what scanning a room's QR code does, for the /judge/activate
// route. A signed-in member judge is seated in the room. Anyone else gets a guest
// session, unless their browser already has a live one from this same link:
// scanning twice must not turn a named guest into a new, nameless one. A named
// guest scanning a different room's code keeps their judge row.
func ActivateRoomLink(ctx context.Context, db DB, signer *Signer, in ActivateInput, now time.Time) (Activation, error) {
	invalid := Activation{Kind: ActivationInvalid}
	if !signer.Verify(in.LinkID, in.Sig) {
		return invalid, nil
	}
	q := dbq.New(db)
	link, err := q.JudgingOpenRoomLink(ctx, in.LinkID)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalid, nil
	}
	if err != nil {
		return invalid, err
	}

	if in.UserID != "" {
		member, err := ResolveMemberJudge(ctx, db, MemberInput{UserID: in.UserID, HackathonID: link.HackathonID, UserName: in.UserName}, now)
		if err != nil {
			return invalid, err
		}
		if member != nil {
			// A judge staff have not checked in is not counted as in the room, the way
			// joinRoom refuses them a seat: the desk tells them why.
			if member.CheckedInAt != nil {
				err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
					return SeatJudge(ctx, tx, member.JudgeID, link.RoomID, link.HackathonID, now)
				})
				if err != nil {
					return invalid, err
				}
			}
			return Activation{Kind: ActivationMember, HackathonID: link.HackathonID, RoomID: link.RoomID}, nil
		}
	}

	var moved *carriedGuest
	if in.GuestToken != "" {
		current, err := resolveGuestSession(ctx, db, in.GuestToken, now)
		if err != nil {
			return invalid, err
		}
		// Only for the account the session is bound to: on a shared browser the next
		// person must not inherit the last one's admission or teams.
		if current != nil && current.LinkID == in.LinkID && slices.Contains(current.AccountIDs, in.UserID) {
			return Activation{Kind: ActivationGuest, HackathonID: link.HackathonID, RoomID: link.RoomID}, nil
		}
		// A named guest scanning another room's code is the same judge: the new
		// session keeps their judge row, so they skip the name gate and their scores
		// stay under one name.
		if moved, err = carried(ctx, db, in.GuestToken, link.HackathonID, in.UserID, now); err != nil {
			return invalid, err
		}
	}

	token := NewGuestToken()
	expiresAt := now.Add(GuestSession)
	started := false
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Everything above was read before this transaction, and an organizer can
		// revoke in between. Lock the link and look again, so a revoke that commits
		// first ends this scan, and one that comes after waits for the session to
		// exist and then signs it out with the rest of the room's.
		if _, err := q.JudgingOpenRoomLinkLock(ctx, in.LinkID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		started = true

		// The session being carried over may have been revoked the same way. If it
		// was, the guest starts again as someone nobody has let in.
		if moved != nil {
			if _, err := q.JudgingGuestSessionLock(ctx, moved.sessionID); errors.Is(err, pgx.ErrNoRows) {
				moved = nil
			} else if err != nil {
				return err
			}
		}
		sameAccount := moved != nil && (in.UserID == "" || moved.userID == nil || in.UserID == *moved.userID)

		insert := dbq.JudgingGuestSessionInsertParams{
			TokenHash: HashGuestToken(token), LinkID: in.LinkID, RoomID: link.RoomID, HackathonID: link.HackathonID,
			ExpiresAt: expiresAt,
		}
		if in.UserID != "" {
			insert.UserID = &in.UserID
		}
		if moved != nil {
			insert.JudgeID, insert.CompletedAt = &moved.judgeID, &now
			// A guest who moves to another room stays who they were: scanning the
			// second time signed out must not shed the account they had. Signing in as
			// someone else is a different person to an organizer, so the admission waits
			// for them again.
			if insert.UserID == nil {
				insert.UserID = moved.userID
			}
		}
		if sameAccount {
			insert.AdmittedAt, insert.AdmittedByID = moved.admittedAt, moved.admittedByID
		}
		if err := q.JudgingGuestSessionInsert(ctx, insert); err != nil {
			return err
		}
		if moved == nil {
			return nil
		}

		// The browser moves to the new session. The old one ends now rather than
		// counting as a guest in the room they left until it lapses.
		if err := q.JudgingGuestSessionEnd(ctx, dbq.JudgingGuestSessionEndParams{ID: moved.sessionID, ExpiresAt: now}); err != nil {
			return err
		}
		if sameAccount && moved.admittedAt != nil {
			return SeatJudge(ctx, tx, moved.judgeID, link.RoomID, link.HackathonID, now)
		}
		// Not let in as who they are now, so no seat anywhere: the one they had in
		// the room they left must not go on counting.
		_, err := q.JudgingStandJudgesUp(ctx, dbq.JudgingStandJudgesUpParams{Now: now, JudgeIds: []string{moved.judgeID}})
		return err
	})
	if err != nil {
		return invalid, err
	}
	if !started {
		return invalid, nil
	}
	return Activation{Kind: ActivationGuest, HackathonID: link.HackathonID, RoomID: link.RoomID, Token: token, ExpiresAt: &expiresAt}, nil
}
