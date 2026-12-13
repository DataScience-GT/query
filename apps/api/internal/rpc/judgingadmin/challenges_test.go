// ports: none, new in the Go backend (the rules are packages/api/src/services/judging/challenges.test.ts, ported in internal/judging/intake)
package judgingadmin_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
)

type challengeWorld struct {
	*rig
	admin queryv1connect.JudgingAdminServiceClient
	h     string
}

func newChallengeWorld(t *testing.T) *challengeWorld {
	t.Helper()
	r := newRig(t)
	return &challengeWorld{rig: r, admin: r.organiser("organizer"), h: r.hackathon("Challenges")}
}

func (w *challengeWorld) create(req *queryv1.JudgingAdminServiceCreateChallengeRequest) (*queryv1.JudgingAdminServiceCreateChallengeResponse, error) {
	w.t.Helper()
	req.HackathonId = w.h
	res, err := w.admin.CreateChallenge(w.t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (w *challengeWorld) update(req *queryv1.JudgingAdminServiceUpdateChallengeRequest) (*queryv1.JudgingAdminServiceUpdateChallengeResponse, error) {
	w.t.Helper()
	res, err := w.admin.UpdateChallenge(w.t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (w *challengeWorld) remove(id string) error {
	w.t.Helper()
	_, err := w.admin.DeleteChallenge(w.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDeleteChallengeRequest{ChallengeId: id}))
	return err
}

func TestCreateChallengeAddsALabelCollapsedAndInOrder(t *testing.T) {
	t.Parallel()
	w := newChallengeWorld(t)
	first, err := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "  Best   Data  Story "})
	if err != nil {
		t.Fatal(err)
	}
	second, err := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Hack", Mode: ptr("remote")})
	if err != nil {
		t.Fatal(err)
	}
	if first.Label != "Best Data Story" || first.Mode != "scheduled" || first.DisplayOrder != 0 || first.IsGroup || second.DisplayOrder != 1 || second.Mode != "remote" {
		t.Errorf("created %v, %v", first, second)
	}
	if a := w.audits("judging.createChallenge"); len(a) != 2 || a[0].resourceID != first.Id || a[0].metadata["isGroup"] != false {
		t.Errorf("audit = %+v", a)
	}
}

func TestCreateChallengeRefusals(t *testing.T) {
	t.Parallel()
	w := newChallengeWorld(t)
	group, err := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Sponsors", IsGroup: ptr(true)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Hack", ParentId: &group.Id}); err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		req  *queryv1.JudgingAdminServiceCreateChallengeRequest
		code connect.Code
		msg  string
	}{
		"a label that is there already, whatever its case": {&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "best  HACK"}, connect.CodeAlreadyExists, "A challenge called best  HACK already exists."},
		"a group with a taken name":                        {&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "SPONSORS", IsGroup: ptr(true)}, connect.CodeAlreadyExists, "A group called SPONSORS already exists."},
		"an import match on a challenge":                   {&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Other", ImportLabelMatch: ptr("MLH")}, connect.CodeInvalidArgument, "Only a group collects imported labels."},
		"a parent that is not a group":                     {&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Other", ParentId: ptr(uuidOf(5))}, connect.CodeInvalidArgument, "That group is not part of this hackathon."},
		"a group inside a group":                           {&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Nested", IsGroup: ptr(true), ParentId: &group.Id}, connect.CodeInvalidArgument, "A group cannot sit inside another group."},
	} {
		_, err := w.create(c.req)
		refused(t, name, err, c.code, c.msg)
	}
	_, err = w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "   "})
	if code(err) != connect.CodeInvalidArgument {
		t.Errorf("a blank label: %v", err)
	}
}

