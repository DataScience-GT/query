// Package grade turns a judge's work into grades. It checks answers against the
// rubric, decides who holds a project, orders each judge's queue, scores and
// calibrates evaluations into placements, and reads and writes the evaluation
// rows around them. It ports packages/api/src/services/judging/{evaluation,
// evaluation-store,grading-hold,queue,queue-store,scoring,scoring-sql,
// calibration,placements,deliberation}.ts.
//
// Errors a caller may read come from rpc.Refuse with the code the tRPC error had.
// Functions that take a dbq.DBTX work on the pool or on the caller's transaction
// alike, and the ones that say they write expect to run inside one. The clock is
// always a now parameter.
package grade

import (
	"encoding/json"
	"math"
	"slices"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// Checking a judge's answers against the rubric. Pure: the desk runs it on every
// draft save, on submit, and when a draft is submitted for a judge whose time ran
// out.
//
// Ratings are 1 to 5 and always required. A short response is required or not per
// item, and who may read it depends on the judge: a member judge's responses are
// always shown to the team; a guest's follow the item's guest visibility, where
// "optional" lets the guest choose.

// Who may read a written response.
const (
	VisibilityPublic   = "public"
	VisibilityOptional = "optional"
	VisibilityPrivate  = "private"
)

// Response is a written answer and whether the team may read it.
type Response struct {
	Value    string `json:"value"`
	IsPublic bool   `json:"isPublic"`
}

// Answers are a judge's ratings and responses, keyed by rubric item id. This is
// the shape a draft keeps as jsonb and a revision snapshot repeats.
type Answers struct {
	Ratings   map[string]float64  `json:"ratings"`
	Responses map[string]Response `json:"responses"`
}

// CheckedRating is a rating the rubric asked for.
type CheckedRating struct {
	ItemID string
	Value  int32
}

// CheckedResponse is a non-blank response, trimmed, with who may read it decided.
type CheckedResponse struct {
	ItemID, Value string
	IsPublic      bool
}

// CheckedAnswers are answers in rubric order.
type CheckedAnswers struct {
	Ratings    []CheckedRating
	Responses  []CheckedResponse
	IsComplete bool
	// Missing holds the labels of the items still to answer, in rubric order.
	Missing []string
}

// Mode is how strict CheckAnswers is.
type Mode int

const (
	// Strict refuses anything that is not on the rubric, which is right for what a
	// judge just sent.
	Strict Mode = iota
	// Lenient drops it instead: a draft saved under an older rubric is still worth
	// submitting for its judge.
	Lenient
)

const (
	notWhole = "Ratings are whole numbers from 1 to 5."
	mismatch = "These answers do not match the current rubric. Reload the page to get the latest questions."
)

// ResponseVisibility is who may read a judge's response to item. kind is
// judging.KindMember or judging.KindGuest.
func ResponseVisibility(item dbq.JudgingRubricItem, kind string) string {
	if kind == judging.KindMember {
		return VisibilityPublic
	}
	// An item saved without a guest setting is kept from the team rather than shown
	// by accident.
	if item.GuestVisibility == nil {
		return VisibilityPrivate
	}
	return *item.GuestVisibility
}

// IsPublicResponse is whether the team may read a response, given who may read it
// and whether the judge asked for it.
func IsPublicResponse(visibility string, requested bool) bool {
	if visibility == VisibilityOptional {
		return requested
	}
	return visibility == VisibilityPublic
}

func isRating(value float64) bool { return value == math.Trunc(value) && value >= 1 && value <= 5 }

// CheckAnswers checks answers against the rubric, in rubric order. The error is
// a BAD_REQUEST the judge can read, and Lenient never returns one.
func CheckAnswers(rubric []dbq.JudgingRubricItem, answers Answers, kind string, mode Mode) (CheckedAnswers, error) {
	byID := make(map[string]dbq.JudgingRubricItem, len(rubric))
	for _, item := range rubric {
		byID[item.ID] = item
	}

	if mode == Strict {
		for _, id := range sortedKeys(answers.Ratings) {
			if item, ok := byID[id]; !ok || item.Kind != "rating" {
				return CheckedAnswers{}, rpc.Refuse(connect.CodeInvalidArgument, mismatch)
			}
			if !isRating(answers.Ratings[id]) {
				return CheckedAnswers{}, rpc.Refuse(connect.CodeInvalidArgument, notWhole)
			}
		}
		for _, id := range sortedKeys(answers.Responses) {
			if item, ok := byID[id]; !ok || item.Kind != "response" {
				return CheckedAnswers{}, rpc.Refuse(connect.CodeInvalidArgument, mismatch)
			}
		}
	}

	checked := CheckedAnswers{Missing: []string{}}
	for _, item := range rubric {
		if item.Kind == "rating" {
			if value, ok := answers.Ratings[item.ID]; ok && isRating(value) {
				checked.Ratings = append(checked.Ratings, CheckedRating{item.ID, int32(value)})
			} else {
				checked.Missing = append(checked.Missing, item.Label)
			}
			continue
		}

		response := answers.Responses[item.ID]
		if value := jstext.Trim(response.Value); value != "" {
			checked.Responses = append(checked.Responses, CheckedResponse{
				ItemID: item.ID, Value: value,
				IsPublic: IsPublicResponse(ResponseVisibility(item, kind), response.IsPublic),
			})
		} else if item.Required {
			checked.Missing = append(checked.Missing, item.Label)
		}
	}
	checked.IsComplete = len(checked.Missing) == 0
	return checked, nil
}

// DecodeAnswers reads a draft's jsonb answers. What does not fit reads as nothing, as
// it did in TypeScript, so one odd row cannot stop a desk read: a rating that is not a
// number is 0, which no rating is, and a response that is not text is blank.
func DecodeAnswers(ratings, responses []byte) Answers {
	answers := Answers{Ratings: map[string]float64{}, Responses: map[string]Response{}}
	_ = json.Unmarshal(ratings, &answers.Ratings)
	_ = json.Unmarshal(responses, &answers.Responses)
	return answers
}

// SnapshotOf is the answers as a revision snapshot stores them.
func SnapshotOf(checked CheckedAnswers) Answers {
	snapshot := Answers{Ratings: map[string]float64{}, Responses: map[string]Response{}}
	for _, rating := range checked.Ratings {
		snapshot.Ratings[rating.ItemID] = float64(rating.Value)
	}
	for _, response := range checked.Responses {
		snapshot.Responses[response.ItemID] = Response{Value: response.Value, IsPublic: response.IsPublic}
	}
	return snapshot
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
