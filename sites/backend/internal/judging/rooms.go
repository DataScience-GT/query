package judging

import (
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
)

// Room QR links. A room has at most one live link; issuing a new one retires the
// old, and retiring a link signs out every guest who came in through it.

// SiteOrigin is the public site, where the portal is served unless AUTH_URL says
// otherwise.
const SiteOrigin = "https://datasciencegt.org"

// PortalOrigin is where the portal is served, for links that leave the app: printed
// QR codes and emails outlive the request that made them, so the configured
// AUTH_URL wins over whatever host the organiser happened to use. Only its origin
// counts, so an AUTH_URL with a path or a trailing slash gives the same links.
func PortalOrigin(authURL string) string {
	if u, err := url.Parse(authURL); err == nil && u.Scheme != "" && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return SiteOrigin
}

// RoomLinkURL is the absolute URL a room's QR code encodes.
func (s *Signer) RoomLinkURL(linkID, origin string) string {
	return strings.TrimRight(origin, "/") + s.Path(linkID)
}

// RevokedAccess is what a revocation ended.
type RevokedAccess struct{ Links, Sessions, Presence int }

// RevokeRoomAccess retires the live link of one room (roomID), or of every room in
// the edition (nil), and ends the guest sessions in those rooms along with their
// seats. Member judges keep their seats: they signed in, and the link was only
// their way to the room. userID is who revoked, nil for nobody.
func RevokeRoomAccess(ctx context.Context, db dbq.DBTX, hackathonID string, roomID, userID *string, now time.Time) (RevokedAccess, error) {
	q := dbq.New(db)
	links, err := q.JudgingRevokeRoomLinks(ctx, dbq.JudgingRevokeRoomLinksParams{
		Now: now, UserID: userID, HackathonID: hackathonID, RoomID: roomID,
	})
	if err != nil {
		return RevokedAccess{}, err
	}
	judges, err := q.JudgingRevokeGuestSessions(ctx, dbq.JudgingRevokeGuestSessionsParams{
		Now: now, HackathonID: hackathonID, RoomID: roomID,
	})
	if err != nil {
		return RevokedAccess{}, err
	}
	revoked := RevokedAccess{Links: int(links), Sessions: len(judges)}

	var judgeIDs []string
	for _, id := range judges {
		if id != nil && !slices.Contains(judgeIDs, *id) {
			judgeIDs = append(judgeIDs, *id)
		}
	}
	if len(judgeIDs) > 0 {
		presence, err := q.JudgingStandJudgesUp(ctx, dbq.JudgingStandJudgesUpParams{Now: now, JudgeIds: judgeIDs})
		if err != nil {
			return RevokedAccess{}, err
		}
		revoked.Presence = int(presence)
	}
	return revoked, nil
}

// IssuedLink is a room's fresh link.
type IssuedLink struct {
	ID        string
	CreatedAt time.Time
	// Revoked is what retiring the room's old link ended.
	Revoked RevokedAccess
}

// IssueRoomLink replaces a room's link with a fresh one. The first link anywhere
// locks the project inventory: from then on a Devpost import only adds projects.
func IssueRoomLink(ctx context.Context, db dbq.DBTX, roomID, hackathonID, userID string, now time.Time) (IssuedLink, error) {
	revoked, err := RevokeRoomAccess(ctx, db, hackathonID, &roomID, &userID, now)
	if err != nil {
		return IssuedLink{}, err
	}
	link, err := dbq.New(db).JudgingRoomLinkInsert(ctx, dbq.JudgingRoomLinkInsertParams{
		RoomID: roomID, HackathonID: hackathonID, CreatedByID: &userID,
	})
	if err != nil {
		return IssuedLink{}, err
	}
	if _, err := LockInventory(ctx, db, hackathonID, &userID, now); err != nil {
		return IssuedLink{}, err
	}
	return IssuedLink{ID: link.ID, CreatedAt: link.CreatedAt, Revoked: revoked}, nil
}

