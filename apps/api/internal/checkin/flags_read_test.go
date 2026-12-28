// ports: packages/api/src/services/check-in-flags.test.ts (reading flags)
package checkin_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

func (k *kit) team(hackathon, captain string) string {
	return queryOne[string](k, `INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, $2, $3) RETURNING id`, hackathon, fmt.Sprintf("Team %d", counter.Add(1)), captain)
}

func (k *kit) onTeam(participantID, teamID string) {
	k.exec(`UPDATE hackathon_participant SET team_id = $2 WHERE id = $1`, participantID, teamID)
}

// portalEntry is the judging entry a team's project was promoted to, or a solo
// project's when the team is empty.
func (k *kit) portalEntry(hackathon, teamID, submittedBy string) string {
	project := queryOne[string](k, `INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description) VALUES ($1, NULLIF($2, '')::uuid, NULLIF($3, '')::uuid, 'Project', 'About') RETURNING id`, hackathon, teamID, submittedBy)
	return queryOne[string](k, `INSERT INTO judging_entry (hackathon_id, source, source_project_id, title, demo_links, technologies, universities, prize_categories) VALUES ($1, 'portal', $2, 'Portal', '{}', '{}', '{}', '{}') RETURNING id`, hackathon, project)
}

func (k *kit) devpostEntry(hackathon string) string {
	return queryOne[string](k, `INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories) VALUES ($1, 'devpost', 'Devpost', '{}', '{}', '{}', '{}') RETURNING id`, hackathon)
}

func (k *kit) member(hackathon, entry string, userID *string) {
	k.exec(`INSERT INTO judging_entry_member (hackathon_id, entry_id, name, email, user_id) VALUES ($1, $2, 'Member', 'member@example.test', $3)`, hackathon, entry, userID)
}

// flag is a flag row with everything given.
func (k *kit) flag(hackathon, participant string, event, conflict *string, lastAttempt time.Time, dismissed *time.Time) string {
	return queryOne[string](k, `INSERT INTO hackathon_check_in_flag (hackathon_id, participant_id, event_id, conflict_event_id, rule, method, attempts, created_at, last_attempt_at, dismissed_at)
		VALUES ($1, $2, $3, $4, 'overlap', 'code', 1, $5, $5, $6) RETURNING id`, hackathon, participant, event, conflict, lastAttempt, dismissed)
}

func sameFlag(a, b checkin.FlagView) bool {
	return a.CreatedAt.Equal(b.CreatedAt) && a.LastAttemptAt.Equal(b.LastAttemptAt) &&
		a.ID == b.ID && a.ParticipantName == b.ParticipantName && a.Rule == b.Rule && a.EventName == b.EventName &&
		a.ConflictEventName == b.ConflictEventName && a.Method == b.Method && a.Attempts == b.Attempts && a.Dismissed == b.Dismissed
}

