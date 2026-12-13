// ports: packages/api/src/.internal-tests/check-in-flags-desk.test.ts
package judgingdesk_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
)

// What an organiser sees about a flag. None of it may reach a judge.
const (
	flgHackerID      = "73b1f587-92a4-43c5-80d6-4b5c6d7e8f90"
	flgHackerEmail   = "mia.okafor@example.com"
	flgHackerName    = "Mia Okafor"
	flgTriedEvent    = "Opening Ceremony"
	flgConflictEvent = "BNY Mellon Workshop"
)

// flgWorld is an edition with a General challenge, a judge at the desk, and a
// hacker on a team. The hacker's flag exists once flag is called.
type flgWorld struct {
	*rig
	rec                 *recorder
	judge               queryv1connect.JudgingDeskServiceClient
	general             string
	team, otherTeam     string
	participant, flagID string
}

var flgJudges = []struct {
	kind string
	seat func(w *flgWorld) who
}{
	{"member judge", func(w *flgWorld) who { user, _ := w.checkedInJudge("grace"); return who{user: user} }},
	{"guest judge", func(w *flgWorld) who {
		return who{guest: w.guestAt(w.room(w.general, "Table 1"), "Guest Judge").token}
	}},
}

func flgNewWorld(t *testing.T, seat func(*flgWorld) who) *flgWorld {
	r, rec := newRecordedRig(t)
	w := &flgWorld{rig: r, rec: rec}
	w.general = r.challenge("General", "unscheduled", true, nil)
	w.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, flgHackerID, flgHackerEmail, flgHackerName)
	w.team = w.id(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'Tidewater Crew', $2) RETURNING id`, w.hack, flgHackerID)
	w.otherTeam = w.id(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'Quiet Gardeners', $2) RETURNING id`, w.hack, w.user("rival"))
	w.participant = w.id(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, team_id, first_name, last_name)
		VALUES ($1, $2, 'checked_in', $3, 'Mia', 'Okafor') RETURNING id`, w.hack, flgHackerID, w.team)
	w.judge = w.desk(seat(w))
	return w
}

// flag is the hacker's open flag, with the two events it names.
func (w *flgWorld) flag() {
	var events [2]string
	for i, name := range []string{flgTriedEvent, flgConflictEvent} {
		events[i] = w.id(`INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time)
			VALUES ($1, $2, 'ceremony', 'Atrium', $3, $4) RETURNING id`, w.hack, name, minutesAgo(60), minutesAhead(60))
	}
	w.flagID = w.id(`INSERT INTO hackathon_check_in_flag (hackathon_id, participant_id, event_id, conflict_event_id, rule, method, attempts)
		VALUES ($1, $2, $3, $4, 'overlap', 'code', 3) RETURNING id`, w.hack, w.participant, events[0], events[1])
}

// portalPair is the entries of two projects under General: one filed by the
// hacker's team and one by another.
func (w *flgWorld) portalPair() (flagged, clean string) {
	filed := func(title, team string) string {
		project := w.id(`INSERT INTO hackathon_project (hackathon_id, team_id, name, description) VALUES ($1, $2, $3, 'About') RETURNING id`, w.hack, team, title)
		entry := w.id(`INSERT INTO judging_entry (hackathon_id, source, source_project_id, title, demo_links, technologies, universities, prize_categories)
			VALUES ($1, 'portal', $2, $3, '{}', '{}', '{}', '{}') RETURNING id`, w.hack, project, title)
		w.enter(entry, w.general)
		return entry
	}
	return filed("Tidewater", w.team), filed("Quiet Garden", w.otherTeam)
}

// list is the project list with every project in view.
func (w *flgWorld) list(t *testing.T) *queryv1.JudgingDeskServiceProjectsResponse {
	t.Helper()
	w.rec.reset()
	res, err := w.judge.Projects(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectsRequest{HackathonId: w.hack, InMyRoomOnly: ptr(false)}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func (w *flgWorld) sheet(t *testing.T, entry string) *queryv1.JudgingDeskServiceProjectResponse {
	t.Helper()
	w.rec.reset()
	res, err := w.judge.Project(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectRequest{HackathonId: w.hack, EntryId: entry}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// marks is each listed project's flagged boolean by id.
func flgMarks(res *queryv1.JudgingDeskServiceProjectsResponse) map[string]bool {
	marks := map[string]bool{}
	for _, project := range res.Projects {
		marks[project.Id] = project.Flagged
	}
	return marks
}

// assertNoOrganiserFacts fails when the serialized response holds anything about
// the flag beyond a boolean. Call it after flag.
func (w *flgWorld) assertNoOrganiserFacts(t *testing.T, response proto.Message) {
	t.Helper()
	serialized, err := protojson.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{
		"email", "userId", w.flagID, w.participant, flgHackerID, w.team,
		flgHackerEmail, flgHackerName, flgTriedEvent, flgConflictEvent, "overlap", "too_soon", "attempts",
	} {
		if strings.Contains(string(serialized), secret) {
			t.Errorf("the response holds %q: %s", secret, serialized)
		}
	}
}

// assertHackerUnread fails when the last call read the events or the people behind
// the flag. The judge's own account is read to refuse a judge who is on the team,
// so the check is on the hacker's.
func (w *flgWorld) assertHackerUnread(t *testing.T) {
	t.Helper()
	for _, table := range []string{"hackathon_event", "first_name", "last_name"} {
		if n := w.rec.ran(table); n != 0 {
			t.Errorf("%s was read %d times", table, n)
		}
	}
	for _, s := range w.rec.statements() {
		if strings.Contains(s.sql, `"user"`) && strings.Contains(fmt.Sprint(s.args), flgHackerID) {
			t.Errorf("read the hacker's account: %s", s.sql)
		}
		if !strings.Contains(s.sql, "hackathon_check_in_flag") {
			continue
		}
		for _, column := range []string{"name", "email", "rule", "method", "event", "attempt"} {
			if strings.Contains(s.sql, column) {
				t.Errorf("the flag read selects %q: %s", column, s.sql)
			}
		}
	}
}

func TestFlgCheckInFlagsAtTheDesk(t *testing.T) {
	t.Parallel()
	for _, j := range flgJudges {
		t.Run("check-in flags at the desk for a "+j.kind, func(t *testing.T) {
			t.Run("desk.projects", func(t *testing.T) {
				t.Run("marks the flagged team's project true and the other false", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()
					flagged, clean := w.portalPair()

					got := flgMarks(w.list(t))
					if want := map[string]bool{flagged: true, clean: false}; !maps.Equal(got, want) {
						t.Errorf("got %v, want %v", got, want)
					}
				})

				t.Run("marks a project flagged through a member row, as a Devpost entry is", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()
					notHers := w.entry("Tidewater", w.general)
					hers := w.entry("Quiet Garden", w.general)
					w.teamMember(hers, flgHackerName, flgHackerEmail, ptr(flgHackerID))

					got := flgMarks(w.list(t))
					if want := map[string]bool{hers: true, notHers: false}; !maps.Equal(got, want) {
						t.Errorf("got %v, want %v", got, want)
					}
				})

				t.Run("is false for every project when nobody is flagged", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					first, second := w.portalPair()

					got := flgMarks(w.list(t))
					if want := map[string]bool{first: false, second: false}; !maps.Equal(got, want) {
						t.Errorf("got %v, want %v", got, want)
					}
				})

				t.Run("adds a boolean to each project and nothing else about the flag", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()
					w.portalPair()

					res := w.list(t)
					if len(res.Projects) != 2 {
						t.Fatalf("listed %d projects, want 2", len(res.Projects))
					}
					want := []string{"assignedToYou", "challenges", "flagged", "grading", "hasDraft", "id", "myEvaluation", "participantCount", "presentation", "reservedUntil", "title"}
					fields := res.Projects[0].ProtoReflect().Descriptor().Fields()
					var got []string
					for i := range fields.Len() {
						got = append(got, fields.Get(i).JSONName())
					}
					slices.Sort(got)
					if !slices.Equal(got, want) {
						t.Errorf("a listed project has the fields %v, want %v", got, want)
					}
					w.assertNoOrganiserFacts(t, res)
				})

				t.Run("asks for flags once for the whole list, not once per project", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()
					w.portalPair()

					w.list(t)
					if n := w.rec.ran("hackathon_check_in_flag"); n != 1 {
						t.Errorf("asked for flags %d times, want 1", n)
					}
				})

				t.Run("never reads the people or events behind a flag", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()
					w.portalPair()

					w.list(t)
					w.assertHackerUnread(t)
				})

				t.Run("does not look for flags when there are no projects", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()

					if res := w.list(t); len(res.Projects) != 0 {
						t.Errorf("listed %d projects, want none", len(res.Projects))
					}
					if n := w.rec.ran("hackathon_check_in_flag"); n != 0 {
						t.Errorf("asked for flags %d times, want none", n)
					}
				})
			})

			t.Run("desk.project", func(t *testing.T) {
				t.Run("marks the flagged team's project true", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()
					flagged, _ := w.portalPair()

					if !w.sheet(t, flagged).Entry.Flagged {
						t.Error("the flagged team's project is not marked")
					}
				})

				t.Run("marks another team's project false", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()
					_, clean := w.portalPair()

					if w.sheet(t, clean).Entry.Flagged {
						t.Error("another team's project is marked")
					}
				})

				t.Run("is false when nobody is flagged", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					flagged, _ := w.portalPair()

					if w.sheet(t, flagged).Entry.Flagged {
						t.Error("a project is marked with no flag")
					}
				})

				t.Run("tells the judge nothing more than the boolean", func(t *testing.T) {
					w := flgNewWorld(t, j.seat)
					w.flag()
					flagged, _ := w.portalPair()

					res := w.sheet(t, flagged)
					if !res.Entry.Flagged {
						t.Error("the flagged team's project is not marked")
					}
					w.assertNoOrganiserFacts(t, res)
					w.assertHackerUnread(t)
					if n := w.rec.ran("hackathon_check_in_flag"); n != 1 {
						t.Errorf("asked for flags %d times, want 1", n)
					}
				})
			})
		})
	}
}