// EmptyRoom has everyone still seated in a room stand up, members included. It
// returns how many did.
func EmptyRoom(ctx context.Context, db dbq.DBTX, roomID string, now time.Time) (int, error) {
	n, err := dbq.New(db).JudgingEmptyRoom(ctx, dbq.JudgingEmptyRoomParams{RoomID: roomID, Now: now})
	return int(n), err
}

// RoomAppointmentCount is how many scheduled presentations a room hosts.
func RoomAppointmentCount(ctx context.Context, db dbq.DBTX, roomID string) (int, error) {
	n, err := dbq.New(db).JudgingRoomAppointmentCount(ctx, roomID)
	return int(n), err
}

// TableName is a judging table's name: "Table 7".
func TableName(number int) string { return "Table " + strconv.Itoa(number) }

// MaxTableNumber is the highest table number createTables hands out.
const MaxTableNumber = 9999

// TableNumber is the number in a "Table 7" name, and false for any other name. A
// number past MaxTableNumber reads as a plain name, so a hand-typed "Table 20000"
// cannot push the next blank-start batch out of range.
func TableNumber(name string) (int, bool) {
	rest := jstext.Trim(name)
	if len(rest) < len("table") || !strings.EqualFold(rest[:len("table")], "table") {
		return 0, false
	}
	rest = rest[len("table"):]
	digits := strings.TrimLeftFunc(rest, isSpace)
	if len(digits) == len(rest) || digits == "" {
		return 0, false // the name has to be Table, white space, then the number
	}
	for _, c := range digits {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	// A number too long for an int is far past MaxTableNumber.
	n, err := strconv.Atoi(digits)
	if err != nil || n > MaxTableNumber {
		return 0, false
	}
	return n, true
}

// Station is a hall's table or room, as numbering sees it.
type Station struct {
	Name     string
	Archived bool
}

// NextTableNumber is where a hall's numbering goes on: one past its highest "Table
// N", archived tables included so a new table never shares a number with one that
// could come back.
func NextTableNumber(stations []Station) int {
	highest := 0
	for _, s := range stations {
		if n, ok := TableNumber(s.Name); ok {
			highest = max(highest, n)
		}
	}
	return highest + 1
}

// NewTableNumbers is the numbers to create for count tables starting at first,
// less those an active station in the hall already goes by. A skipped number is
// not made up at the end: the run matches the numbers on the tables in the hall.
func NewTableNumbers(stations []Station, count, first int) []int {
	taken := map[int]bool{}
	for _, s := range stations {
		if n, ok := TableNumber(s.Name); ok && !s.Archived {
			taken[n] = true
		}
	}
	var numbers []int
	for n := first; n < first+count; n++ {
		if !taken[n] {
			numbers = append(numbers, n)
		}
	}
	return numbers
}

// SlotTables is the edition's station list with new tables slotted in by number.
// number is a station's table number, and false for a station that is not one of
// the hall's tables. Each added table goes after the hall's highest-numbered table
// below it, else before its lowest above it, else at the end, so a Table 12 added
// later lists between 11 and 13, not after 30.
func SlotTables[T any](order, added []T, number func(T) (int, bool)) []T {
	list := append([]T(nil), order...)
	for _, table := range added {
		n, _ := number(table)
		after, before := -1, -1
		afterNumber, beforeNumber := 0, 0
		for i, station := range list {
			m, ok := number(station)
			if !ok {
				continue
			}
			if m < n && (after < 0 || m > afterNumber) {
				after, afterNumber = i, m
			}
			if m > n && (before < 0 || m < beforeNumber) {
				before, beforeNumber = i, m
			}
		}
		at := len(list)
		if after >= 0 {
			at = after + 1
		} else if before >= 0 {
			at = before
		}
		list = append(list[:at], append([]T{table}, list[at:]...)...)
	}
	return list
}
