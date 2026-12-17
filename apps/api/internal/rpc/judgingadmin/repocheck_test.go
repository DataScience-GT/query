// ports: packages/api/src/.internal-tests/repo-check-decisions.test.ts (the router's side: judging.admin.decideRepoCheck, reinstateRepoCheck, setRepoCheck; the rules and their storage are ported in internal/judging/intake)
package judgingadmin_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

type checkWorld struct {
	*rig
	admin         queryv1connect.JudgingAdminServiceClient
	h, other      string
	late, devpost string
	elsewhere     string
}

func newCheckWorld(t *testing.T) *checkWorld {
	t.Helper()
	r := newRig(t)
	w := &checkWorld{rig: r, admin: r.organiser("organizer"), h: r.hackathon("Hacklytics 2027"), other: r.hackathon("Hacklytics 2026")}
	r.config(w.h)
	r.config(w.other)
	w.late, w.devpost, w.elsewhere = r.entry(w.h, "Late"), r.entry(w.h, "Devpost"), r.entry(w.other, "Elsewhere")
	for _, c := range []struct{ h, entry, outcome string }{{w.h, w.late, "late"}, {w.h, w.devpost, "ok"}, {w.other, w.elsewhere, "late"}} {
		r.exec(`INSERT INTO judging_repo_check (entry_id, hackathon_id, outcome, checked_at, repo_owner, repo_name, repos, evidence)
			VALUES ($1, $2, $3, now(), 'team', 'app',
			  '[{"owner":"team","repo":"app","outcome":"late","pushedAt":"2027-02-08T10:00:00.000Z","evidence":{"commits":[{"sha":"abc","message":"fix","author":"ada","committedAt":"2027-02-08T10:00:00Z","url":"https://github.com/team/app/commit/abc"}],"pushes":[]}}]',
			  '{"commits":[],"pushes":[{"at":"2027-02-08T10:00:00Z","ref":"refs/heads/main","pusher":null}]}')`, c.entry, c.h, c.outcome)
	}
	return w
}

func (w *checkWorld) decide(entry, decision string, note *string) error {
	_, err := w.admin.DecideRepoCheck(w.t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDecideRepoCheckRequest{HackathonId: w.h, EntryId: entry, Decision: decision, Note: note}))
	return err
}

func (w *checkWorld) removed(entry string) bool {
	return one[bool](w.rig, `SELECT deleted_at IS NOT NULL FROM judging_entry WHERE id = $1`, entry)
}

func TestDecideRepoCheckDisqualifyingRemovesTheProjectAndRecordsWhoAndWhy(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	key := "hackathon:" + w.h + ":results"
	w.cache.Set(key, "results", 60e9)

	if err := w.decide(w.late, "disqualified", new("  pushed after the deadline  ")); err != nil {
		t.Fatal(err)
	}
	if !w.removed(w.late) {
		t.Error("the project is still in judging")
	}
	if held(w.cache, key) {
		t.Error("the cached results were not evicted")
	}
	got := w.strings(`SELECT decision || '|' || decided_by_id || '|' || note || '|' || removed_entry FROM judging_repo_check WHERE entry_id = $1`, w.late)
	if len(got) != 1 || got[0] != "disqualified|organizer|pushed after the deadline|true" {
		t.Errorf("check = %v", got)
	}
	a := w.audits("judging.repoCheck.disqualify")
	if len(a) != 1 || a[0].severity != "warn" || a[0].resourceID != w.late || a[0].metadata["removed"] != true || a[0].metadata["note"] != "pushed after the deadline" {
		t.Errorf("audit = %+v", a)
	}
}

func TestDecideRepoCheckClearingOnlyClosesTheFlag(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	key := "hackathon:" + w.h + ":results"
	w.cache.Set(key, "results", 60e9)
	if err := w.decide(w.late, "cleared", nil); err != nil {
		t.Fatal(err)
	}
	if w.removed(w.late) || !held(w.cache, key) {
		t.Errorf("clearing removed the project or evicted the results")
	}
	if a := w.audits("judging.repoCheck.clear"); len(a) != 1 || a[0].severity != "info" || a[0].metadata["removed"] != false || a[0].metadata["note"] != nil {
		t.Errorf("audit = %+v", a)
	}
}