func TestFlagsForEntries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// onTeam is a floor whose hacker is on a team with a portal entry.
	onTeam := func(t *testing.T) (f *floor, entry string) {
		f = newFloor(t)
		team := f.team(f.hackathon, f.userID)
		f.onTeam(f.participant, team)
		return f, f.portalEntry(f.hackathon, team, f.participant)
	}

	t.Run("asks nothing for an empty list of entries", func(t *testing.T) {
		f := newFloor(t)
		counted, trips := testdb.CountQueries(ctx)
		got, err := checkin.FlagsForEntries(counted, f.pool, f.hackathon, []string{})
		if err != nil || len(got) != 0 || trips() != 0 {
			t.Errorf("got %v, %v after %d trips", got, err, trips())
		}
	})
	t.Run("stops after one read when the edition has no flags", func(t *testing.T) {
		f := newFloor(t)
		counted, trips := testdb.CountQueries(ctx)
		got, err := checkin.FlagsForEntries(counted, f.pool, f.hackathon, []string{"00000000-0000-4000-8000-0000000000ff"})
		if err != nil || len(got) != 0 || trips() != 1 {
			t.Errorf("got %v, %v after %d trips", got, err, trips())
		}
	})
	t.Run("describes each flag with names for organisers", func(t *testing.T) {
		f, entry := onTeam(t)
		id := f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil)
		f.exec(`UPDATE hackathon_check_in_flag SET rule = 'too_soon', method = 'scan', attempts = 3 WHERE id = $1`, id)

		got, err := checkin.FlagsForEntries(ctx, f.pool, f.hackathon, []string{entry})
		if err != nil {
			t.Fatal(err)
		}
		want := checkin.FlagView{ID: id, ParticipantName: "Ada Lovelace", Rule: "too_soon", EventName: "Full Sail Fireside", ConflictEventName: "BNY Workshop", Method: "scan", Attempts: 3, CreatedAt: at, LastAttemptAt: at}
		flags := got[entry]
		if len(flags) != 1 || !sameFlag(*flags[0], want) {
			t.Errorf("got %+v, want %+v", flags, want)
		}
	})
	t.Run("still lists a flag whose event was deleted, under a stand-in name", func(t *testing.T) {
		for name, tc := range map[string]struct {
			deleteFirst, deleteSecond bool
			event, conflict           string
		}{
			"the event tried":       {false, true, "A deleted event", "BNY Workshop"},
			"the conflicting event": {true, false, "Full Sail Fireside", "A deleted event"},
			"both":                  {true, true, "A deleted event", "A deleted event"},
		} {
			t.Run(name, func(t *testing.T) {
				f, entry := onTeam(t)
				f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil)
				if tc.deleteFirst {
					f.exec(`DELETE FROM hackathon_event WHERE id = $1`, f.first)
				}
				if tc.deleteSecond {
					f.exec(`DELETE FROM hackathon_event WHERE id = $1`, f.second)
				}
				got, err := checkin.FlagsForEntries(ctx, f.pool, f.hackathon, []string{entry})
				if err != nil || len(got[entry]) != 1 {
					t.Fatalf("got %+v, %v", got, err)
				}
				if flag := got[entry][0]; flag.EventName != tc.event || flag.ConflictEventName != tc.conflict || flag.Dismissed {
					t.Errorf("got %+v", flag)
				}
			})
		}
	})
	t.Run("falls back to the account name, then the email, when the registration has none", func(t *testing.T) {
		f := newFloor(t)
		entry := f.devpostEntry(f.hackathon)
		for _, c := range []struct{ tag, accountName, want string }{{"named", "ada l", "ada l"}, {"anon", "", ""}} {
			userID := f.userNamed(c.tag, c.accountName)
			participant := f.registered(f.hackathon, userID, "", "")
			f.member(f.hackathon, entry, &userID)
			f.flag(f.hackathon, participant, &f.second, &f.first, at, nil)
			if c.want == "" {
				c.want = queryOne[string](f.kit, `SELECT email FROM "user" WHERE id = $1`, userID)
			}
			_ = c
		}
		got, err := checkin.FlagsForEntries(ctx, f.pool, f.hackathon, []string{entry})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, flag := range got[entry] {
			names = append(names, flag.ParticipantName)
		}
		slices.Sort(names)
		if len(names) != 2 || names[0] != "ada l" || names[1][:5] != "ck-an" {
			t.Errorf("got %v", names)
		}
	})
	t.Run("lists open flags before cleared ones, newest attempt first", func(t *testing.T) {
		f := newFloor(t)
		entry := f.devpostEntry(f.hackathon)
		minute := func(m int) time.Time { return time.Date(2027, 2, 6, 18, m, 0, 0, time.UTC) }
		ids := map[string]string{}
		for _, c := range []struct {
			tag       string
			last      time.Time
			dismissed *time.Time
		}{{"old-open", minute(1), nil}, {"cleared", minute(30), new(minute(40))}, {"new-open", minute(20), nil}} {
			userID := f.user(c.tag)
			participant := f.registered(f.hackathon, userID, "Ada", c.tag)
			f.member(f.hackathon, entry, &userID)
			ids[f.flag(f.hackathon, participant, &f.second, &f.first, c.last, c.dismissed)] = c.tag
		}
		got, err := checkin.FlagsForEntries(ctx, f.pool, f.hackathon, []string{entry})
		if err != nil {
			t.Fatal(err)
		}
		var order []string
		for _, flag := range got[entry] {
			order = append(order, fmt.Sprintf("%s %t", ids[flag.ID], flag.Dismissed))
		}
		if want := []string{"new-open false", "old-open false", "cleared true"}; !slices.Equal(order, want) {
			t.Errorf("got %v, want %v", order, want)
		}
	})
	t.Run("keeps to the entries asked for, and to every entry when asked for all", func(t *testing.T) {
		f, e1 := onTeam(t)
		e2 := f.devpostEntry(f.hackathon)
		f.member(f.hackathon, e2, &f.userID)
		f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil)

		some, err := checkin.FlagsForEntries(ctx, f.pool, f.hackathon, []string{e2, "00000000-0000-4000-8000-0000000000ff"})
		if err != nil || !slices.Equal(slices.Collect(maps.Keys(some)), []string{e2}) {
			t.Errorf("got %v, %v", slices.Collect(maps.Keys(some)), err)
		}
		all, err := checkin.FlagsForEntries(ctx, f.pool, f.hackathon, []string{e1, e2})
		if err != nil || !slices.Equal(slices.Sorted(maps.Keys(all)), slices.Sorted(slices.Values([]string{e1, e2}))) {
			t.Fatalf("got %v, %v", slices.Sorted(maps.Keys(all)), err)
		}
		// One flag, one description, wherever it shows.
		if all[e1][0] != all[e2][0] {
			t.Error("the flag is described twice")
		}
	})
	t.Run("leaves out a flag whose hacker is on no entry", func(t *testing.T) {
		f := newFloor(t)
		f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil)
		if got, err := checkin.FlagsForEntries(ctx, f.pool, f.hackathon, []string{f.devpostEntry(f.hackathon)}); err != nil || len(got) != 0 {
			t.Errorf("got %v, %v", got, err)
		}
	})
	t.Run("reads in two round trips however many flags there are", func(t *testing.T) {
		f := newFloor(t)
		for i := range 40 {
			userID := f.user(fmt.Sprintf("many%d", i))
			participant := f.registered(f.hackathon, userID, "Ada", fmt.Sprintf("L%d", i))
			f.onTeam(participant, f.team(f.hackathon, userID))
			f.flag(f.hackathon, participant, &f.second, &f.first, at, nil)
		}
		counted, trips := testdb.CountQueries(ctx)
		if _, err := checkin.FlagsForEntries(counted, f.pool, f.hackathon, []string{"00000000-0000-4000-8000-0000000000ff"}); err != nil {
			t.Fatal(err)
		}
		if trips() != 2 {
			t.Errorf("%d round trips", trips())
		}
	})
	t.Run("looks for live entries of this edition only", func(t *testing.T) {
		f, live := onTeam(t)
		devLive := f.devpostEntry(f.hackathon)
		f.member(f.hackathon, devLive, &f.userID)
		f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil)

		// Each of these hackers is flagged, and reaches an entry that must not show: a
		// deleted Devpost entry, another edition's, and a deleted portal entry.
		flagged := func(tag string) (userID, participant string) {
			userID = f.user(tag)
			participant = f.registered(f.hackathon, userID, "Bo", tag)
			f.flag(f.hackathon, participant, &f.second, &f.first, at, nil)
			return userID, participant
		}
		devDeleted := f.devpostEntry(f.hackathon)
		deletedUser, _ := flagged("deleted")
		f.member(f.hackathon, devDeleted, &deletedUser)
		f.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, devDeleted)

		elsewhereUser, _ := flagged("elsewhere")
		elsewhere := f.devpostEntry(f.other)
		f.member(f.other, elsewhere, &elsewhereUser)

		teamUser, teamParticipant := flagged("team")
		team2 := f.team(f.hackathon, teamUser)
		f.onTeam(teamParticipant, team2)
		portalDeleted := f.portalEntry(f.hackathon, team2, teamParticipant)
		f.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, portalDeleted)

		got, err := checkin.FlagsForEntries(ctx, f.pool, f.hackathon, []string{live, devLive, devDeleted, elsewhere, portalDeleted})
		if want := slices.Sorted(slices.Values([]string{live, devLive})); err != nil || !slices.Equal(slices.Sorted(maps.Keys(got)), want) {
			t.Errorf("got %v, %v, want %v", slices.Sorted(maps.Keys(got)), err, want)
		}
	})
}

