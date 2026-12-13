// ports: packages/api/src/.internal-tests/staff-check-in.db.test.ts (finding staff to check in by name)
package checkin_test

import (
	"slices"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/points"
)

func TestSearchStaff(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	ctx := t.Context()
	const word = "findxyz"

	judge, _ := k.judge(k.hackathon, "judge", "Ada "+word, "", true)
	k.exec(`UPDATE judge SET email = 'ada.private@example.test' WHERE id = $1`, judge)
	k.judge(k.hackathon, "suspended", "Sam "+word, "", false)
	elsewhere, _ := k.judge(k.other, "elsewhere", "Eve "+word, "", true)
	volunteer, _ := k.application(k.hackathon, "volunteer", "User "+word+"-volunteer", "approved")
	k.application(k.hackathon, "pending", "User "+word+"-pending", "pending")
	crew := k.holder("crew", "volunteer")
	k.seen(k.applicationOf(k.hackathon, crew, "approved"), crew)

	search := func(hackathon, query string, includeVolunteers bool) []checkin.StaffMatch {
		t.Helper()
		got, err := checkin.SearchStaff(ctx, k.pool, hackathon, query, includeVolunteers, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	t.Run("lists approved judges and volunteers with a name, a kind and whether they are in, and nothing else", func(t *testing.T) {
		got := search(k.hackathon, word, true)
		want := []checkin.StaffMatch{
			{ID: judge, Kind: "judge", Name: "Ada " + word},
			{ID: volunteer, Kind: "volunteer", Name: "User " + word + "-volunteer"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})
	t.Run("leaves out a suspended judge, a pending volunteer and another edition", func(t *testing.T) {
		for _, m := range search(k.hackathon, word, true) {
			if m.Name == "Sam "+word || m.Name == "User "+word+"-pending" || m.Name == "Eve "+word {
				t.Errorf("listed %q", m.Name)
			}
		}
		got := search(k.other, word, true)
		if want := []checkin.StaffMatch{{ID: elsewhere, Kind: "judge", Name: "Eve " + word}}; !slices.Equal(got, want) {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("offers a caller who may not check volunteers in the judges only", func(t *testing.T) {
		got := search(k.hackathon, word, false)
		if len(got) != 1 || got[0].Kind != "judge" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("matches names, not email addresses, and treats a % as itself", func(t *testing.T) {
		for _, q := range []string{"private@example", "example.test", "%%", "", "   "} {
			if got := search(k.hackathon, q, true); len(got) != 0 {
				t.Errorf("%q found %+v", q, got)
			}
		}
	})
	t.Run("shows who has been checked in by a scan", func(t *testing.T) {
		admin := k.holder("admin", "admin")
		if _, err := k.desk.CheckInJudge(ctx, k.hackathon, judge, checkin.Actor{ID: crew, Role: "volunteer"}, points.MethodScan); err != nil {
			t.Fatal(err)
		}
		if _, err := k.desk.CheckInVolunteer(ctx, k.hackathon, volunteer, admin, points.MethodScan); err != nil {
			t.Fatal(err)
		}
		var in []bool
		for _, m := range search(k.hackathon, word, true) {
			in = append(in, m.CheckedIn)
		}
		if !slices.Equal(in, []bool{true, true}) {
			t.Errorf("got %v", in)
		}
	})
	t.Run("falls back to a stand-in when there is no name to show", func(t *testing.T) {
		k := newKit(t)
		// The search is by name, so a stand-in shows for a roster row whose own name
		// is blank and whose account matches.
		j, _ := k.judge(k.hackathon, "anon", "", "Zed Account", true)
		got, err := checkin.SearchStaff(ctx, k.pool, k.hackathon, "zed", false, time.Now())
		if err != nil || len(got) != 1 || got[0].ID != j || got[0].Name != "Zed Account" {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}

func TestSearchStaffRoleHolders(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	ctx := t.Context()
	word := "staffxyz"
	holder := k.userNamed("find", "Zed "+word)
	k.exec(`INSERT INTO admin (user_id, role) VALUES ($1, 'volunteer')`, holder)
	crew, crewUser := k.application(k.hackathon, "crew", "Crew "+word, "approved")
	k.exec(`INSERT INTO admin (user_id, role) VALUES ($1, 'volunteer')`, crewUser)
	k.seen(crew, crewUser)
	admin := k.holder("admin", "admin")

	search := func(includeVolunteers bool) []checkin.StaffMatch {
		t.Helper()
		got, err := checkin.SearchStaff(ctx, k.pool, k.hackathon, word, includeVolunteers, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	t.Run("offers a volunteer-role holder with no application by name, to a caller who may check volunteers in", func(t *testing.T) {
		got := search(true)
		want := []checkin.StaffMatch{
			{ID: crew, Kind: "volunteer", Name: "Crew " + word, CheckedIn: true},
			{ID: holder, Kind: "staff", Name: "Zed " + word, Application: "none"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("got %+v, want %+v", got, want)
		}
		if got := search(false); len(got) != 0 {
			t.Errorf("a caller who may not check volunteers in was offered %+v", got)
		}
	})
	t.Run("says where an unapproved application stands", func(t *testing.T) {
		for _, status := range []string{"pending", "declined", "withdrawn"} {
			userID := k.userNamed(status, status+" "+word)
			k.exec(`INSERT INTO admin (user_id, role) VALUES ($1, 'volunteer')`, userID)
			k.applicationOf(k.hackathon, userID, status)
			var found *checkin.StaffMatch
			for _, m := range search(true) {
				if m.ID == userID {
					found = &m
				}
			}
			if found == nil || found.Kind != "staff" || found.Application != status {
				t.Errorf("%s: got %+v", status, found)
			}
		}
	})
	t.Run("leaves out a switched-off role and a lapsed one", func(t *testing.T) {
		off := k.userNamed("off", "Off "+word)
		k.exec(`INSERT INTO admin (user_id, role, is_active) VALUES ($1, 'volunteer', false)`, off)
		lapsed := k.userNamed("lapsed", "Lapsed "+word)
		k.exec(`INSERT INTO admin (user_id, role, expires_at) VALUES ($1, 'volunteer', now() - interval '1 minute')`, lapsed)
		upcoming := k.userNamed("upcoming", "Upcoming "+word)
		k.exec(`INSERT INTO admin (user_id, role, expires_at) VALUES ($1, 'volunteer', now() + interval '1 day')`, upcoming)
		var ids []string
		for _, m := range search(true) {
			ids = append(ids, m.ID)
		}
		if slices.Contains(ids, off) || slices.Contains(ids, lapsed) || !slices.Contains(ids, upcoming) {
			t.Errorf("got %v", ids)
		}
	})
	t.Run("is checked in by name, and then listed as an ordinary approved volunteer", func(t *testing.T) {
		if _, _, err := k.desk.CheckInVolunteerByUser(ctx, k.hackathon, holder, admin); err != nil {
			t.Fatal(err)
		}
		var found *checkin.StaffMatch
		for _, m := range search(true) {
			if m.Name == "Zed "+word {
				found = &m
			}
		}
		if found == nil || found.Kind != "volunteer" || !found.CheckedIn {
			t.Errorf("got %+v", found)
		}
	})
}
