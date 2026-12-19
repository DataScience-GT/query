package judging

import (
	"slices"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
)

// What a hacker sees of their project's judging: the challenges it is in, when and
// where it presents, how each presentation went, and the written feedback judges
// chose to share. Pure, so the rules can be tested without a database; the handler
// loads the rows.
//
// Remote challenges are judged without the team in the room, so they never appear
// here.

// ItineraryRoom is a room or table as the itinerary shows it.
type ItineraryRoom struct {
	ID, ChallengeID, Name, Kind string
	Building                    *string
	DisplayOrder                int32
	Archived                    bool
}

// ItineraryAppointment is a scheduled presentation.
type ItineraryAppointment struct {
	ID, ChallengeID, RoomID      string
	StartsAt, DeadlineAt, EndsAt time.Time
}

// VisibleChallenge is a top-level challenge the project is judged in, with its
// sub-prizes.
type VisibleChallenge struct {
	ID, Label, Mode string
	// Children are the labels of the challenges under this one that the project is
	// in.
	Children []string
}

func byDisplay(a, b dbq.JudgingChallenge) int {
	if a.DisplayOrder != b.DisplayOrder {
		return int(a.DisplayOrder - b.DisplayOrder)
	}
	return jstext.LocaleCompare(a.Label, b.Label)
}

// VisibleChallenges are the project's challenges as hackers see them: grouped under
// their root (rooms and appointments are per root), remote ones dropped, in the
// organisers' display order.
func VisibleChallenges(challenges []dbq.JudgingChallenge, entryChallengeIDs []string) []VisibleChallenge {
	type group struct {
		root     dbq.JudgingChallenge
		children []dbq.JudgingChallenge
	}
	var groups []*group
	byRoot := map[string]*group{}

	seen := map[string]bool{}
	for _, id := range entryChallengeIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		root := RootOf(challenges, id)
		if root == nil || root.Mode == ModeRemote {
			continue
		}
		g := byRoot[root.ID]
		if g == nil {
			g = &group{root: *root}
			byRoot[root.ID] = g
			groups = append(groups, g)
		}
		if id != root.ID {
			if i := slices.IndexFunc(challenges, func(c dbq.JudgingChallenge) bool { return c.ID == id }); i >= 0 {
				g.children = append(g.children, challenges[i])
			}
		}
	}

	slices.SortStableFunc(groups, func(a, b *group) int { return byDisplay(a.root, b.root) })
	visible := make([]VisibleChallenge, 0, len(groups))
	for _, g := range groups {
		slices.SortStableFunc(g.children, byDisplay)
		labels := make([]string, 0, len(g.children))
		for _, child := range g.children {
			labels = append(labels, child.Label)
		}
		visible = append(visible, VisibleChallenge{ID: g.root.ID, Label: g.root.Label, Mode: g.root.Mode, Children: labels})
	}
	return visible
}

// EvaluationsForAppointment are the evaluations that belong to one appointment:
// those written against it, plus untimed ones in the same challenge tree (written
// before a schedule existed, or after a move cleared the link).
func EvaluationsForAppointment(appointmentID, challengeID string, evaluations []Evaluation, challenges []dbq.JudgingChallenge) []Evaluation {
	root := rootID(challenges, challengeID)
	var found []Evaluation
	for _, e := range evaluations {
		if (e.AppointmentID != nil && *e.AppointmentID == appointmentID) ||
			(e.AppointmentID == nil && rootID(challenges, e.ChallengeID) == root) {
			found = append(found, e)
		}
	}
	return found
}

// rootID is the id of a challenge's root, "" when there is none.
func rootID(challenges []dbq.JudgingChallenge, id string) string {
	if root := RootOf(challenges, id); root != nil {
		return root.ID
	}
	return ""
}

// ItineraryAppointmentView is a presentation as the hacker sees it.
type ItineraryAppointmentView struct {
	ID, ChallengeID, Challenge string
	Children                   []string
	Room, Building             *string
	StartsAt, EndsAt           time.Time
	Status                     string
}

// ItineraryRoomView is a room or table of an unscheduled challenge.
type ItineraryRoomView struct {
	Name, Kind string
	Building   *string
}

// UnscheduledChallengeView is a challenge judged without a time slot.
type UnscheduledChallengeView struct {
	ChallengeID, Challenge string
	Children               []string
	Rooms                  []ItineraryRoomView
	// Judged says a judge has rated the project in this challenge, every rating in.
	Judged bool
}

// Itinerary is everything a hacker sees of where and when they are judged.
type Itinerary struct {
	Appointments []ItineraryAppointmentView
	Unscheduled  []UnscheduledChallengeView
	// Missed says grading closed on some appointment with nobody judging the
	// project.
	Missed bool
	// NextEndsAt is when grading next closes on an appointment, nil when none will.
	// An unjudged one turns missed then, so the client refetches at that moment
	// rather than waiting for its next poll.
	NextEndsAt *time.Time
}

// ItineraryInput is the rows an itinerary is built from.
type ItineraryInput struct {
	Challenges        []dbq.JudgingChallenge
	EntryChallengeIDs []string
	Rooms             []ItineraryRoom
	Appointments      []ItineraryAppointment
	Evaluations       []Evaluation
	Now               time.Time
}

