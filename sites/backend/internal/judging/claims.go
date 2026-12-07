package judging

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	appdb "github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Claiming ties a judged project's team list to portal accounts. A Devpost export
// names each teammate by the email they used on Devpost; a hacker whose portal
// address is the same claims their place in one click, and anyone else opens a
// one-time link an organiser emails to the Devpost address. Portal submissions
// arrive already linked. Whoever holds a place sees the project's rooms, times and
// feedback.

// MaxTeamSize is how many people judging seats on a team.
const MaxTeamSize = 4

// TeamSize is a team's size as judging counts it: the larger of what Devpost
// reported and the rows on the roster, so neither a short export nor a pending
// invite lets a fifth person through.
func TeamSize(participantCount, rosterSize int32) int32 { return max(participantCount, rosterSize) }

// SameEmail reports whether two addresses are the same, ignoring case and
// surrounding space.
func SameEmail(a, b string) bool {
	return strings.EqualFold(jstext.Trim(a), jstext.Trim(b))
}

// NewClaimToken is a fresh claim token: 32 random bytes, URL-safe.
func NewClaimToken() string { return randomToken() }

// ClaimLinkPath is where a claim link lands, relative to the portal origin.
func ClaimLinkPath(hackathonID, token string) string {
	return "/hackathons/" + hackathonID + "/claim?token=" + encodeURIComponent(token)
}

// encodeURIComponent is JavaScript's: it keeps A-Z a-z 0-9 - _ . ! ~ * ' ( ) and
// escapes every other byte of the UTF-8, space as %20.
func encodeURIComponent(s string) string {
	return strings.NewReplacer("+", "%20", "%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*").Replace(url.QueryEscape(s))
}

// ClaimLink is a claim link's state.
type ClaimLink struct {
	Token      *string
	ConsumedAt *time.Time
	ExpiresAt  time.Time
}

// ClaimLinkUsable says whether a link still claims anything: it holds a token,
// nobody used it, and the event has not ended. The event's end is checked as well
// as the stored expiry because organisers can move the end date after links went
// out.
func ClaimLinkUsable(link ClaimLink, eventEnd, now time.Time) bool {
	return link.Token != nil && *link.Token != "" && link.ConsumedAt == nil && link.ExpiresAt.After(now) && eventEnd.After(now)
}

// ClaimTarget is the place a hacker wants to take, nil UserID when it is open.
type ClaimTarget struct {
	UserID       *string
	EntryDeleted bool
	TeamSize     int32
}

// DecideClaim says whether callerID may take a place on a team. A nil target is a
// place that does not exist; heldElsewhere is the title of a live project the
// caller already holds a place on, if any. It returns alreadyYours for a repeat of
// a claim that went through.
func DecideClaim(target *ClaimTarget, callerID string, heldElsewhere string) (alreadyYours bool, err error) {
	if target == nil || target.EntryDeleted {
		return false, rpc.Refuse(connect.CodeNotFound, "That project is no longer in judging. Ask an organizer at the help desk.")
	}
	// A second tap on the same button, or a link opened twice.
	if target.UserID != nil && *target.UserID == callerID {
		return true, nil
	}
	if target.UserID != nil {
		return false, rpc.Refuse(connect.CodeAlreadyExists, "Someone has already claimed this place. If that was not you, tell an organizer.")
	}
	if heldElsewhere != "" {
		return false, rpc.Refuse(connect.CodeAlreadyExists, fmt.Sprintf("You already claimed %s. Each person is on one project per event; an organizer can move you.", heldElsewhere))
	}
	if target.TeamSize > MaxTeamSize {
		return false, rpc.Refuse(connect.CodeFailedPrecondition, "This team lists more than four people. An organizer has to fix the team list before anyone can claim it.")
	}
	return false, nil
}

// One answer for every way an address can fail, so the invite box cannot be used
// to find out who has an account, who checked in or who is on a team.
const inviteUnavailable = "That email cannot be added. Use the address your teammate signs in to the portal with, and check they have been checked in at the event."

// What an invite does when it is allowed.
const (
	InviteAdd = "add"
	// InviteResend is for someone already on the team list and not yet claimed:
	// send them the link again.
	InviteResend = "resend"
)

// Invitee is the one account with the invited email. HeldProject is the live
// project it holds a place on: HeldThis, HeldOther, or "" for none.
type Invitee struct {
	CheckedIn   bool
	HeldProject string
}

// Which team an invitee already has a place on.
const (
	HeldThis  = "this"
	HeldOther = "other"
)

// InviteInput is what DecideInvite decides from. Invitee is nil when no account has
// the email. Listed is a place on this team listed under that email, nil for none;
// ListedClaimed says it was claimed.
type InviteInput struct {
	TeamSize      int32
	Invitee       *Invitee
	Listed        bool
	ListedClaimed bool
}

