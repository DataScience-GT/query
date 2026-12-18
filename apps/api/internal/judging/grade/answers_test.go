// ports: packages/api/src/services/judging/evaluation.test.ts
package grade_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

func item(id, kind, label string, required bool, guestVisibility *string) dbq.JudgingRubricItem {
	return dbq.JudgingRubricItem{ID: id, Kind: kind, Label: label, Required: required, GuestVisibility: guestVisibility}
}

var rubric = []dbq.JudgingRubricItem{
	item("impact", "rating", "Impact", true, nil),
	item("craft", "rating", "Craft", true, nil),
	item("praise", "response", "What worked", true, new("public")),
	item("advice", "response", "What to try next", false, new("optional")),
	item("notes", "response", "Notes for organisers", false, new("private")),
}

var full = grade.Answers{
	Ratings: map[string]float64{"impact": 4, "craft": 5},
	Responses: map[string]grade.Response{
		"praise": {Value: "  Clear demo.  ", IsPublic: false},
		"advice": {Value: "Ship the API.", IsPublic: true},
		"notes":  {Value: "Strong team.", IsPublic: true},
	},
}

func TestResponseVisibility(t *testing.T) {
	t.Parallel()
	t.Run("shows a member's responses to the team, always", func(t *testing.T) {
		if got := grade.ResponseVisibility(item("x", "response", "x", false, new("private")), judging.KindMember); got != "public" {
			t.Errorf("got %s", got)
		}
	})
	t.Run("follows the item for guests, private when unset", func(t *testing.T) {
		if got := grade.ResponseVisibility(item("x", "response", "x", false, new("optional")), judging.KindGuest); got != "optional" {
			t.Errorf("got %s", got)
		}
		if got := grade.ResponseVisibility(item("x", "response", "x", false, nil), judging.KindGuest); got != "private" {
			t.Errorf("got %s", got)
		}
	})
	t.Run("lets the judge choose only when optional", func(t *testing.T) {
		for _, c := range []struct {
			visibility string
			requested  bool
			want       bool
		}{{"optional", true, true}, {"optional", false, false}, {"public", false, true}, {"private", true, false}} {
			if got := grade.IsPublicResponse(c.visibility, c.requested); got != c.want {
				t.Errorf("IsPublicResponse(%s, %v) = %v", c.visibility, c.requested, got)
			}
		}
	})
}