func TestChallengesAreFrozenOnceAScheduleOrScoresDependOnThem(t *testing.T) {
	t.Parallel()
	w := newChallengeWorld(t)
	w.config(w.h)
	if _, err := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Hack"}); err != nil {
		t.Fatal(err)
	}
	w.exec(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, now(), now() + interval '1 day')`, w.h)
	_, err := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Another"})
	refused(t, "create after a schedule", err, connect.CodeFailedPrecondition, "A saved schedule was built on these challenges. Drop the schedule on the Schedule tab before regrouping them.")
}

func TestUpdateChallenge(t *testing.T) {
	t.Parallel()
	w := newChallengeWorld(t)
	w.config(w.h)
	group, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Sponsors", IsGroup: ptr(true), ImportLabelMatch: ptr("Sponsor")})
	hack, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Hack"})
	other, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Story"})

	t.Run("renames without a trace in the audit trail", func(t *testing.T) {
		got, err := w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: hack.Id, Label: ptr("  Best   Hack Ever ")})
		if err != nil || got.Label != "Best Hack Ever" || got.Mode != "scheduled" {
			t.Fatalf("got %v, %v", got, err)
		}
		if a := w.audits("judging.updateChallenge"); len(a) != 0 {
			t.Errorf("a rename was audited: %+v", a)
		}
	})
	t.Run("refuses a name that is taken", func(t *testing.T) {
		_, err := w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: hack.Id, Label: ptr("best story")})
		refused(t, "taken name", err, connect.CodeAlreadyExists, "A challenge called best story already exists.")
	})
	t.Run("moves a challenge into a group and out again, and audits the move", func(t *testing.T) {
		got, err := w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: hack.Id, Parent: &queryv1.JudgingAdminServiceUpdateChallengeRequest_ParentId{ParentId: group.Id}})
		if err != nil || got.ParentId == nil || *got.ParentId != group.Id {
			t.Fatalf("got %v, %v", got, err)
		}
		// Moving in makes the group a member of every project that opted in.
		got, err = w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: hack.Id, Parent: &queryv1.JudgingAdminServiceUpdateChallengeRequest_TopLevel{}})
		if err != nil || got.ParentId != nil {
			t.Fatalf("got %v, %v", got, err)
		}
		if a := w.audits("judging.updateChallenge"); len(a) != 2 || a[0].metadata["parentId"] != group.Id || a[1].metadata["parentId"] != nil {
			t.Errorf("audit = %+v", a)
		}
	})
	t.Run("clears an import match with an empty one, and only a group has one", func(t *testing.T) {
		got, err := w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: group.Id, ImportLabelMatch: ptr(" ")})
		if err != nil || got.ImportLabelMatch != nil {
			t.Fatalf("got %v, %v", got, err)
		}
		_, err = w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: other.Id, ImportLabelMatch: ptr("x")})
		refused(t, "match on a challenge", err, connect.CodeInvalidArgument, "Only a group collects imported labels.")
	})
	t.Run("refuses to move a challenge a room judges directly into a group", func(t *testing.T) {
		w.room(w.h, other.Id, "Room 9")
		_, err := w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: other.Id, Parent: &queryv1.JudgingAdminServiceUpdateChallengeRequest_ParentId{ParentId: group.Id}})
		refused(t, "move with a room", err, connect.CodeFailedPrecondition, "Room 9 judges Best Story directly. Point the room at the group or archive it before moving the challenge in.")
	})
	t.Run("a challenge that is gone", func(t *testing.T) {
		_, err := w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: uuidOf(404), Label: ptr("x")})
		refused(t, "missing", err, connect.CodeNotFound, "That challenge is gone. Refresh the list.")
	})
	t.Run("regrouping is fixed once a judge has scored, renaming is not", func(t *testing.T) {
		w.exec(`INSERT INTO "user" (id, email) VALUES ('judge', 'judge@example.test')`)
		entry := w.entry(w.h, "Scored")
		w.evaluation(w.h, w.judge(w.h, "judge"), entry, hack.Id)
		_, err := w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: hack.Id, Mode: ptr("remote")})
		refusedWith(t, "regroup after scoring", err, connect.CodeFailedPrecondition, "Judges have started scoring")
		if _, err := w.update(&queryv1.JudgingAdminServiceUpdateChallengeRequest{ChallengeId: hack.Id, Label: ptr("Best Hack Of All")}); err != nil {
			t.Errorf("rename after scoring: %v", err)
		}
	})
}

func TestDeleteChallenge(t *testing.T) {
	t.Parallel()
	w := newChallengeWorld(t)
	w.config(w.h)
	group, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Sponsors", IsGroup: ptr(true)})
	hack, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Hack", ParentId: &group.Id})

	t.Run("says what still hangs on it", func(t *testing.T) {
		entry := w.entry(w.h, "Tidewater")
		w.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id, is_opt_in) VALUES ($1, $2, $3, true)`, entry, hack.Id, w.h)
		w.room(w.h, hack.Id, "Room 1")
		w.room(w.h, hack.Id, "Room 2")
		refused(t, "challenge in use", w.remove(hack.Id), connect.CodeFailedPrecondition, "Best Hack is still in use: 1 project opted in, 2 rooms and tables (archived ones too).")
		refused(t, "group in use", w.remove(group.Id), connect.CodeFailedPrecondition, "Sponsors is still in use: 1 challenge in the group.")
	})
	t.Run("deletes one nothing uses", func(t *testing.T) {
		free, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Free"})
		if err := w.remove(free.Id); err != nil {
			t.Fatal(err)
		}
		if n := w.count(`SELECT count(*) FROM judging_challenge WHERE id = $1`, free.Id); n != 0 {
			t.Error("the challenge is still there")
		}
		if a := w.audits("judging.deleteChallenge"); len(a) != 1 || a[0].severity != "warn" || a[0].metadata["label"] != "Free" {
			t.Errorf("audit = %+v", a)
		}
	})
	t.Run("a challenge that is gone", func(t *testing.T) {
		refused(t, "missing", w.remove(uuidOf(404)), connect.CodeNotFound, "That challenge is gone. Refresh the list.")
	})
}

