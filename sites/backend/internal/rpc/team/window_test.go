// ports: packages/api/src/.internal-tests/participant-edge.test.ts (2. Team window milestones), packages/api/src/.internal-tests/hackathon-flow.test.ts (5. Team window)
package team_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

const closed = "Team creation and editing is closed. It ends 34 hours after the hacking begins."

func TestWindowReportsEachMilestoneOfTheClock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		label            string
		offset           time.Duration
		isOpen, canLeave bool
	}{
		{"+12h, the instant the submission window opens", 12 * hour, true, true},
		{"+24h, the instant rosters lock", 24 * hour, true, false},
		{"+34h, the instant the window closes", 34 * hour, true, false},
		{"+34h and a millisecond", 34*hour + ms, false, false},
		{"+36h, the submission hard deadline", 36 * hour, false, false},
	}
	for _, tc := range tests {
		h := newHacking(t, tc.offset)
		w := h.window(t, "captain", h.edition)
		if w.IsOpen != tc.isOpen || w.CanCreate != tc.isOpen || w.CanJoin != tc.isOpen || w.CanLeave != tc.canLeave {
			t.Errorf("%s: got %v, want open=%v canLeave=%v", tc.label, w, tc.isOpen, tc.canLeave)
		}
	}
}

// Teams form from acceptance, not from +12h: two hours in, an accepted hacker can
// already create, join and leave.
func TestWindowReportsItSoThePageCanDisableInsteadOfFailing(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 2*hour)
	w := h.window(t, "captain", h.edition)
	if !w.IsOpen || !w.CanCreate || !w.CanJoin || !w.CanLeave {
		t.Errorf("got %v", w)
	}
	if got := w.ClosesAt.AsTime().Sub(w.LeaveLocksAt.AsTime()); got != 10*hour {
		t.Errorf("the roster locks %v before the window closes, want 10h", got)
	}
	if got := w.ClosesAt.AsTime(); !got.Equal(h.now.Add(32 * hour)) {
		t.Errorf("closes at %v, want 34h after kickoff", got)
	}
}

func TestWindowStillAllowsJoiningAfterTheLeaveLockUpToPlus34Hours(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 30*hour)
	if w := h.window(t, "captain", h.edition); !w.CanJoin || w.CanLeave {
		t.Errorf("got %v", w)
	}
}

// With no hacking start time the window runs from the start date.
func TestWindowRunsFromTheStartDateWhenThereIsNoHackingStartTime(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u")
	e := query[string](t, r, `INSERT INTO hackathon (name, status, start_date, end_date) VALUES ('Plain', 'open', $1, $2) RETURNING id`, r.now.Add(-10*hour), r.now.Add(hour))
	w, err := r.as("u").Window(t.Context(), connect.NewRequest(&queryv1.TeamServiceWindowRequest{HackathonId: e}))
	if err != nil {
		t.Fatal(err)
	}
	if got := w.Msg.ClosesAt.AsTime(); !got.Equal(r.now.Add(24 * hour)) {
		t.Errorf("closes at %v, want 34h after the start date", got)
	}
}

func TestWindowRefusesAnEditionThatDoesNotExist(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.user(t, "u")
	_, err := r.as("u").Window(t.Context(), connect.NewRequest(&queryv1.TeamServiceWindowRequest{HackathonId: "11111111-1111-4111-8111-111111111111"}))
	rpctest.Refused(t, "missing edition", err, connect.CodeNotFound, "Hackathon not found.")
	_, err = r.as("").Window(t.Context(), connect.NewRequest(&queryv1.TeamServiceWindowRequest{HackathonId: "11111111-1111-4111-8111-111111111111"}))
	rpctest.Refused(t, "signed out", err, connect.CodeUnauthenticated, "Not authenticated")
	_, err = r.as("u").Window(t.Context(), connect.NewRequest(&queryv1.TeamServiceWindowRequest{HackathonId: "nope"}))
	invalid(t, "bad id", err, "Invalid hackathon ID")
}

// No opening time: the window is open from acceptance up to +34h.
func TestATeamCanFormADayBeforeHackingStarts(t *testing.T) {
	t.Parallel()
	h := newHacking(t, -24*hour)
	h.register(t, h.edition, "early", "approved")
	if _, err := h.create(t, "early", h.edition, "Early birds"); err != nil {
		t.Error(err)
	}
}

func TestATeamCanFormAtExactlyPlus34HoursButNotOneMillisecondLater(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 34*hour)
	h.register(t, h.edition, "a", "approved")
	h.register(t, h.edition, "b", "approved")
	if _, err := h.create(t, "a", h.edition, "On time"); err != nil {
		t.Error(err)
	}
	h.moveTo(t, 34*hour+ms)
	_, err := h.create(t, "b", h.edition, "Late")
	rpctest.Refused(t, "late", err, connect.CodePermissionDenied, closed)
}

func TestARosterLocksAtTheExactInstantOfPlus24Hours(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 24*hour)
	h.register(t, h.edition, "mate", "approved")
	h.seat(t, query[string](t, h.rig, `SELECT id FROM hackathon_participant WHERE user_id = 'mate'`), h.team)
	_, err := h.leave(t, "mate", h.edition)
	rpctest.Refused(t, "locked", err, connect.CodePermissionDenied, "Teams are locked. You cannot leave a team within 12 hours of the project deadline.")

	h.moveTo(t, 24*hour-ms)
	res, err := h.leave(t, "mate", h.edition)
	if err != nil || !res.Success {
		t.Errorf("one millisecond earlier: %v, %v", res, err)
	}
}

func TestCreateTeamIsRefusedOnceTheWindowClosed(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 40*hour)
	h.register(t, h.edition, "late", "approved")
	_, err := h.create(t, "late", h.edition, "Too late")
	rpctest.Refused(t, "closed", err, connect.CodePermissionDenied, closed)
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_team WHERE name = 'Too late'`); n != 0 {
		t.Errorf("%d teams were written", n)
	}
}

func TestLeaveTeamIsRefusedInsideTheFinalTwelveHours(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 30*hour)
	h.register(t, h.edition, "mate", "approved")
	h.seat(t, query[string](t, h.rig, `SELECT id FROM hackathon_participant WHERE user_id = 'mate'`), h.team)
	_, err := h.leave(t, "mate", h.edition)
	rpctest.Refused(t, "locked", err, connect.CodePermissionDenied, "Teams are locked. You cannot leave a team within 12 hours of the project deadline.")
}

// Disbanding empties a roster just as leaving does, so it shuts at the same lock.
func TestDisbandTeamIsRefusedOnceRostersHaveLocked(t *testing.T) {
	t.Parallel()
	h := newHacking(t, 30*hour)
	err := h.disband(t, "captain", h.edition, h.team)
	rpctest.Refused(t, "locked", err, connect.CodePermissionDenied, "Teams are locked. You cannot disband a team within 12 hours of the project deadline.")
	if n := query[int](t, h.rig, `SELECT count(*) FROM hackathon_team WHERE id = $1`, h.team); n != 1 {
		t.Error("the team was deleted")
	}
}