func TestCheckAnswers(t *testing.T) {
	t.Parallel()
	t.Run("accepts a complete set, trimmed, in rubric order", func(t *testing.T) {
		got, err := grade.CheckAnswers(rubric, full, judging.KindGuest, grade.Strict)
		want := grade.CheckedAnswers{
			Ratings: []grade.CheckedRating{{ItemID: "impact", Value: 4}, {ItemID: "craft", Value: 5}},
			Responses: []grade.CheckedResponse{
				{ItemID: "praise", Value: "Clear demo.", IsPublic: true},
				{ItemID: "advice", Value: "Ship the API.", IsPublic: true},
				{ItemID: "notes", Value: "Strong team.", IsPublic: false},
			},
			IsComplete: true, Missing: []string{},
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, %v\nwant %+v", got, err, want)
		}
	})

	t.Run("makes every member response public", func(t *testing.T) {
		got, err := grade.CheckAnswers(rubric, full, judging.KindMember, grade.Strict)
		if err != nil || len(got.Responses) != 3 {
			t.Fatalf("got %+v, %v", got, err)
		}
		for _, r := range got.Responses {
			if !r.IsPublic {
				t.Errorf("%s is private", r.ItemID)
			}
		}
	})

	t.Run("names what is missing: unrated criteria and blank required responses", func(t *testing.T) {
		got, err := grade.CheckAnswers(rubric, grade.Answers{
			Ratings:   map[string]float64{"impact": 3},
			Responses: map[string]grade.Response{"praise": {Value: "   ", IsPublic: true}},
		}, judging.KindMember, grade.Strict)
		if err != nil || got.IsComplete || !reflect.DeepEqual(got.Missing, []string{"Craft", "What worked"}) || len(got.Responses) != 0 {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("does not need optional responses", func(t *testing.T) {
		got, err := grade.CheckAnswers(rubric, grade.Answers{
			Ratings:   map[string]float64{"impact": 1, "craft": 2},
			Responses: map[string]grade.Response{"praise": {Value: "Good"}},
		}, judging.KindGuest, grade.Strict)
		if err != nil || !got.IsComplete {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("refuses answers to items that are not on the rubric", func(t *testing.T) {
		for name, answers := range map[string]grade.Answers{
			"a rating for no item":    {Ratings: map[string]float64{"gone": 3}},
			"a rating for a response": {Ratings: map[string]float64{"praise": 3}},
			"a response for a rating": {Responses: map[string]grade.Response{"impact": {Value: "x", IsPublic: true}}},
		} {
			_, err := grade.CheckAnswers(rubric, answers, judging.KindMember, grade.Strict)
			if connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("%s: got %v", name, err)
			}
		}
	})

	t.Run("refuses ratings outside 1-5 or not whole", func(t *testing.T) {
		for _, value := range []float64{0, 6, 2.5} {
			_, err := grade.CheckAnswers(rubric, grade.Answers{Ratings: map[string]float64{"impact": value}}, judging.KindMember, grade.Strict)
			var ce *connect.Error
			if !asConnect(err, &ce) || ce.Code() != connect.CodeInvalidArgument || ce.Unwrap().Error() != "Ratings are whole numbers from 1 to 5." {
				t.Errorf("%v: got %v", value, err)
			}
		}
	})

	t.Run("drops what it cannot use when lenient", func(t *testing.T) {
		got, err := grade.CheckAnswers(rubric, grade.Answers{
			Ratings:   map[string]float64{"impact": 4, "craft": 9, "gone": 2},
			Responses: map[string]grade.Response{"gone": {Value: "old question", IsPublic: true}},
		}, judging.KindGuest, grade.Lenient)
		if err != nil || got.IsComplete || !reflect.DeepEqual(got.Ratings, []grade.CheckedRating{{ItemID: "impact", Value: 4}}) ||
			len(got.Responses) != 0 || !reflect.DeepEqual(got.Missing, []string{"Craft", "What worked"}) {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

func TestSnapshotOf(t *testing.T) {
	t.Parallel()
	// Keys the checked answers by item.
	checked, err := grade.CheckAnswers(rubric, full, judging.KindGuest, grade.Strict)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(grade.SnapshotOf(checked))
	want := `{"ratings":{"craft":5,"impact":4},"responses":{"advice":{"value":"Ship the API.","isPublic":true},"notes":{"value":"Strong team.","isPublic":false},"praise":{"value":"Clear demo.","isPublic":true}}}`
	if string(got) != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

func TestDecodeAnswers(t *testing.T) {
	t.Parallel()
	// A draft is what a judge saved; what does not fit reads as nothing (0 is no
	// rating), not as an error.
	got := grade.DecodeAnswers(
		[]byte(`{"impact": 4, "craft": "five", "also": 2.5}`),
		[]byte(`{"praise": {"value": "Clear demo.", "isPublic": true}, "notes": {"value": 7, "isPublic": "yes"}}`),
	)
	if got.Ratings["impact"] != 4 || got.Ratings["also"] != 2.5 || got.Ratings["craft"] != 0 {
		t.Errorf("ratings %v", got.Ratings)
	}
	if got.Responses["praise"] != (grade.Response{Value: "Clear demo.", IsPublic: true}) || got.Responses["notes"] != (grade.Response{}) {
		t.Errorf("responses %v", got.Responses)
	}
	if empty := grade.DecodeAnswers([]byte(`{}`), []byte(`not json`)); len(empty.Ratings) != 0 || len(empty.Responses) != 0 {
		t.Errorf("%+v", empty)
	}
}
