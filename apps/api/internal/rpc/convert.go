package rpc

import (
	"regexp"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/jstime"
)

// TS is t as the contract carries an instant: in whole milliseconds, as a
// JavaScript Date held it.
func TS(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

// TSPtr is TS for a nullable column, nil for an absent one.
func TSPtr(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return TS(*t)
}

// TimePtr is the instant a request names, in whole milliseconds, or nil for an
// absent one.
func TimePtr(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	m := jstime.Millis(t.AsTime())
	return &m
}

// Now is the instant a write stamps, as a JavaScript Date held it.
func Now() time.Time { return jstime.Millis(time.Now()) }

// EmailPattern is zod's email pattern, which is stricter than the HTML one.
var EmailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

// BoolRank is 1 for true and 0 for false, to order by a flag.
func BoolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}
