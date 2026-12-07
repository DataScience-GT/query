// Package judgingdesk serves query.v1.JudgingDeskService: the judge's desk at a
// hackathon, where a judge sits, what they judge, the evaluation editor and their
// private shortlist, for member judges and guests alike. The rules live in
// internal/judging and internal/judging/grade; the handlers here resolve who is at
// the desk, call them and shape the answer.
package judgingdesk

import (
	"context"
	"net/http"
	"time"
	"unicode/utf16"

	"connectrpc.com/connect"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// DB is the pool: reads on it, and transactions from Begin.
type DB = judging.DB

// Rebalance re-balances the edition's judges unless that was done lately. The
// itinerary calls it, as there is no worker. It never fails: a read must not.
type Rebalance func(ctx context.Context, hackathonID string, now time.Time)

// Service is query.v1.JudgingDeskService. secret is AUTH_SECRET, which signs room
// links. rebalance may be nil, and then the itinerary skips it.
type Service struct {
	db        DB
	secret    string
	rebalance Rebalance
}

// New reads and writes through db.
func New(db DB, secret string, rebalance Rebalance) *Service {
	return &Service{db: db, secret: secret, rebalance: rebalance}
}

// What the desk tells someone it cannot let in, word for word.
const (
	notAJudge   = "Judge access needed. Sign in with the account an organizer approved as a judge, or scan the QR code at your judging room or table."
	needsName   = "Enter your name before you start judging."
	guestsStay  = "Guest judges stay at the room or table their QR code opened."
	notOpenYet  = "Judging has not opened yet. You can start once organizers open it."
	closedState = "Judging is closed. Your submitted evaluations are read-only."
)

func now() time.Time { return jstime.Millis(time.Now()) }

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsOpt(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func ptr[T any](v T) *T { return &v }

func badRequest(message string) *connect.Error {
	return rpc.Refuse(connect.CodeInvalidArgument, message)
}

func notFound(message string) *connect.Error { return rpc.Refuse(connect.CodeNotFound, message) }

func conflict(message string) *connect.Error {
	return rpc.Refuse(connect.CodeAlreadyExists, message)
}

func preconditionFailed(message string) *connect.Error {
	return rpc.Refuse(connect.CodeFailedPrecondition, message)
}

func forbidden(message string) *connect.Error {
	return rpc.Refuse(connect.CodePermissionDenied, message)
}

// desk is who is at the desk of an edition: a member judge, or the guest the
// cookie belongs to. A member's judge access is per edition and a guest's cookie
// opens only the edition its room belongs to.
func (s *Service) desk(ctx context.Context, h http.Header, hackathonID string) (*judging.Principal, error) {
	in := judging.DeskInput{HackathonID: hackathonID, GuestToken: h.Get(auth.JudgeGuestHeader)}
	if c := rpc.CallerFrom(ctx); c != nil {
		in.UserID = c.ID
		if c.Name != nil {
			in.UserName = *c.Name
		}
	}
	principal, err := judging.ResolveDeskPrincipal(ctx, s.db, in, now())
	if err != nil {
		return nil, err
	}
	if principal == nil {
		return nil, rpc.Refuse(connect.CodeUnauthenticated, notAJudge)
	}
	return principal, nil
}

// judge is the desk principal for someone who can judge: a member, or a named guest
// an organizer has let in. The room's code is posted on its door, so anyone can scan
// it and name themselves; only an organizer's say-so makes that a judge.
//
// A write is refused for a member staff have not checked in at the registration
// desk (checkedIn), so a write added later is gated without anyone remembering to.
// The three that only give back what the judge holds pass false, so a judge whose
// check-in is undone mid-session can still let go.
func (s *Service) judge(ctx context.Context, h http.Header, hackathonID string, checkedIn bool) (*judging.Principal, error) {
	principal, err := s.desk(ctx, h, hackathonID)
	if err != nil {
		return nil, err
	}
	if !principal.CanJudge() {
		return nil, rpc.Refuse(connect.CodeUnauthenticated, needsName)
	}
	if principal.Kind == judging.KindGuest && !principal.Admitted {
		return nil, forbidden(judging.GuestNotAdmitted)
	}
	if checkedIn {
		if err := principal.AssertCheckedIn(); err != nil {
			return nil, err
		}
	}
	return principal, nil
}

// modeOf is how a challenge is judged: its root's mode.
func modeOf(challenges []dbq.JudgingChallenge, c dbq.JudgingChallenge) string {
	if mode := judging.EffectiveMode(challenges, c.ID); mode != "" {
		return mode
	}
	return c.Mode
}

// labelOf is each challenge's label by id.
func labelOf(challenges []dbq.JudgingChallenge) map[string]string {
	labels := make(map[string]string, len(challenges))
	for _, c := range challenges {
		labels[c.ID] = c.Label
	}
	return labels
}

// collator is the order String.prototype.localeCompare gives under the root locale.
var collator = collate.New(language.Und)

// ratingItems is how many rating items the rubric holds, which an evaluation must
// rate every one of to count.
func ratingItems(rubric []dbq.JudgingRubricItem) int {
	n := 0
	for _, item := range rubric {
		if item.Kind == "rating" {
			n++
		}
	}
	return n
}

// utf16Len is s.length in JavaScript: a character above U+FFFF counts twice.
func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// text is value trimmed, or the invalid-argument error of field when its length in
// UTF-16 code units (zod's .length) is outside 1 to max. blank and tooLong are the
// messages for a value that is empty or too long.
func text(field, value string, max int, blank, tooLong string) (string, error) {
	value = jstext.Trim(value)
	switch n := utf16Len(value); {
	case n < 1:
		return "", rpc.Invalid(rpc.Violation{Field: field, Message: blank})
	case n > max:
		return "", rpc.Invalid(rpc.Violation{Field: field, Message: tooLong})
	}
	return value, nil
}
