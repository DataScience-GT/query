// ports: packages/api/src/services/check-in-flags.test.ts
package checkin_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

var at = time.Date(2027, 2, 6, 18, 0, 0, 0, time.UTC)

// floor is an edition with a participant, two events and the rows flags hang off.
type floor struct {
	*kit
	participant, userID string
	first, second       string // the event they were in, and the one they tried
}

func newFloor(t *testing.T) *floor {
	k := newKit(t)
	f := &floor{kit: k}
	f.userID = k.userNamed("ada", "ada l")
	f.participant = f.registered(k.hackathon, f.userID, "Ada", "Lovelace")
	f.first = k.event(k.hackathon, "BNY Workshop")
	f.second = k.event(k.hackathon, "Full Sail Fireside")
	return f
}

func (k *kit) event(hackathon, name string) string {
	return queryOne[string](k, `INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time) VALUES ($1, $2, 'workshop', 'Lobby', $3, $4) RETURNING id`, hackathon, name, at, at.Add(time.Hour))
}

func (k *kit) registered(hackathon, userID, first, last string) string {
	return queryOne[string](k, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, first_name, last_name) VALUES ($1, $2, 'checked_in', NULLIF($3, ''), NULLIF($4, '')) RETURNING id`, hackathon, userID, first, last)
}

// breach is the rule break of this participant trying the second event.
func (f *floor) breach() *points.RuleBreak {
	return &points.RuleBreak{ParticipantID: f.participant, EventID: f.second, ConflictEventID: f.first, Rule: "overlap", Method: "code", ActorID: f.userID, At: at}
}

type flagRow struct {
	attempts                        int32
	createdAt, lastAttemptAt        time.Time
	dismissedAt                     *time.Time
	rule, method                    string
	attemptedBy, eventID, conflicts *string
}

func (f *floor) flags() []flagRow {
	rows, err := f.pool.Query(context.Background(), `SELECT attempts, created_at, last_attempt_at, dismissed_at, rule, method, attempted_by_id, event_id, conflict_event_id FROM hackathon_check_in_flag ORDER BY created_at, id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []flagRow
	for rows.Next() {
		var r flagRow
		if err := rows.Scan(&r.attempts, &r.createdAt, &r.lastAttemptAt, &r.dismissedAt, &r.rule, &r.method, &r.attemptedBy, &r.eventID, &r.conflicts); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestFlagTable(t *testing.T) {
	t.Parallel()
	// Deleting an event must not delete the record that someone broke the rules at
	// it: prize review reads these long after a session is cancelled.
	t.Run("keeps the flag and clears the event when that event is deleted", func(t *testing.T) {
		f := newFloor(t)
		if err := checkin.RecordFlag(t.Context(), f.pool, f.hackathon, f.breach()); err != nil {
			t.Fatal(err)
		}
		f.exec(`DELETE FROM hackathon_event WHERE id = $1`, f.second)
		got := f.flags()
		if len(got) != 1 || got[0].eventID != nil || got[0].conflicts == nil || *got[0].conflicts != f.first {
			t.Fatalf("got %+v", got)
		}
		f.exec(`DELETE FROM hackathon_event WHERE id = $1`, f.first)
		if got := f.flags(); len(got) != 1 || got[0].conflicts != nil {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("still goes with its participant", func(t *testing.T) {
		f := newFloor(t)
		if err := checkin.RecordFlag(t.Context(), f.pool, f.hackathon, f.breach()); err != nil {
			t.Fatal(err)
		}
		f.exec(`DELETE FROM hackathon_participant WHERE id = $1`, f.participant)
		if got := f.flags(); len(got) != 0 {
			t.Errorf("got %+v", got)
		}
	})
}

func TestRecordFlag(t *testing.T) {
	t.Parallel()
	t.Run("inserts one row for the person, the event tried and the event they were in", func(t *testing.T) {
		f := newFloor(t)
		if err := checkin.RecordFlag(t.Context(), f.pool, f.hackathon, f.breach()); err != nil {
			t.Fatal(err)
		}
		got := f.flags()
		// Both timestamps come from the clock the rule was judged on, not from the
		// database's now().
		if len(got) != 1 || got[0].attempts != 1 || !got[0].createdAt.Equal(at) || !got[0].lastAttemptAt.Equal(at) || got[0].dismissedAt != nil ||
			got[0].rule != "overlap" || got[0].method != "code" || *got[0].attemptedBy != f.userID || *got[0].eventID != f.second || *got[0].conflicts != f.first {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("counts a repeat instead of adding a row, and leaves the dismissal alone", func(t *testing.T) {
		f := newFloor(t)
		if err := checkin.RecordFlag(t.Context(), f.pool, f.hackathon, f.breach()); err != nil {
			t.Fatal(err)
		}
		f.exec(`UPDATE hackathon_check_in_flag SET dismissed_at = $1`, at.Add(time.Minute))
		again := f.breach()
		again.At = at.Add(time.Hour)
		again.Method = "scan" // the first attempt's method stays
		if err := checkin.RecordFlag(t.Context(), f.pool, f.hackathon, again); err != nil {
			t.Fatal(err)
		}
		got := f.flags()
		if len(got) != 1 || got[0].attempts != 2 || !got[0].createdAt.Equal(at) || !got[0].lastAttemptAt.Equal(at.Add(time.Hour)) ||
			got[0].dismissedAt == nil || got[0].method != "code" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("keeps the staff member as the one who tried when there is no hacker", func(t *testing.T) {
		f := newFloor(t)
		b := f.breach()
		b.Method, b.Rule, b.ActorID = "scan", "too_soon", ""
		if err := checkin.RecordFlag(t.Context(), f.pool, f.hackathon, b); err != nil {
			t.Fatal(err)
		}
		got := f.flags()
		if len(got) != 1 || got[0].method != "scan" || got[0].rule != "too_soon" || got[0].attemptedBy != nil {
			t.Errorf("got %+v", got)
		}
	})
}

// refusal is the error the check-in rules return for a hacker trying the second
// event while in the first, as they come out of the rolled-back write.
func (f *floor) refusal() error {
	f.exec(`INSERT INTO hackathon_event_attendee (event_id, participant_id, checked_in_at) VALUES ($1, $2, $3)`, f.first, f.participant, at.Add(-5*time.Hour))
	_, err := points.RecordEventAttendance(context.Background(), f.pool, at, points.Attempt{
		Event:       points.Event{ID: f.second, Name: "Full Sail Fireside", Type: "workshop", Start: at, End: at.Add(time.Hour)},
		Participant: points.ParticipantRef{ID: f.participant, Name: "Ada Lovelace"}, Method: points.MethodCode, ActorID: f.userID,
	})
	if _, ok := errors.AsType[*points.RuleBreak](err); !ok {
		f.t.Fatalf("the rules did not refuse: %v", err)
	}
	return err
}

func TestFlaggingRuleBreaks(t *testing.T) {
	t.Parallel()
	t.Run("returns what the write returned and records nothing", func(t *testing.T) {
		f := newFloor(t)
		if err := checkin.FlaggingRuleBreaks(t.Context(), f.pool, f.hackathon, func() error { return nil }); err != nil {
			t.Error(err)
		}
		if len(f.flags()) != 0 {
			t.Error("a flag was written")
		}
	})
	t.Run("records a refusal for the check-in rules and returns the same error", func(t *testing.T) {
		f := newFloor(t)
		var refused error
		err := checkin.FlaggingRuleBreaks(t.Context(), f.pool, f.hackathon, func() error { refused = f.refusal(); return refused })
		if !errors.Is(err, refused) || code(err) != connect.CodePermissionDenied {
			t.Fatalf("got %v, want the same error %v", err, refused)
		}
		got := f.flags()
		if len(got) != 1 || got[0].rule != "overlap" || got[0].method != "code" || *got[0].attemptedBy != f.userID || *got[0].eventID != f.second || *got[0].conflicts != f.first || !got[0].createdAt.Equal(at) {
			t.Errorf("got %+v", got)
		}
		// The same person trying the same pair again adds to the attempts.
		_ = checkin.FlaggingRuleBreaks(t.Context(), f.pool, f.hackathon, func() error { return refused })
		if got := f.flags(); len(got) != 1 || got[0].attempts != 2 {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("ignores every other failure", func(t *testing.T) {
		f := newFloor(t)
		for _, e := range []error{
			errors.New("connection reset"),
			rpc.Refuse(connect.CodeAlreadyExists, "Already checked in."),
			rpc.Refuse(connect.CodePermissionDenied, "Not accepted."),
		} {
			if err := checkin.FlaggingRuleBreaks(t.Context(), f.pool, f.hackathon, func() error { return e }); !errors.Is(err, e) {
				t.Errorf("got %v, want %v", err, e)
			}
		}
		if len(f.flags()) != 0 {
			t.Error("a flag was written")
		}
	})
	t.Run("still returns the original refusal when the flag cannot be written", func(t *testing.T) {
		f := newFloor(t)
		refused := f.refusal()
		f.exec(`DELETE FROM hackathon_participant WHERE id = $1`, f.participant) // so the insert fails
		err := checkin.FlaggingRuleBreaks(t.Context(), f.pool, f.hackathon, func() error { return refused })
		// The person at the door reads the same sentence either way.
		if !errors.Is(err, refused) || code(err) != connect.CodePermissionDenied || message(err) != "You're already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. You can check into one event at a time." {
			t.Errorf("got %v", err)
		}
	})
	t.Run("is not thrown off when the pool itself is unusable", func(t *testing.T) {
		f := newFloor(t)
		refused := f.refusal()
		f.pool.Close()
		if err := checkin.FlaggingRuleBreaks(t.Context(), f.pool, f.hackathon, func() error { return refused }); !errors.Is(err, refused) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("records the flag even when the request was cancelled", func(t *testing.T) {
		f := newFloor(t)
		refused := f.refusal()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_ = checkin.FlaggingRuleBreaks(ctx, f.pool, f.hackathon, func() error { return refused })
		if len(f.flags()) != 1 {
			t.Error("the flag was lost with the request")
		}
	})
}

func TestEntriesForFlags(t *testing.T) {
	t.Parallel()
	flag := func(id string, teamID *string) checkin.FlagTarget {
		return checkin.FlagTarget{ID: id, ParticipantID: "part-" + id, UserID: "user-" + id, TeamID: teamID}
	}
	set := func(ids ...string) map[string]bool {
		m := map[string]bool{}
		for _, id := range ids {
			m[id] = true
		}
		return m
	}
	same := func(t *testing.T, got, want map[string]bool) {
		t.Helper()
		if !maps.Equal(got, want) {
			t.Errorf("got %v, want %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
		}
	}
	team1, team2 := new("team-1"), new("team-2")

	t.Run("puts a hacker's flag on their team's portal entry", func(t *testing.T) {
		got := checkin.EntriesForFlags([]checkin.FlagTarget{flag("f1", team1)}, []checkin.PortalEntryLink{
			{EntryID: "e-team", TeamID: team1, SubmittedByID: new("part-cap")},
			{EntryID: "e-other", TeamID: team2, SubmittedByID: new("part-x")},
		}, nil)
		same(t, got["f1"], set("e-team"))
	})
	t.Run("matches a solo project by who filed it", func(t *testing.T) {
		got := checkin.EntriesForFlags([]checkin.FlagTarget{flag("f1", nil)}, []checkin.PortalEntryLink{
			{EntryID: "e-solo", SubmittedByID: new("part-f1")},
			{EntryID: "e-not-me", SubmittedByID: new("part-other")},
		}, nil)
		same(t, got["f1"], set("e-solo"))
	})
	t.Run("does not treat a former captain as a member of the team's project", func(t *testing.T) {
		// They filed it, then moved to team-2: only the team link counts for a
		// project that has a team.
		got := checkin.EntriesForFlags([]checkin.FlagTarget{flag("f1", team2)}, []checkin.PortalEntryLink{
			{EntryID: "e-team-1", TeamID: team1, SubmittedByID: new("part-f1")},
		}, nil)
		same(t, got["f1"], set())
	})
	t.Run("does not match teamless hackers to teamless projects by their missing team", func(t *testing.T) {
		got := checkin.EntriesForFlags([]checkin.FlagTarget{flag("f1", nil)}, []checkin.PortalEntryLink{
			{EntryID: "e-solo", SubmittedByID: new("part-other")},
		}, nil)
		same(t, got["f1"], set())
	})
	t.Run("matches a member by account, which covers Devpost entries and claimed teammates", func(t *testing.T) {
		got := checkin.EntriesForFlags([]checkin.FlagTarget{flag("f1", nil)}, nil, []checkin.MemberEntryLink{
			{EntryID: "e-devpost", UserID: new("user-f1")},
			{EntryID: "e-unclaimed"},
			{EntryID: "e-else", UserID: new("user-else")},
		})
		same(t, got["f1"], set("e-devpost"))
	})
	t.Run("counts an entry once however many ways the hacker reaches it", func(t *testing.T) {
		got := checkin.EntriesForFlags([]checkin.FlagTarget{flag("f1", team1)},
			[]checkin.PortalEntryLink{{EntryID: "e1", TeamID: team1}},
			[]checkin.MemberEntryLink{{EntryID: "e1", UserID: new("user-f1")}, {EntryID: "e2", UserID: new("user-f1")}})
		same(t, got["f1"], set("e1", "e2"))
	})
	t.Run("gives every flag an answer, empty when it is on nobody's entry", func(t *testing.T) {
		got := checkin.EntriesForFlags([]checkin.FlagTarget{flag("f1", nil), flag("f2", team1)},
			[]checkin.PortalEntryLink{{EntryID: "e1", TeamID: team1}}, nil)
		if g, ok := got["f1"]; !ok || len(g) != 0 {
			t.Errorf("f1: %v, %v", g, ok)
		}
		same(t, got["f2"], set("e1"))
	})
}
