// ports: packages/api/src/.internal-tests/check-in-flags-organizer.test.ts
package judgingadmin_test

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// flagWorld is two editions with a project each, and a check-in flag on the first's.
type flagWorld struct {
	*rig
	a, b                  string
	entry1, entry2, other string
	flag1, flagOther      string
}

func newFlagWorld(t *testing.T) *flagWorld {
	t.Helper()
	r := newRig(t)
	w := &flagWorld{rig: r, a: r.hackathon("Hacklytics 2027"), b: r.hackathon("Hacklytics 2026")}
	r.config(w.a)
	r.config(w.b)
	w.entry1, w.entry2 = r.entry(w.a, "Project 1"), r.entry(w.a, "Project 2")
	w.other = r.entry(w.b, "Elsewhere")
	w.flag1 = r.flag(w.a, w.entry1, "ada", "Ada", "Lovelace")
	w.flagOther = r.flag(w.b, w.other, "grace", "Grace", "Hopper")
	return w
}

func entriesOf(res *connect.Response[queryv1.JudgingAdminServiceListEntriesResponse]) []string {
	var titles []string
	for _, e := range res.Msg.Entries {
		titles = append(titles, e.Title)
	}
	return titles
}

func TestListEntriesPutsFlagsAndPrizeStatusOnTheProject(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	admin := w.organiser("admin_user")
	w.exec(`UPDATE judging_entry SET prize_ineligible_at = now() WHERE id = $1`, w.entry1)
	w.exec(`UPDATE hackathon_check_in_flag SET last_attempt_at = created_at + interval '90 minutes' WHERE id = $1`, w.flag1)

	res, err := admin.ListEntries(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListEntriesRequest{HackathonId: w.a}))
	if err != nil {
		t.Fatal(err)
	}
	if got := entriesOf(res); !slices.Equal(got, []string{"Project 1", "Project 2"}) {
		t.Fatalf("entries = %v", got)
	}
	first, second := res.Msg.Entries[0], res.Msg.Entries[1]
	if !first.PrizeIneligible || second.PrizeIneligible {
		t.Errorf("prize ineligible = %v, %v; want true, false", first.PrizeIneligible, second.PrizeIneligible)
	}
	// Only this edition's flags, and only on the project the hacker is on.
	if len(first.CheckInFlags) != 1 || len(second.CheckInFlags) != 0 {
		t.Fatalf("flags = %d, %d; want 1, 0", len(first.CheckInFlags), len(second.CheckInFlags))
	}
	f := first.CheckInFlags[0]
	if f.Id != w.flag1 || f.ParticipantName != "Ada Lovelace" || f.Rule != "overlap" || f.Method != "code" || f.Attempts != 3 || f.Dismissed {
		t.Errorf("flag = %v", f)
	}
	if f.EventName != "A deleted event" || f.ConflictEventName != "A deleted event" {
		t.Errorf("event names = %q, %q", f.EventName, f.ConflictEventName)
	}
}

func TestListEntriesOfAnEmptyEdition(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.hackathon("Empty")
	res, err := r.organiser("admin_user").ListEntries(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListEntriesRequest{HackathonId: h}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Total != 0 || len(res.Msg.Entries) != 0 || res.Msg.Page != 1 || res.Msg.PageSize != 50 {
		t.Errorf("res = %v", res.Msg)
	}
}

func TestListEntriesAppliesNoFlagConditionUnlessAsked(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	admin := w.organiser("admin_user")
	for _, flagged := range []*bool{nil, new(false)} {
		res, err := admin.ListEntries(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListEntriesRequest{HackathonId: w.a, Flagged: flagged}))
		if err != nil {
			t.Fatal(err)
		}
		if res.Msg.Total != 2 {
			t.Errorf("flagged = %v: total = %d, want 2", flagged, res.Msg.Total)
		}
	}
}