func TestFlaggedEntryIDs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("asks nothing for an empty list of entries", func(t *testing.T) {
		f := newFloor(t)
		counted, trips := testdb.CountQueries(ctx)
		got, err := checkin.FlaggedEntryIDs(counted, f.pool, f.hackathon, nil)
		if err != nil || len(got) != 0 || trips() != 0 {
			t.Errorf("got %v, %v after %d trips", got, err, trips())
		}
	})
	t.Run("returns only the asked-for entries that carry an open flag, and never who or why", func(t *testing.T) {
		f := newFloor(t)
		team := f.team(f.hackathon, f.userID)
		f.onTeam(f.participant, team)
		e1 := f.portalEntry(f.hackathon, team, f.participant)
		notAsked := f.devpostEntry(f.hackathon)
		f.member(f.hackathon, notAsked, &f.userID)
		f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil)
		got, err := checkin.FlaggedEntryIDs(ctx, f.pool, f.hackathon, []string{e1, "00000000-0000-4000-8000-0000000000ff"})
		if err != nil || !maps.Equal(got, map[string]bool{e1: true}) {
			t.Errorf("got %v, %v (%s was not asked for)", got, err, notAsked)
		}
	})
	t.Run("reads open flags of this edition only", func(t *testing.T) {
		f := newFloor(t)
		entry := f.devpostEntry(f.hackathon)
		f.member(f.hackathon, entry, &f.userID)
		flag := f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil)
		f.exec(`UPDATE hackathon_check_in_flag SET dismissed_at = now() WHERE id = $1`, flag)
		if got, err := checkin.FlaggedEntryIDs(ctx, f.pool, f.hackathon, []string{entry}); err != nil || len(got) != 0 {
			t.Errorf("a cleared flag counted: %v, %v", got, err)
		}
		f.exec(`UPDATE hackathon_check_in_flag SET dismissed_at = NULL WHERE id = $1`, flag)
		if got, err := checkin.FlaggedEntryIDs(ctx, f.pool, f.other, []string{entry}); err != nil || len(got) != 0 {
			t.Errorf("another edition counted: %v, %v", got, err)
		}
		if got, err := checkin.FlaggedEntryIDs(ctx, f.pool, f.hackathon, []string{entry}); err != nil || len(got) != 1 {
			t.Errorf("got %v, %v", got, err)
		}
	})
}

