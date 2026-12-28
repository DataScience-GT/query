package discord

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/volunteer"
)

// Roles are the three Discord roles, held independently. One person can hold
// several at once.
type Roles struct {
	// Hacker is accepted: approved or checked in.
	Hacker bool
	// Judge is an approved judge of the edition.
	Judge bool
	// Volunteer is event staff of the volunteer tier while an edition is open or
	// live, or a volunteer an organizer approved for the edition.
	Volunteer bool
}

// Any reports whether the person holds a role.
func (r Roles) Any() bool { return r.Hacker || r.Judge || r.Volunteer }

// IsAcceptedHacker is a seated registration. It is what earns a hacker the
// Discord step and roles as soon as they are accepted; saying "I'm coming" is
// attendance tracking and gates nothing here.
func IsAcceptedHacker(status string) bool { return status == "approved" || status == "checked_in" }

// Volunteers are org-wide staff, not tied to one edition, so they qualify for any
// edition that is open or live: registration has opened and the event is not
// over. Not a draft, an announcement, a finished or a cancelled edition.
func isVolunteerEdition(status string) bool {
	return status == "open" || status == "closed" || status == "in_progress"
}

// IsOverEdition reports whether an edition has ended, which takes its Discord
// roles with it, and a reopened one gives them back.
func IsOverEdition(status string) bool { return status == "completed" || status == "cancelled" }

// An approved volunteer application is for one edition and is taken from the
// announcement on, since that is when applications open.
func isApplicantEdition(status string) bool {
	return status == "announced" || isVolunteerEdition(status)
}

// StatusMovesRoles reports whether an edition going from one status to another
// can change a role anyone holds for it: these three are all a status decides.
func StatusMovesRoles(from, to string) bool {
	return IsOverEdition(from) != IsOverEdition(to) ||
		isVolunteerEdition(from) != isVolunteerEdition(to) ||
		isApplicantEdition(from) != isApplicantEdition(to)
}

// The volunteer staff tier is what opens the check-in desk.
func holdsDesk(staff bool, hackathonStatus string) bool {
	return staff && isVolunteerEdition(hackathonStatus)
}

type rolesInput struct {
	// registration is the status of the person's registration, if they have one.
	registration *string
	// banned is whether the email is on the hackathon ban list.
	banned, judge bool
	// staff is an active, unexpired volunteer staff tier.
	staff bool
	// approvedVolunteer is an approved volunteer application for this edition.
	approvedVolunteer bool
	hackathonStatus   string
}

// rolesFor is the roles one person holds in one edition. A banned person holds no
// hacker role however their row reads: acceptance can land after a ban (a
// status change does not check bans). Judge and volunteer follow their own rows,
// which a ban deactivates and declines. An edition that is over holds nobody to a role.
func rolesFor(in rolesInput) Roles {
	if IsOverEdition(in.hackathonStatus) {
		return Roles{}
	}
	return Roles{
		Hacker:    !in.banned && in.registration != nil && IsAcceptedHacker(*in.registration),
		Judge:     in.judge,
		Volunteer: holdsDesk(in.staff, in.hackathonStatus) || (in.approvedVolunteer && isApplicantEdition(in.hackathonStatus)),
	}
}

// Metadata is what the Linked Roles PUT carries: always all five registered
// fields, so a role that no longer applies is overwritten, not left behind.
type Metadata struct {
	Accepted  int `json:"accepted"`
	FoodGroup int `json:"food_group"`
	Ramadan   int `json:"ramadan"`
	Judge     int `json:"judge"`
	Volunteer int `json:"volunteer"`
}

// ZeroMetadata is what Discord is told for someone who holds no role.
var ZeroMetadata Metadata

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// HackerPayload is an accepted hacker's bloom number and Ramadan flag.
type HackerPayload struct {
	Bloom   int32
	Ramadan int
}

// MetadataFor is what the Linked Roles PUT carries. accepted is 1 only for
// accepted hackers; the bloom and ramadan are a hacker's alone and 0 otherwise
// (no flower role matches 0).
func MetadataFor(roles Roles, hacker *HackerPayload) Metadata {
	m := Metadata{Accepted: bit(roles.Hacker), Judge: bit(roles.Judge), Volunteer: bit(roles.Volunteer)}
	if roles.Hacker && hacker != nil {
		m.FoodGroup, m.Ramadan = int(hacker.Bloom), hacker.Ramadan
	}
	return m
}