// BuildItinerary is the itinerary of one project.
func BuildItinerary(in ItineraryInput) Itinerary {
	visible := VisibleChallenges(in.Challenges, in.EntryChallengeIDs)
	visibleByID := map[string]VisibleChallenge{}
	for _, c := range visible {
		visibleByID[c.ID] = c
	}
	roomByID := map[string]ItineraryRoom{}
	for _, r := range in.Rooms {
		roomByID[r.ID] = r
	}

	var itinerary Itinerary
	shown := map[string]bool{}
	appointments := slices.Clone(in.Appointments)
	slices.SortStableFunc(appointments, func(a, b ItineraryAppointment) int { return a.StartsAt.Compare(b.StartsAt) })
	for _, a := range appointments {
		challenge, ok := visibleByID[rootID(in.Challenges, a.ChallengeID)]
		if !ok {
			continue
		}
		shown[a.ID] = true
		view := ItineraryAppointmentView{
			ID: a.ID, ChallengeID: challenge.ID, Challenge: challenge.Label, Children: challenge.Children,
			StartsAt: a.StartsAt, EndsAt: a.EndsAt,
			Status: AppointmentStatus(a.StartsAt, a.DeadlineAt, EvaluationsForAppointment(a.ID, a.ChallengeID, in.Evaluations, in.Challenges), in.Now),
		}
		if room, ok := roomByID[a.RoomID]; ok {
			view.Room, view.Building = &room.Name, room.Building
		}
		itinerary.Missed = itinerary.Missed || view.Status == StatusMissed
		itinerary.Appointments = append(itinerary.Appointments, view)
	}

	for _, challenge := range visible {
		if challenge.Mode != ModeUnscheduled {
			continue
		}
		var rooms []ItineraryRoom
		for _, r := range in.Rooms {
			if !r.Archived && rootID(in.Challenges, r.ChallengeID) == challenge.ID {
				rooms = append(rooms, r)
			}
		}
		slices.SortStableFunc(rooms, func(a, b ItineraryRoom) int {
			if a.DisplayOrder != b.DisplayOrder {
				return int(a.DisplayOrder - b.DisplayOrder)
			}
			return jstext.LocaleCompare(a.Name, b.Name)
		})
		view := UnscheduledChallengeView{ChallengeID: challenge.ID, Challenge: challenge.Label, Children: challenge.Children}
		for _, r := range rooms {
			view.Rooms = append(view.Rooms, ItineraryRoomView{r.Name, r.Kind, r.Building})
		}
		view.Judged = slices.ContainsFunc(in.Evaluations, func(e Evaluation) bool {
			return e.RatingsComplete && rootID(in.Challenges, e.ChallengeID) == challenge.ID
		})
		itinerary.Unscheduled = append(itinerary.Unscheduled, view)
	}

	for _, a := range in.Appointments {
		if end := GradingClosesAt(a.DeadlineAt); shown[a.ID] && end.After(in.Now) && (itinerary.NextEndsAt == nil || end.Before(*itinerary.NextEndsAt)) {
			itinerary.NextEndsAt = &end
		}
	}
	return itinerary
}

// FeedbackEvaluation is an evaluation that may have feedback to share.
type FeedbackEvaluation struct {
	ID, ChallengeID string
	SubmittedAt     time.Time
}

// FeedbackResponse is one written answer on an evaluation.
type FeedbackResponse struct {
	EvaluationID, Label string
	DisplayOrder        int32
	Value               string
}

// FeedbackAnswer is one answer a hacker reads.
type FeedbackAnswer struct{ Label, Value string }

// FeedbackItem is the feedback of one evaluation.
type FeedbackItem struct {
	Challenge string
	Responses []FeedbackAnswer
}

// GroupFeedback is written feedback, one item per evaluation that has any to share,
// in challenge order then the order it arrived. It carries no judge and no score:
// the handler passes only member evaluations that hold every rating, and their
// public responses.
func GroupFeedback(evaluations []FeedbackEvaluation, responses []FeedbackResponse, challenges []dbq.JudgingChallenge) []FeedbackItem {
	byID := map[string]dbq.JudgingChallenge{}
	for _, c := range challenges {
		byID[c.ID] = c
	}
	sorted := slices.Clone(evaluations)
	slices.SortStableFunc(sorted, func(a, b FeedbackEvaluation) int {
		if d := byID[a.ChallengeID].DisplayOrder - byID[b.ChallengeID].DisplayOrder; d != 0 {
			return int(d)
		}
		if c := jstext.LocaleCompare(byID[a.ChallengeID].Label, byID[b.ChallengeID].Label); c != 0 {
			return c
		}
		return a.SubmittedAt.Compare(b.SubmittedAt)
	})

	var items []FeedbackItem
	for _, e := range sorted {
		item := FeedbackItem{Challenge: "Judging"}
		if c, ok := byID[e.ChallengeID]; ok {
			item.Challenge = c.Label
		}
		var mine []FeedbackResponse
		for _, r := range responses {
			if r.EvaluationID == e.ID && jstext.Trim(r.Value) != "" {
				mine = append(mine, r)
			}
		}
		slices.SortStableFunc(mine, func(a, b FeedbackResponse) int { return int(a.DisplayOrder - b.DisplayOrder) })
		for _, r := range mine {
			item.Responses = append(item.Responses, FeedbackAnswer{r.Label, jstext.Trim(r.Value)})
		}
		if len(item.Responses) > 0 {
			items = append(items, item)
		}
	}
	return items
}