func TestDecideRepoCheckRefusals(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	refused(t, "a project of another edition", w.decide(w.elsewhere, "cleared", nil), connect.CodeNotFound, "That project is gone. Refresh the list.")
	refused(t, "a project with no check", w.decide(w.entry(w.h, "Fresh"), "cleared", nil), connect.CodeNotFound, "That project has not been checked yet.")
	if err := w.decide(w.late, "disqualified", nil); err != nil {
		t.Fatal(err)
	}
	refused(t, "deciding twice", w.decide(w.late, "cleared", nil), connect.CodeFailedPrecondition, "Late is already disqualified. Reinstate it to change that.")
	if code(w.decide(w.devpost, "banned", nil)) != connect.CodeInvalidArgument {
		t.Error("an unknown decision should be refused")
	}
	if code(w.decide(w.devpost, "cleared", new(string(make([]byte, 501))))) != connect.CodeInvalidArgument {
		t.Error("a note of 501 characters should be refused")
	}
}

func TestDecideRepoCheckIsForAdminsOnly(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	rpctest.User(t, w.pool, "hacker")
	for who, c := range map[string]queryv1connect.JudgingAdminServiceClient{"hacker": w.as("hacker"), "bug tester": w.staff("tester", "bug_tester")} {
		_, err := c.DecideRepoCheck(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDecideRepoCheckRequest{HackathonId: w.h, EntryId: w.late, Decision: "disqualified"}))
		if code(err) != connect.CodePermissionDenied {
			t.Errorf("%s: %v", who, err)
		}
	}
	if w.removed(w.late) {
		t.Error("the project was removed")
	}
}

func TestReinstateRepoCheck(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	reinstate := func(entry string, note *string) error {
		_, err := w.admin.ReinstateRepoCheck(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceReinstateRepoCheckRequest{HackathonId: w.h, EntryId: entry, Note: note}))
		return err
	}
	refused(t, "a project that is not disqualified", reinstate(w.late, nil), connect.CodeFailedPrecondition, "Late is not disqualified.")

	if err := w.decide(w.late, "disqualified", nil); err != nil {
		t.Fatal(err)
	}
	key := "hackathon:" + w.h + ":results"
	w.cache.Set(key, "results", 60e9)
	if err := reinstate(w.late, new("appealed")); err != nil {
		t.Fatal(err)
	}
	if w.removed(w.late) || held(w.cache, key) {
		t.Errorf("the project is still out, or the results stayed cached")
	}
	if got := w.strings(`SELECT decision || '|' || note || '|' || removed_entry FROM judging_repo_check WHERE entry_id = $1`, w.late); got[0] != "cleared|appealed|false" {
		t.Errorf("check = %v", got)
	}
	if a := w.audits("judging.repoCheck.reinstate"); len(a) != 1 || a[0].severity != "warn" || a[0].metadata["note"] != "appealed" {
		t.Errorf("audit = %+v", a)
	}
}