func TestOpenFlagCount(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("is zero without reading entries when nothing is open", func(t *testing.T) {
		f := newFloor(t)
		counted, trips := testdb.CountQueries(ctx)
		got, err := checkin.OpenFlagCount(counted, f.pool, f.hackathon)
		if err != nil || got != 0 || trips() != 1 {
			t.Errorf("got %d, %v after %d trips", got, err, trips())
		}
	})
	t.Run("counts each open flag that sits on an entry once, and skips the rest", func(t *testing.T) {
		f := newFloor(t)
		team := f.team(f.hackathon, f.userID)
		f.onTeam(f.participant, team)
		f.portalEntry(f.hackathon, team, f.participant)
		second := f.devpostEntry(f.hackathon)
		f.member(f.hackathon, second, &f.userID)
		f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil) // on two entries, counts once

		viaAccount := f.user("via")
		p2 := f.registered(f.hackathon, viaAccount, "Bo", "Via")
		f.member(f.hackathon, f.devpostEntry(f.hackathon), &viaAccount)
		f.flag(f.hackathon, p2, &f.second, &f.first, at, nil)

		p3 := f.registered(f.hackathon, f.user("nobody"), "Cy", "Nobody")
		f.flag(f.hackathon, p3, &f.second, &f.first, at, nil) // on nobody's entry
		if got, err := checkin.OpenFlagCount(ctx, f.pool, f.hackathon); err != nil || got != 2 {
			t.Errorf("got %d, %v", got, err)
		}
	})
	t.Run("reads open flags of this edition only", func(t *testing.T) {
		f := newFloor(t)
		entry := f.devpostEntry(f.hackathon)
		f.member(f.hackathon, entry, &f.userID)
		flag := f.flag(f.hackathon, f.participant, &f.second, &f.first, at, nil)
		if got, _ := checkin.OpenFlagCount(ctx, f.pool, f.other); got != 0 {
			t.Errorf("another edition: %d", got)
		}
		f.exec(`UPDATE hackathon_check_in_flag SET dismissed_at = now() WHERE id = $1`, flag)
		if got, _ := checkin.OpenFlagCount(ctx, f.pool, f.hackathon); got != 0 {
			t.Errorf("a cleared flag: %d", got)
		}
	})
}
