// ports: none. The TypeScript resets had no router test; the rules are run against the real tables in internal/judging/intake, and these check each reset is wired to its name, its audit row and the results cache.
package judgingadmin_test

import (
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

func TestEveryResetTakesTheHackathonsNameTypedOut(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	resets := map[string]func(confirmation string) error{
		"dropEvaluations": func(c string) error {
			_, err := w.admin.DropEvaluations(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDropEvaluationsRequest{HackathonId: w.h, Confirmation: c}))
			return err
		},
		"resetProjects": func(c string) error {
			_, err := w.admin.ResetProjects(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceResetProjectsRequest{HackathonId: w.h, Confirmation: c}))
			return err
		},
		"dropRooms": func(c string) error {
			_, err := w.admin.DropRooms(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDropRoomsRequest{HackathonId: w.h, Confirmation: c}))
			return err
		},
		"resetSetup": func(c string) error {
			_, err := w.admin.ResetSetup(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceResetSetupRequest{HackathonId: w.h, Confirmation: c}))
			return err
		},
		"resetLaunch": func(c string) error {
			_, err := w.admin.ResetLaunch(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceResetLaunchRequest{HackathonId: w.h, Confirmation: c}))
			return err
		},
		"resetAll": func(c string) error {
			_, err := w.admin.ResetAll(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceResetAllRequest{HackathonId: w.h, Confirmation: c}))
			return err
		},
	}
	for name, reset := range resets {
		refused(t, name+" with another name", reset("Hacklytics 2020"), connect.CodeInvalidArgument, "That is not the hackathon's name. Type Rooms exactly to confirm.")
		if got := code(reset("   ")); got != connect.CodeInvalidArgument {
			t.Errorf("%s with a blank name: %v", name, got)
		}
		if n := w.count(`SELECT count(*) FROM judging_building`); n != 1 {
			t.Fatalf("%s with the wrong name changed something", name)
		}
	}
	if len(w.audits("judging.dropRooms")) != 0 {
		t.Error("a refused reset was audited")
	}
	// The name is trimmed, as zod trimmed it.
	if err := resets["resetLaunch"]("  Rooms  "); err != nil {
		t.Errorf("a typed name with spaces: %v", err)
	}
}

func TestAResetCountsWhatWentAuditsItCriticalAndEvictsTheResultsItChanges(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	w.exec(`INSERT INTO "user" (id, email) VALUES ('judge', 'judge@example.test')`)
	entry := w.entry(w.h, "Tidewater")
	w.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id, is_opt_in) VALUES ($1, $2, $3, true)`, entry, w.challenge, w.h)
	room, _ := w.createRoom("Room 1")
	w.evaluation(w.h, w.judge(w.h, "judge"), entry, w.challenge)
	w.exec(`INSERT INTO judging_placement (hackathon_id, entry_id, placement) VALUES ($1, $2, 1)`, w.h, entry)
	w.exec(`INSERT INTO judging_announcement (hackathon_id, room_id, message) VALUES ($1, $2, 'Hi')`, w.h, room.Id)
	key := "hackathon:" + w.h + ":results"
	w.cache.Set(key, "results", 60e9)

	evals, err := w.admin.DropEvaluations(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDropEvaluationsRequest{HackathonId: w.h, Confirmation: "Rooms"}))
	if err != nil || evals.Msg.Evaluations != 1 || evals.Msg.Placements != 1 {
		t.Fatalf("dropEvaluations = %v, %v", evals, err)
	}
	if held(w.cache, key) {
		t.Error("dropping evaluations left the cached results")
	}
	if a := w.audits("judging.dropEvaluations"); len(a) != 1 || a[0].severity != "critical" || a[0].metadata["evaluations"] != 1.0 {
		t.Errorf("audit = %+v", a)
	}

	// Dropping rooms leaves the results alone: nothing they show changed.
	w.cache.Set(key, "results", 60e9)
	rooms, err := w.admin.DropRooms(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDropRoomsRequest{HackathonId: w.h, Confirmation: "Rooms"}))
	if err != nil || rooms.Msg.Rooms != 1 || rooms.Msg.Announcements != 1 || !held(w.cache, key) {
		t.Fatalf("dropRooms = %v, %v, results held %v", rooms, err, held(w.cache, key))
	}

	projects, err := w.admin.ResetProjects(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceResetProjectsRequest{HackathonId: w.h, Confirmation: "Rooms"}))
	if err != nil || projects.Msg.Entries != 1 || held(w.cache, key) {
		t.Fatalf("resetProjects = %v, %v, results held %v", projects, err, held(w.cache, key))
	}

	if _, err := w.admin.ResetSetup(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceResetSetupRequest{HackathonId: w.h, Confirmation: "Rooms"})); err != nil {
		t.Fatal(err)
	}
	w.cache.Set(key, "results", 60e9)
	all, err := w.admin.ResetAll(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceResetAllRequest{HackathonId: w.h, Confirmation: "Rooms"}))
	if err != nil || held(w.cache, key) || all.Msg.ScheduleDropped {
		t.Fatalf("resetAll = %v, %v", all, err)
	}
	if got := w.strings(`SELECT label FROM judging_challenge WHERE hackathon_id = $1 ORDER BY display_order`, w.h); len(got) != 2 || got[0] != "General" {
		t.Errorf("resetAll should leave the starter groups: %v", got)
	}
	for _, action := range []string{"judging.resetProjects", "judging.dropRooms", "judging.resetSetup", "judging.resetAll"} {
		if a := w.audits(action); len(a) != 1 || a[0].severity != "critical" {
			t.Errorf("%s audit = %+v", action, a)
		}
	}
}
