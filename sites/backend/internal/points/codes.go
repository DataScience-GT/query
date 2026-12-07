package points

import (
	"context"
	"crypto/rand"
	"math/big"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// CodeAlphabet has no 0/O, 1/I/L: a code is read off a projector across a room
// and typed on a phone, and those are the pairs people get wrong.
const (
	CodeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	CodeLength   = 6
)

// GenerateCode is a fresh code. pick returns an integer in [0, max); nil is
// crypto/rand.
func GenerateCode(pick func(max int) int) string {
	if pick == nil {
		pick = cryptoPick
	}
	var code strings.Builder
	for range CodeLength {
		code.WriteByte(CodeAlphabet[pick(len(CodeAlphabet))])
	}
	return code.String()
}

func cryptoPick(max int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		panic(err) // crypto/rand has no failure to report since Go 1.24
	}
	return int(n.Int64())
}

// NormalizeCode is what a hacker typed, as a code to look up, or "" when it
// cannot be one. Case, spaces and dashes are forgiven; letters outside the
// alphabet are not.
func NormalizeCode(raw string) string {
	code := strings.ReplaceAll(strings.Join(jstext.Fields(upper.String(raw)), ""), "-", "")
	if len([]rune(code)) != CodeLength {
		return ""
	}
	for _, ch := range code {
		if !strings.ContainsRune(CodeAlphabet, ch) {
			return ""
		}
	}
	return code
}

const codeAttempts = 5

// AssignCode gives an event a new code, replacing any it had. Unique per
// hackathon by the partial index on (hackathon_id, check_in_code): a collision is
// a unique violation, and the answer is to draw again. Pass the pool, not a
// transaction, because a violation would abort the transaction the retry runs in.
// current is the code on the screen now, if any, which a rotation must change.
// A nil generate is GenerateCode with crypto/rand.
func AssignCode(ctx context.Context, d dbq.DBTX, now time.Time, eventID string, current *string, generate func() string) (string, error) {
	if generate == nil {
		generate = func() string { return GenerateCode(nil) }
	}
	q := dbq.New(d)
	for range codeAttempts {
		code := generate()
		if current != nil && code == *current {
			continue
		}
		err := q.SetEventCheckInCode(ctx, dbq.SetEventCheckInCodeParams{ID: eventID, CheckInCode: code, UpdatedAt: jstime.Millis(now)})
		if err == nil {
			return code, nil
		}
		if !db.IsUniqueViolation(err) {
			return "", err
		}
	}
	return "", rpc.Refuse(connect.CodeAlreadyExists, "Could not find an unused code for this event. Try again.")
}

// selfCheckInLead is how long before an event starts a hacker may check themselves in.
const selfCheckInLead = 15 * time.Minute

// The windows of a self check-in.
const (
	WindowEarly = "early"
	WindowOpen  = "open"
	WindowEnded = "ended"
)

// SelfCheckInWindow runs from 15 minutes before the start to the end, inclusive.
func SelfCheckInWindow(start, end, now time.Time) string {
	switch {
	case now.Before(start.Add(-selfCheckInLead)):
		return WindowEarly
	case now.After(end):
		return WindowEnded
	}
	return WindowOpen
}