func TestListChallengesCountsWhatHangsOnEach(t *testing.T) {
	t.Parallel()
	w := newChallengeWorld(t)
	w.config(w.h)
	group, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Sponsors", IsGroup: ptr(true), Mode: ptr("unscheduled")})
	hack, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Hack", ParentId: &group.Id})
	live, gone := w.entry(w.h, "Live"), w.entry(w.h, "Gone")
	w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, gone)
	for _, e := range []string{live, gone} {
		w.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id, is_opt_in) VALUES ($1, $2, $3, true)`, e, hack.Id, w.h)
	}
	w.exec(`INSERT INTO judging_room (hackathon_id, challenge_id, name, kind) VALUES ($1, $2, 'Table 1', 'table'), ($1, $2, 'Room 1', 'room')`, w.h, group.Id)

	res, err := w.admin.ListChallenges(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListChallengesRequest{HackathonId: w.h}))
	if err != nil {
		t.Fatal(err)
	}
	views := map[string]*queryv1.JudgingAdminServiceChallengeView{}
	for _, c := range res.Msg.Challenges {
		views[c.Label] = c
	}
	g, h := views["Sponsors"], views["Best Hack"]
	if g.Rooms != 2 || g.Tables != 1 || g.Children != 1 || g.EffectiveMode != "unscheduled" {
		t.Errorf("group = %v", g)
	}
	// A removed project does not count; a challenge in a group judges as the group does.
	if h.OptIns != 1 || h.Entries != 1 || h.EffectiveMode != "unscheduled" || res.Msg.StructureLocked {
		t.Errorf("challenge = %v, locked = %v", h, res.Msg.StructureLocked)
	}
}

func TestSetEntryChallenges(t *testing.T) {
	t.Parallel()
	w := newChallengeWorld(t)
	w.config(w.h)
	group, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Sponsors", IsGroup: ptr(true)})
	hack, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Hack", ParentId: &group.Id})
	story, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "Best Story"})
	general, _ := w.create(&queryv1.JudgingAdminServiceCreateChallengeRequest{Label: "General", IsGeneral: ptr(true)})
	entry := w.entry(w.h, "Tidewater")
	set := func(ids ...string) (*queryv1.JudgingAdminServiceSetEntryChallengesResponse, error) {
		res, err := w.admin.SetEntryChallenges(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetEntryChallengesRequest{EntryId: entry, ChallengeIds: ids}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	t.Run("opts the project in and group and general memberships follow", func(t *testing.T) {
		res, err := set(hack.Id, story.Id, hack.Id)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.ChallengeIds) != 4 || res.ChallengeIds[0] != hack.Id || res.ChallengeIds[1] != story.Id {
			t.Errorf("challenges = %v", res.ChallengeIds)
		}
		if got := w.strings(`SELECT challenge_id || ' ' || is_opt_in FROM judging_entry_challenge WHERE entry_id = $1 ORDER BY 1`, entry); len(got) != 4 {
			t.Errorf("memberships = %v", got)
		}
		// General is no prize category, and the rest sort the way localeCompare does.
		if got := w.strings(`SELECT unnest(prize_categories) FROM judging_entry WHERE id = $1`, entry); strings.Join(got, ",") != "Best Hack,Best Story" {
			t.Errorf("prize categories = %v", got)
		}
	})
	t.Run("refuses a group, a challenge of another edition and a removed project", func(t *testing.T) {
		_, err := set(group.Id)
		refused(t, "a group", err, connect.CodeInvalidArgument, "Sponsors is a group. Pick challenges; group membership follows from them.")
		_, err = set(uuidOf(9))
		refused(t, "another edition", err, connect.CodeInvalidArgument, "One of those challenges is not part of this hackathon.")
		w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, entry)
		_, err = set(story.Id)
		refused(t, "removed project", err, connect.CodeInvalidArgument, "Restore the project before changing its challenges.")
		w.exec(`UPDATE judging_entry SET deleted_at = NULL WHERE id = $1`, entry)
	})
	t.Run("keeps a challenge the project presented in or was scored in", func(t *testing.T) {
		w.exec(`INSERT INTO "user" (id, email) VALUES ('judge', 'judge@example.test')`)
		w.evaluation(w.h, w.judge(w.h, "judge"), entry, story.Id)
		_, err := set(hack.Id)
		refused(t, "dropping a scored challenge", err, connect.CodeAlreadyExists, "Best Story already has a presentation or a judge's scores for this project, so it stays.")
		if a := w.audits("judging.setEntryChallenges"); len(a) != 0 {
			t.Errorf("a refused change was audited: %+v", a)
		}
	})
	t.Run("audits a change that dropped one", func(t *testing.T) {
		w.exec(`DELETE FROM judging_evaluation`)
		if _, err := set(hack.Id); err != nil {
			t.Fatal(err)
		}
		a := w.audits("judging.setEntryChallenges")
		if len(a) != 1 || a[0].metadata["dropped"] != 1.0 || a[0].metadata["challenges"] != 3.0 {
			t.Errorf("audit = %+v", a)
		}
		_ = general
	})
}