func TestSetRepoCheck(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	set := func(enabled *bool, grace *int32) error {
		_, err := w.admin.SetRepoCheck(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetRepoCheckRequest{HackathonId: w.h, Enabled: enabled, GraceMinutes: grace}))
		return err
	}
	w.exec(`UPDATE judging_config SET repo_check_last_run_at = now() WHERE hackathon_id = $1`, w.h)

	if err := set(new(true), new(int32(15))); err != nil {
		t.Fatal(err)
	}
	// Due at once, and the flags not yet decided are worked out again with the new grace.
	got := w.strings(`SELECT repo_check_enabled || '|' || repo_check_grace_minutes || '|' || (repo_check_last_run_at IS NULL) FROM judging_config WHERE hackathon_id = $1`, w.h)
	if got[0] != "true|15|true" {
		t.Errorf("config = %v", got)
	}
	if n := w.count(`SELECT count(*) FROM judging_repo_check WHERE hackathon_id = $1`, w.h); n != 0 {
		t.Errorf("%d undecided checks were kept", n)
	}
	if a := w.audits("judging.repoCheck.configure"); len(a) != 1 || a[0].metadata["enabled"] != true || a[0].metadata["graceMinutes"] != 15.0 {
		t.Errorf("audit = %+v", a)
	}
	for name, err := range map[string]error{"an empty change": set(nil, nil), "a grace past a day": set(nil, new(int32(1441))), "a negative grace": set(nil, new(int32(-1)))} {
		if code(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestGetRepoCheckListsWhatItCouldNotClearUndecidedFirst(t *testing.T) {
	t.Parallel()
	w := newCheckWorld(t)
	if err := w.decide(w.late, "cleared", nil); err != nil {
		t.Fatal(err)
	}
	second := w.entry(w.h, "Aardvark")
	w.exec(`INSERT INTO judging_repo_check (entry_id, hackathon_id, outcome, checked_at) VALUES ($1, $2, 'unreadable', now())`, second, w.h)
	start := one[time.Time](w.rig, `SELECT hacking_start_time FROM hackathon WHERE id = $1`, w.h)

	res, err := w.admin.GetRepoCheck(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceGetRepoCheckRequest{HackathonId: w.h}))
	if err != nil {
		t.Fatal(err)
	}
	m := res.Msg
	if m.Enabled || m.GraceMinutes != 0 || m.Running || m.HasToken || m.JudgingOpen || m.Checked != 3 {
		t.Errorf("response = %v", m)
	}
	// 36 hours after hacking begins.
	if !m.Deadline.AsTime().Equal(start.Add(36 * time.Hour).Truncate(time.Millisecond)) {
		t.Errorf("deadline = %v, want %v", m.Deadline.AsTime(), start.Add(36*time.Hour))
	}
	// The one that is fine is left out; the undecided one comes before the decided one.
	if len(m.Flagged) != 2 || m.Flagged[0].Title != "Aardvark" || m.Flagged[1].Title != "Late" || m.Flagged[1].Decision != "cleared" {
		t.Fatalf("flagged = %v", m.Flagged)
	}
	late := m.Flagged[1]
	if late.Evidence == nil || len(late.Evidence.Pushes) != 1 || *late.Evidence.Pushes[0].Ref != "refs/heads/main" || late.Evidence.Pushes[0].Pusher != nil {
		t.Errorf("evidence = %v", late.Evidence)
	}
	if len(late.Repos) != 1 || late.Repos[0].Owner != "team" || len(late.Repos[0].Evidence.Commits) != 1 || *late.Repos[0].Evidence.Commits[0].Author != "ada" {
		t.Errorf("repos = %v", late.Repos)
	}
	if m.Flagged[0].Evidence != nil || len(m.Flagged[0].Repos) != 0 {
		t.Errorf("a check with no evidence has %v", m.Flagged[0])
	}
}

func TestRunRepoCheckNowRunsAnEditionWithNoProjectsToTheEnd(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.organiser("organizer")
	h := r.hackathon("Quiet")
	res, err := admin.RunRepoCheckNow(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceRunRepoCheckNowRequest{HackathonId: h}))
	if err != nil || !res.Msg.Started || !res.Msg.Finished {
		t.Fatalf("res = %v, %v", res, err)
	}
	if n := r.count(`SELECT count(*) FROM judging_config WHERE hackathon_id = $1 AND repo_check_last_run_at IS NOT NULL`, h); n != 1 {
		t.Error("the run was not stamped")
	}
	if a := r.audits("judging.repoCheck.run"); len(a) != 1 || a[0].resourceID != h {
		t.Errorf("audit = %+v", a)
	}
	_, err = admin.RunRepoCheckNow(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceRunRepoCheckNowRequest{HackathonId: uuidOf(404)}))
	refused(t, "a missing edition", err, connect.CodeNotFound, "That hackathon does not exist. Pick an edition from the judging page and try again.")
}