// Signature is the metadata last published, as a short string, kept on the link.
// It tells a sync whether anything changed, and lets the daily job find
// volunteers whose published volunteer is still 1 (the string ends in v1).
func (m Metadata) Signature() string {
	return fmt.Sprintf("a%df%dr%dj%dv%d", m.Accepted, m.FoodGroup, m.Ramadan, m.Judge, m.Volunteer)
}

// ramadanFlag is 1 when opted in and fasting is "Yes".
func ramadanFlag(optIn bool, fasting *string) int {
	return bit(optIn && fasting != nil && *fasting == "Yes")
}

// Hackathon is the edition a Discord step is about.
type Hackathon struct{ ID, Name string }

// Participant is the columns of a registration the Discord step reads.
type Participant struct {
	ID, RegistrationStatus string
	Bloom, RamadanFasting  *string
	RamadanOptIn           *bool
	DiscordUserID          *string
	DiscordUsername        *string
	DiscordLinkedAt        *time.Time
}

// Context is everything the Discord step knows about one person for one edition.
type Context struct {
	Hackathon   Hackathon
	Participant *Participant
	Roles       Roles
	// DeskStaff is a volunteer through the staff tier, so the check-in desk is theirs.
	DeskStaff bool
}

type edition struct {
	id, name, status string
	start            time.Time
}