// DecideInvite says whether an email may be invited onto a team: InviteAdd,
// InviteResend or a refusal.
func DecideInvite(in InviteInput) (string, error) {
	if (in.Listed && in.ListedClaimed) || (in.Invitee != nil && in.Invitee.HeldProject == HeldThis) {
		return "", rpc.Refuse(connect.CodeAlreadyExists, "They are already on your team.")
	}
	if in.Invitee == nil || !in.Invitee.CheckedIn || in.Invitee.HeldProject == HeldOther {
		return "", rpc.Refuse(connect.CodeInvalidArgument, inviteUnavailable)
	}
	if in.Listed {
		return InviteResend, nil
	}
	if in.TeamSize >= MaxTeamSize {
		return "", rpc.Refuse(connect.CodeAlreadyExists, "Your team already has four people, counting anyone added who has not claimed yet.")
	}
	return InviteAdd, nil
}

// IsCheckedIn says whether the user is checked in to the edition.
func IsCheckedIn(ctx context.Context, db dbq.DBTX, hackathonID, userID string) (bool, error) {
	status, err := dbq.New(db).JudgingParticipantStatus(ctx, dbq.JudgingParticipantStatusParams{HackathonID: hackathonID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return status == "checked_in", err
}

// RequireCheckedIn refuses a user who is not checked in. Judging is for hackers in
// the building, the same bar as submitting.
func RequireCheckedIn(ctx context.Context, db dbq.DBTX, hackathonID, userID string) error {
	in, err := IsCheckedIn(ctx, db, hackathonID, userID)
	if err != nil || in {
		return err
	}
	return rpc.Refuse(connect.CodePermissionDenied, "Check in at the event first. Find a volunteer and have your badge scanned, then come back to this page.")
}

// LockConfig takes the edition's config row lock. Every claim and invite write
// takes it first, so they run one at a time per edition and cannot interleave with
// an organiser replacing the project list underneath them. The edition must exist:
// call AssertHackathonExists before this.
func LockConfig(ctx context.Context, tx dbq.DBTX, hackathonID string) (dbq.JudgingConfig, error) {
	if _, err := EnsureConfig(ctx, tx, hackathonID); err != nil {
		return dbq.JudgingConfig{}, err
	}
	return dbq.New(tx).JudgingConfigForUpdate(ctx, hackathonID)
}

// ConfigFlags is the part of the config a hacker's read needs.
type ConfigFlags = dbq.JudgingConfigFlagsRow

// ReadConfigFlags is the config as it stands, without creating one: hacker reads
// never write. An edition with no config row reads as nothing published, no
// emergency and no claims started.
func ReadConfigFlags(ctx context.Context, db dbq.DBTX, hackathonID string) (ConfigFlags, error) {
	flags, err := dbq.New(db).JudgingConfigFlags(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ConfigFlags{}, nil
	}
	return flags, err
}

// HeldPlace is the place a user holds in an edition, with its project. A project an
// organiser pulled still holds the row (the unique index counts it), so the caller
// decides what a pulled project means.
type HeldPlace = dbq.JudgingHeldPlaceRow

// FindHeldPlace is the user's place in the edition, or nil.
func FindHeldPlace(ctx context.Context, db dbq.DBTX, hackathonID, userID string) (*HeldPlace, error) {
	held, err := dbq.New(db).JudgingHeldPlace(ctx, dbq.JudgingHeldPlaceParams{HackathonID: hackathonID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &held, err
}

// LoadRoster is a project's team list in display order. It carries emails: never
// send it to hackers as is.
func LoadRoster(ctx context.Context, db dbq.DBTX, entryID string) ([]dbq.JudgingRosterRow, error) {
	return dbq.New(db).JudgingRoster(ctx, entryID)
}

// RosterSize is how many people a project's team list holds.
func RosterSize(ctx context.Context, db dbq.DBTX, entryID string) (int32, error) {
	return dbq.New(db).JudgingRosterSize(ctx, entryID)
}

// ClaimInput is a hacker taking a place.
type ClaimInput struct {
	HackathonID, MemberID, UserID string
	Now                           time.Time
}

// ClaimedProject is the project a claim landed on.
type ClaimedProject struct{ EntryID, Title string }

// ClaimPlace gives UserID the place MemberID on its team, inside the caller's
// transaction (which must already hold LockConfig). It consumes any live claim link
// for the place, marks claims as started and locks the project inventory: from here
// on a Devpost import may only add.
func ClaimPlace(ctx context.Context, tx dbq.DBTX, in ClaimInput) (ClaimedProject, error) {
	q := dbq.New(tx)
	place, err := q.JudgingPlaceForUpdate(ctx, dbq.JudgingPlaceForUpdateParams{ID: in.MemberID, HackathonID: in.HackathonID})
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ClaimedProject{}, err
	}

	held, err := FindHeldPlace(ctx, tx, in.HackathonID, in.UserID)
	if err != nil {
		return ClaimedProject{}, err
	}
	var heldOther *HeldPlace
	if held != nil && held.MemberID != in.MemberID {
		heldOther = held
	}

	var target *ClaimTarget
	if found {
		size, err := RosterSize(ctx, tx, place.EntryID)
		if err != nil {
			return ClaimedProject{}, err
		}
		target = &ClaimTarget{UserID: place.UserID, EntryDeleted: place.DeletedAt != nil, TeamSize: TeamSize(place.ParticipantCount, size)}
	}
	heldTitle := ""
	if heldOther != nil && heldOther.DeletedAt == nil {
		heldTitle = heldOther.Title
	}
	alreadyYours, err := DecideClaim(target, in.UserID, heldTitle)
	if err != nil {
		return ClaimedProject{}, err
	}
	claimed := ClaimedProject{place.EntryID, place.Title}
	if alreadyYours {
		return claimed, nil
	}

	// A place on a project an organiser pulled would otherwise pin the hacker to it
	// for the rest of the event: one place per person per edition.
	if heldOther != nil && heldOther.DeletedAt != nil {
		if err := q.JudgingPlaceRelease(ctx, heldOther.MemberID); err != nil {
			return ClaimedProject{}, err
		}
	}

	err = q.JudgingPlaceClaim(ctx, dbq.JudgingPlaceClaimParams{ID: place.ID, UserID: &in.UserID, Now: in.Now})
	if appdb.IsUniqueViolation(err) {
		// Promoting portal submissions links users without taking the config lock, so
		// the unique index is the last word on one place per person.
		return ClaimedProject{}, rpc.Refuse(connect.CodeAlreadyExists, "You are already on a project for this event. Refresh the page to see it.")
	}
	if err != nil {
		return ClaimedProject{}, err
	}

	// Claimed by email or by someone else's forwarded link, the place's own link
	// must stop working either way.
	if err := q.JudgingClaimLinkConsume(ctx, dbq.JudgingClaimLinkConsumeParams{MemberID: place.ID, UserID: &in.UserID, Now: in.Now}); err != nil {
		return ClaimedProject{}, err
	}
	if err := MarkClaimsStarted(ctx, tx, in.HackathonID, in.Now); err != nil {
		return ClaimedProject{}, err
	}
	if _, err := LockInventory(ctx, tx, in.HackathonID, &in.UserID, in.Now); err != nil {
		return ClaimedProject{}, err
	}
	return claimed, nil
}

// MarkClaimsStarted records the first claim or the first claim email, whichever
// comes first; later calls keep it.
func MarkClaimsStarted(ctx context.Context, tx dbq.DBTX, hackathonID string, now time.Time) error {
	return dbq.New(tx).JudgingConfigMarkClaimsStarted(ctx, dbq.JudgingConfigMarkClaimsStartedParams{HackathonID: hackathonID, Now: now})
}

// LockPlaceForLink locks an unclaimed place for a claim link to be issued or sent.
// It refuses a place that is taken, on a pulled project, or on a team too big to
// claim.
func LockPlaceForLink(ctx context.Context, tx dbq.DBTX, hackathonID, memberID string) (dbq.JudgingPlaceForUpdateRow, error) {
	place, err := dbq.New(tx).JudgingPlaceForUpdate(ctx, dbq.JudgingPlaceForUpdateParams{ID: memberID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && place.DeletedAt != nil) {
		return place, rpc.Refuse(connect.CodeNotFound, "That team member is not on a project in judging any more.")
	}
	if err != nil {
		return place, err
	}
	if place.UserID != nil {
		return place, rpc.Refuse(connect.CodeAlreadyExists, fmt.Sprintf("%s has already claimed their place, so there is no link to send.", place.Name))
	}
	rosterSize, err := RosterSize(ctx, tx, place.EntryID)
	if err != nil {
		return place, err
	}
	if size := TeamSize(place.ParticipantCount, rosterSize); size > MaxTeamSize {
		return place, rpc.Refuse(connect.CodeFailedPrecondition, fmt.Sprintf("%s lists %d people. Cut the team to four before sending claim links.", place.Title, size))
	}
	return place, nil
}

// IssueClaimToken is the place's live claim token, issued if it has none. A link
// that was used while the place is still unclaimed (its claimer's account was
// deleted) is replaced with a fresh token. The expiry follows the event's current
// end. Call it with the place locked (LockPlaceForLink).
func IssueClaimToken(ctx context.Context, tx dbq.DBTX, hackathonID, memberID string, expiresAt time.Time) (string, error) {
	q := dbq.New(tx)
	token := NewClaimToken()
	err := q.JudgingClaimLinkInsert(ctx, dbq.JudgingClaimLinkInsertParams{MemberID: memberID, HackathonID: hackathonID, Token: &token, ExpiresAt: expiresAt})
	if err != nil {
		return "", err
	}

	link, err := q.JudgingClaimLinkForUpdate(ctx, memberID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err == nil && link.Token != nil && *link.Token != "" && link.ConsumedAt == nil {
		if !link.ExpiresAt.Equal(expiresAt) {
			if err := q.JudgingClaimLinkExpiry(ctx, dbq.JudgingClaimLinkExpiryParams{ID: link.ID, ExpiresAt: expiresAt}); err != nil {
				return "", err
			}
		}
		return *link.Token, nil
	}

	fresh := NewClaimToken()
	err = q.JudgingClaimLinkReissue(ctx, dbq.JudgingClaimLinkReissueParams{MemberID: memberID, Token: &fresh, ExpiresAt: expiresAt})
	return fresh, err
}