func TestListEntriesNarrowsThePageAndTheTotalToOpenFlags(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	admin := w.organiser("admin_user")
	req := &queryv1.JudgingAdminServiceListEntriesRequest{HackathonId: w.a, Flagged: new(true)}

	res, err := admin.ListEntries(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	// The total is the flagged total, not the edition's.
	if got := entriesOf(res); res.Msg.Total != 1 || !slices.Equal(got, []string{"Project 1"}) {
		t.Errorf("total = %d, entries = %v", res.Msg.Total, got)
	}

	// Nothing open: nothing matches, which is not the same as no filter.
	w.exec(`UPDATE hackathon_check_in_flag SET dismissed_at = now() WHERE id = $1`, w.flag1)
	res, err = admin.ListEntries(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Total != 0 || len(res.Msg.Entries) != 0 {
		t.Errorf("total = %d, entries = %v; want none", res.Msg.Total, entriesOf(res))
	}
}

func TestListEntriesCombinesTheFlagFilterWithTheOthers(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	admin := w.organiser("admin_user")
	flagged := &queryv1.JudgingAdminServiceListEntriesRequest{HackathonId: w.a, Flagged: new(true)}

	flagged.Source = new("portal")
	res, err := admin.ListEntries(t.Context(), connect.NewRequest(flagged))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Total != 0 {
		t.Errorf("a portal-only list of devpost projects has total %d", res.Msg.Total)
	}

	flagged.Source, flagged.Status = new("devpost"), new("live")
	if res, err = admin.ListEntries(t.Context(), connect.NewRequest(flagged)); err != nil {
		t.Fatal(err)
	}
	if got := entriesOf(res); !slices.Equal(got, []string{"Project 1"}) {
		t.Errorf("entries = %v", got)
	}
}

func TestOverviewCountsTheOpenCheckInFlagsAndNothingAboutThem(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	res, err := w.organiser("admin_user").Overview(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceOverviewRequest{HackathonId: w.a}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.Counts.CheckInFlags.Open; got != 1 {
		t.Errorf("open flags = %d, want 1", got)
	}

	w.exec(`UPDATE hackathon_check_in_flag SET dismissed_at = now() WHERE hackathon_id = $1`, w.a)
	res, err = w.as("admin_user").Overview(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceOverviewRequest{HackathonId: w.b}))
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Msg.Counts.CheckInFlags.Open; got != 1 {
		t.Errorf("another edition's open flags = %d, want 1", got)
	}
}

func TestOverviewAnswersARepeatReadFromTheCache(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	admin := w.organiser("admin_user")
	overview := func(h string) *queryv1.JudgingAdminServiceOverviewResponse {
		t.Helper()
		res, err := admin.Overview(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceOverviewRequest{HackathonId: h}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	if got := overview(w.a).Counts.CheckInFlags.Open; got != 1 {
		t.Fatalf("open flags = %d, want 1", got)
	}

	// Closed behind the cache's back: a repeat read does not look.
	w.exec(`UPDATE hackathon_check_in_flag SET dismissed_at = now() WHERE id = $1`, w.flag1)
	if got := overview(w.a).Counts.CheckInFlags.Open; got != 1 {
		t.Errorf("repeat read saw %d open flags; the cache should still hold 1", got)
	}

	// Editions are kept apart.
	if got := overview(w.b); got.Hackathon.Name != "Hacklytics 2026" || got.Counts.CheckInFlags.Open != 1 {
		t.Errorf("other edition = %v", got)
	}
}

func TestOverviewReadsFreshAfterAnOrganisersOwnChange(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	admin := w.organiser("admin_user")
	overview := func() int32 {
		t.Helper()
		res, err := admin.Overview(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceOverviewRequest{HackathonId: w.a}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Counts.CheckInFlags.Open
	}
	if got := overview(); got != 1 {
		t.Fatalf("open flags = %d, want 1", got)
	}
	if _, err := admin.DismissCheckInFlag(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDismissCheckInFlagRequest{HackathonId: w.a, FlagId: w.flag1, Dismissed: true})); err != nil {
		t.Fatal(err)
	}
	if got := overview(); got != 0 {
		t.Errorf("open flags after dismissing = %d, want 0", got)
	}
}

func TestOverviewDoesNotCacheAFailure(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.organiser("admin_user")
	missing := uuidOf(404)
	for range 2 {
		_, err := admin.Overview(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceOverviewRequest{HackathonId: missing}))
		refused(t, "overview of a missing edition", err, connect.CodeNotFound, "That hackathon does not exist. Pick an edition from the judging page and try again.")
	}
}

func TestDismissCheckInFlag(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	admin := w.organiser("admin_user")
	dismiss := func(h, flag string, dismissed bool) error {
		_, err := admin.DismissCheckInFlag(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDismissCheckInFlagRequest{HackathonId: h, FlagId: flag, Dismissed: dismissed}))
		return err
	}
	state := func(flag string) (bool, string) {
		return one[bool](w.rig, `SELECT dismissed_at IS NOT NULL FROM hackathon_check_in_flag WHERE id = $1`, flag),
			one[string](w.rig, `SELECT coalesce(dismissed_by_id, '') FROM hackathon_check_in_flag WHERE id = $1`, flag)
	}

	t.Run("dismisses a flag and records who", func(t *testing.T) {
		if err := dismiss(w.a, w.flag1, true); err != nil {
			t.Fatal(err)
		}
		if dismissed, by := state(w.flag1); !dismissed || by != "admin_user" {
			t.Errorf("dismissed = %v by %q", dismissed, by)
		}
		a := w.audits("judging.dismissCheckInFlag")
		if len(a) != 1 || a[0].userID != "admin_user" || a[0].resourceID != w.flag1 || a[0].severity != "info" || a[0].metadata["hackathonId"] != w.a {
			t.Errorf("audit = %+v", a)
		}
	})
	t.Run("opens a dismissed flag again", func(t *testing.T) {
		if err := dismiss(w.a, w.flag1, false); err != nil {
			t.Fatal(err)
		}
		if dismissed, by := state(w.flag1); dismissed || by != "" {
			t.Errorf("dismissed = %v by %q", dismissed, by)
		}
		if a := w.audits("judging.reopenCheckInFlag"); len(a) != 1 || a[0].resourceID != w.flag1 {
			t.Errorf("audit = %+v", a)
		}
	})
	t.Run("refuses a flag that belongs to another hackathon, and one that does not exist", func(t *testing.T) {
		const gone = "That flag is gone. Refresh the list."
		refused(t, "other edition", dismiss(w.a, w.flagOther, true), connect.CodeNotFound, gone)
		refused(t, "no such flag", dismiss(w.a, uuidOf(404), true), connect.CodeNotFound, gone)
		if dismissed, _ := state(w.flagOther); dismissed {
			t.Error("another edition's flag was dismissed")
		}
	})
	t.Run("leaves the cached public results alone", func(t *testing.T) {
		w.cache.Set("hackathon:"+w.a+":results", "placing", 60e9)
		if err := dismiss(w.a, w.flag1, true); err != nil {
			t.Fatal(err)
		}
		if ok := held(w.cache, "hackathon:"+w.a+":results"); !ok {
			t.Error("public results were evicted")
		}
	})
}

func TestSetPrizeEligibility(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	admin := w.organiser("admin_user")
	set := func(h, entry string, eligible bool) (bool, error) {
		res, err := admin.SetPrizeEligibility(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetPrizeEligibilityRequest{HackathonId: h, EntryId: entry, Eligible: eligible}))
		if err != nil {
			return false, err
		}
		return res.Msg.Changed, nil
	}
	pulled := func(entry string) bool {
		return one[bool](w.rig, `SELECT prize_ineligible_at IS NOT NULL FROM judging_entry WHERE id = $1`, entry)
	}
	resultsKey := func(h string) string { return "hackathon:" + h + ":results" }

	t.Run("pulls a project from prizes and clears the cached results at once", func(t *testing.T) {
		w.cache.Set(resultsKey(w.a), "placing", 60e9)
		w.cache.Set(resultsKey(w.b), "last year", 60e9)
		if changed, err := set(w.a, w.entry1, false); err != nil || !changed {
			t.Fatalf("changed = %v, err = %v", changed, err)
		}
		if by := one[string](w.rig, `SELECT prize_ineligible_by_id FROM judging_entry WHERE id = $1`, w.entry1); !pulled(w.entry1) || by != "admin_user" {
			t.Errorf("pulled = %v by %q", pulled(w.entry1), by)
		}
		if ok := held(w.cache, resultsKey(w.a)); ok {
			t.Error("this edition's results were not evicted")
		}
		if ok := held(w.cache, resultsKey(w.b)); !ok {
			t.Error("another edition's results were evicted")
		}
		a := w.audits("judging.setPrizeEligibility")
		if len(a) != 1 || a[0].resourceID != w.entry1 || a[0].severity != "warn" || a[0].metadata["eligible"] != false || a[0].metadata["hackathonId"] != w.a {
			t.Errorf("audit = %+v", a)
		}
	})
	t.Run("does not move the pull date when asked to pull again", func(t *testing.T) {
		before := one[string](w.rig, `SELECT prize_ineligible_at::text FROM judging_entry WHERE id = $1`, w.entry1)
		if changed, err := set(w.a, w.entry1, false); err != nil || changed {
			t.Fatalf("changed = %v, err = %v; want false", changed, err)
		}
		if after := one[string](w.rig, `SELECT prize_ineligible_at::text FROM judging_entry WHERE id = $1`, w.entry1); after != before {
			t.Errorf("pull date moved from %s to %s", before, after)
		}
	})
	t.Run("puts a project back in the running and clears the cached results", func(t *testing.T) {
		w.cache.Set(resultsKey(w.a), "placing", 60e9)
		if changed, err := set(w.a, w.entry1, true); err != nil || !changed {
			t.Fatalf("changed = %v, err = %v", changed, err)
		}
		if by := one[string](w.rig, `SELECT coalesce(prize_ineligible_by_id, '') FROM judging_entry WHERE id = $1`, w.entry1); pulled(w.entry1) || by != "" {
			t.Errorf("pulled = %v by %q", pulled(w.entry1), by)
		}
		if ok := held(w.cache, resultsKey(w.a)); ok {
			t.Error("results were not evicted")
		}
	})
	t.Run("does nothing when the project is already in that state", func(t *testing.T) {
		w.cache.Set(resultsKey(w.a), "placing", 60e9)
		audits := len(w.audits("judging.setPrizeEligibility"))
		if changed, err := set(w.a, w.entry1, true); err != nil || changed {
			t.Fatalf("changed = %v, err = %v; want false", changed, err)
		}
		if ok := held(w.cache, resultsKey(w.a)); !ok {
			t.Error("results were evicted for nothing")
		}
		if got := len(w.audits("judging.setPrizeEligibility")); got != audits {
			t.Errorf("audit rows went from %d to %d", audits, got)
		}
	})
	t.Run("refuses a project of another hackathon, one that does not exist, and an edition that does not", func(t *testing.T) {
		w.cache.Set(resultsKey(w.a), "placing", 60e9)
		_, err := set(w.a, w.other, false)
		refused(t, "other edition", err, connect.CodeNotFound, "That project is gone. Refresh the list.")
		_, err = set(w.a, uuidOf(404), false)
		refused(t, "no such project", err, connect.CodeNotFound, "That project is gone. Refresh the list.")
		_, err = set(uuidOf(404), w.entry1, false)
		refused(t, "no such edition", err, connect.CodeNotFound, "That hackathon does not exist. Pick an edition from the judging page and try again.")
		if pulled(w.other) {
			t.Error("another edition's project was pulled")
		}
		if ok := held(w.cache, resultsKey(w.a)); !ok {
			t.Error("a refused call evicted the results")
		}
	})
}

func TestWhoMayUseThem(t *testing.T) {
	t.Parallel()
	w := newFlagWorld(t)
	reads := func(c queryv1connect.JudgingAdminServiceClient) []func() error {
		return []func() error{
			func() error {
				_, err := c.ListEntries(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListEntriesRequest{HackathonId: w.a}))
				return err
			},
			func() error {
				_, err := c.Overview(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceOverviewRequest{HackathonId: w.a}))
				return err
			},
		}
	}
	writes := func(c queryv1connect.JudgingAdminServiceClient) []func() error {
		return []func() error{
			func() error {
				_, err := c.DismissCheckInFlag(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceDismissCheckInFlagRequest{HackathonId: w.a, FlagId: w.flag1, Dismissed: true}))
				return err
			},
			func() error {
				_, err := c.SetPrizeEligibility(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceSetPrizeEligibilityRequest{HackathonId: w.a, EntryId: w.entry1, Eligible: false}))
				return err
			},
		}
	}
	untouched := func() {
		t.Helper()
		if n := w.count(`SELECT count(*) FROM hackathon_check_in_flag WHERE dismissed_at IS NOT NULL`); n != 0 {
			t.Errorf("%d flags were dismissed", n)
		}
		if n := w.count(`SELECT count(*) FROM judging_entry WHERE prize_ineligible_at IS NOT NULL`); n != 0 {
			t.Errorf("%d projects were pulled from prizes", n)
		}
	}
	all := func(c queryv1connect.JudgingAdminServiceClient) []func() error {
		return append(reads(c), writes(c)...)
	}

	t.Run("refuses someone who is not an admin, reads and writes alike", func(t *testing.T) {
		rpctest.User(t, w.pool, "hacker_user")
		for _, run := range all(w.as("hacker_user")) {
			if got := code(run()); got != connect.CodePermissionDenied {
				t.Errorf("code = %v, want permission_denied", got)
			}
		}
		untouched()
	})
	t.Run("refuses a volunteer, who only staffs the scanner", func(t *testing.T) {
		for _, run := range all(w.staff("vol_user", "volunteer")) {
			if got := code(run()); got != connect.CodePermissionDenied {
				t.Errorf("code = %v, want permission_denied", got)
			}
		}
		untouched()
	})
	t.Run("refuses someone who is not signed in", func(t *testing.T) {
		for _, run := range all(w.as("")) {
			if got := code(run()); got != connect.CodeUnauthenticated {
				t.Errorf("code = %v, want unauthenticated", got)
			}
		}
		untouched()
	})
	t.Run("lets a bug tester read but not write", func(t *testing.T) {
		tester := w.staff("qa_user", "bug_tester")
		for _, run := range reads(tester) {
			if err := run(); err != nil {
				t.Errorf("read: %v", err)
			}
		}
		for _, run := range writes(tester) {
			if got := code(run()); got != connect.CodePermissionDenied {
				t.Errorf("write code = %v, want permission_denied", got)
			}
		}
		untouched()
		if rows := w.audits("judging.dismissCheckInFlag"); len(rows) != 0 {
			t.Errorf("audit rows = %v", rows)
		}
	})
}