// isVolunteerStaff is an active, unexpired admin row of the volunteer tier.
func isVolunteerStaff(ctx context.Context, q *dbq.Queries, userID string, now time.Time) (bool, error) {
	expires, err := q.DiscordVolunteerStaff(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && (expires == nil || expires.After(now)), err
}

// isBanned is whether the person's account email is on the hackathon ban list. It
// reads the table each time: a ban must show on the next sync, not after a cache
// entry lapses.
func isBanned(ctx context.Context, q *dbq.Queries, userID string) (bool, error) {
	email, err := q.DiscordUserEmail(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return q.IsHackathonBanned(ctx, lowerTrim(email))
}

func lowerTrim(s string) string { return strings.ToLower(jstext.Trim(s)) }

func participantOf(r dbq.DiscordParticipantRow) *Participant {
	return &Participant{
		ID: r.ID, RegistrationStatus: r.RegistrationStatus, Bloom: r.FoodGroup, RamadanFasting: r.RamadanFasting,
		RamadanOptIn: r.RamadanRoleOptIn, DiscordUserID: r.DiscordUserID, DiscordUsername: r.DiscordUsername,
		DiscordLinkedAt: r.DiscordLinkedAt,
	}
}

// contextFor is everything the Discord step knows about one person for one
// edition. With a hackathon id, that edition, even when they hold no role there
// (the portal still shows their flower and link). Without one, which is what
// Discord's Linked Roles verification URL sends, the newest edition that is not
// cancelled or over in which they hold a role. Nil when there is none.
func contextFor(ctx context.Context, c dbq.DBTX, userID string, hackathonID *string, now time.Time) (*Context, error) {
	q := dbq.New(c)
	if hackathonID != nil {
		return contextAt(ctx, q, userID, *hackathonID, now)
	}
	staff, err := isVolunteerStaff(ctx, q, userID, now)
	if err != nil {
		return nil, err
	}
	approved, err := volunteer.ApprovedEditions(ctx, q, userID, "")
	if err != nil {
		return nil, err
	}
	banned, err := isBanned(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	participants, err := q.DiscordParticipantsOfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	judged, err := q.DiscordJudgeEditions(ctx, userID)
	if err != nil {
		return nil, err
	}
	var volunteered []dbq.DiscordVolunteerEditionsRow
	if staff || len(approved) > 0 {
		if volunteered, err = q.DiscordVolunteerEditions(ctx, dbq.DiscordVolunteerEditionsParams{Staff: staff, Approved: approved}); err != nil {
			return nil, err
		}
	}

	type held struct {
		edition     edition
		participant *Participant
		judge       bool
	}
	var order []*held
	byID := map[string]*held{}
	entry := func(e edition) *held {
		h, ok := byID[e.id]
		if !ok {
			h = &held{edition: e}
			byID[e.id] = h
			order = append(order, h)
		}
		return h
	}
	for _, p := range participants {
		entry(edition{p.HackathonID, p.HackathonName, p.HackathonStatus, p.HackathonStartDate}).participant = participantOf(dbq.DiscordParticipantRow{
			ID: p.ID, RegistrationStatus: p.RegistrationStatus, FoodGroup: p.FoodGroup, RamadanFasting: p.RamadanFasting,
			RamadanRoleOptIn: p.RamadanRoleOptIn, DiscordUserID: p.DiscordUserID, DiscordUsername: p.DiscordUsername,
			DiscordLinkedAt: p.DiscordLinkedAt,
		})
	}
	for _, j := range judged {
		entry(edition{j.ID, j.Name, j.Status, j.StartDate}).judge = true
	}
	for _, v := range volunteered {
		entry(edition{v.ID, v.Name, v.Status, v.StartDate})
	}

	var best *Context
	var bestStart time.Time
	for _, h := range order {
		if IsOverEdition(h.edition.status) {
			continue
		}
		var registration *string
		if h.participant != nil {
			registration = &h.participant.RegistrationStatus
		}
		got := &Context{
			Hackathon:   Hackathon{h.edition.id, h.edition.name},
			Participant: h.participant,
			Roles: rolesFor(rolesInput{
				registration: registration, banned: banned, judge: h.judge, staff: staff,
				approvedVolunteer: slices.Contains(approved, h.edition.id), hackathonStatus: h.edition.status,
			}),
			DeskStaff: holdsDesk(staff, h.edition.status),
		}
		// The newest edition wins; the first held wins a tie, as a stable sort does.
		if got.Roles.Any() && (best == nil || h.edition.start.After(bestStart)) {
			best, bestStart = got, h.edition.start
		}
	}
	return best, nil
}

func contextAt(ctx context.Context, q *dbq.Queries, userID, hackathonID string, now time.Time) (*Context, error) {
	h, err := q.DiscordHackathon(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var participant *Participant
	row, err := q.DiscordParticipant(ctx, dbq.DiscordParticipantParams{HackathonID: hackathonID, UserID: userID})
	switch {
	case err == nil:
		participant = participantOf(row)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	judge, err := q.DiscordActiveJudge(ctx, dbq.DiscordActiveJudgeParams{HackathonID: hackathonID, UserID: userID})
	if err != nil {
		return nil, err
	}
	staff, err := isVolunteerStaff(ctx, q, userID, now)
	if err != nil {
		return nil, err
	}
	approved, err := volunteer.ApprovedEditions(ctx, q, userID, hackathonID)
	if err != nil {
		return nil, err
	}
	banned, err := isBanned(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	var registration *string
	if participant != nil {
		registration = &participant.RegistrationStatus
	}
	return &Context{
		Hackathon:   Hackathon{h.ID, h.Name},
		Participant: participant,
		Roles: rolesFor(rolesInput{
			registration: registration, banned: banned, judge: judge, staff: staff,
			approvedVolunteer: len(approved) > 0, hackathonStatus: h.Status,
		}),
		DeskStaff: holdsDesk(staff, h.Status),
	}, nil
}

// HackerPayloadFor is an accepted hacker's bloom number and Ramadan flag, or nil
// for anyone else. ramadanOptIn is the choice made in this flow; nil keeps the
// stored one. The flower is assigned first if they have none, so the metadata
// always has one.
func HackerPayloadFor(ctx context.Context, c conn, in *Context, ramadanOptIn *bool) (*HackerPayload, error) {
	if !in.Roles.Hacker || in.Participant == nil {
		return nil, nil
	}
	p := in.Participant
	bloom := BloomByKey(p.Bloom)
	if bloom == nil {
		key, err := EnsureBloom(ctx, c, in.Hackathon.ID, p.ID)
		if err != nil {
			return nil, err
		}
		bloom = BloomByKey(&key)
	}
	optIn := false
	switch {
	case ramadanOptIn != nil:
		optIn = *ramadanOptIn
	case p.RamadanOptIn != nil:
		optIn = *p.RamadanOptIn
	}
	out := &HackerPayload{Ramadan: ramadanFlag(optIn, p.RamadanFasting)}
	if bloom != nil {
		out.Bloom = bloom.Number
	}
	return out, nil
}

// ContextFor is everything the Discord step knows about one person for one
// edition, read through c: a pool, or the transaction a change is in. See
// contextFor for which edition.
func (d *Discord) ContextFor(ctx context.Context, c dbq.DBTX, userID string, hackathonID *string) (*Context, error) {
	return contextFor(ctx, c, userID, hackathonID, d.now())
}
