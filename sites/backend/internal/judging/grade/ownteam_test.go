// ports: packages/api/src/.internal-tests/judging-own-team.db.test.ts
package grade_test

import (
	"testing"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/grade"
)

// The rule that a judge never grades a project they are on the team of, against real
// entry members.
func TestLoadEntryInChallenge(t *testing.T) {
	w := newWorld(t)
	for _, id := range []string{"by-user", "by-email", "by-roster", "by-case", "outsider", "by-portal", "by-submit"} {
		w.user(id)
	}
	challenge := dbq.JudgingChallenge{ID: w.challenge("General", "unscheduled", true, nil), Label: "General", IsGeneral: true, Mode: "unscheduled"}
	entry := w.entry("Tidewater", challenge.ID)

	// Linked to an account.
	w.exec(`INSERT INTO judging_entry_member (entry_id, hackathon_id, name, email, user_id) VALUES ($1, $2, 'Linked', 'linked@example.test', 'by-user')`, entry, w.hack)
	// Devpost listed them by email, and nobody has claimed the row.
	w.exec(`INSERT INTO judging_entry_member (entry_id, hackathon_id, name, email) VALUES ($1, $2, 'By email', 'by-email@example.test')`, entry, w.hack)
	// Listed under the address on their judge application, not their sign-in one.
	w.exec(`INSERT INTO judging_entry_member (entry_id, hackathon_id, name, email) VALUES ($1, $2, 'By roster', 'Roster.Address@Example.test')`, entry, w.hack)
	w.exec(`INSERT INTO judge (user_id, hackathon_id, email, is_active) VALUES ('by-roster', $1, 'roster.address@example.test', true)`, w.hack)
	// Same address as the account, typed with capitals.
	w.exec(`INSERT INTO judging_entry_member (entry_id, hackathon_id, name, email) VALUES ($1, $2, 'By case', 'BY-CASE@EXAMPLE.TEST')`, entry, w.hack)

	asMember := func(user string) *judging.Principal {
		return &judging.Principal{Kind: judging.KindMember, HackathonID: w.hack, UserID: user, JudgeID: user, DisplayName: user}
	}
	asGuest := func(accounts ...string) *judging.Principal {
		return &judging.Principal{Kind: judging.KindGuest, HackathonID: w.hack, RoomChallengeID: challenge.ID, JudgeID: "guest", DisplayName: "Guest", Admitted: true, AccountIDs: accounts}
	}
	load := func(entryID string, judge *judging.Principal) (grade.Entry, error) {
		return grade.LoadEntryInChallenge(t.Context(), w.pool, grade.EntryInput{HackathonID: w.hack, EntryID: entryID, Challenge: challenge, Judge: judge})
	}
	onTheTeam := func(t *testing.T, judge *judging.Principal) {
		t.Helper()
		_, err := load(entry, judge)
		refusal(t, err, connect.CodePermissionDenied, "You are on this project's team, so you can't grade it.")
	}
	free := func(t *testing.T, judge *judging.Principal) {
		t.Helper()
		got, err := load(entry, judge)
		if err != nil || got.ID != entry || got.Title != "Tidewater" {
			t.Errorf("got %+v, %v", got, err)
		}
	}

	t.Run("refuses a judge whose account is linked to the entry", func(t *testing.T) { onTheTeam(t, asMember("by-user")) })
	t.Run("refuses a judge listed by email on an unclaimed entry", func(t *testing.T) { onTheTeam(t, asMember("by-email")) })
	t.Run("refuses a judge listed under the email on their judge application", func(t *testing.T) { onTheTeam(t, asMember("by-roster")) })
	t.Run("compares emails without regard to case", func(t *testing.T) { onTheTeam(t, asMember("by-case")) })
	t.Run("still lets a judge grade a project they are not on", func(t *testing.T) { free(t, asMember("outsider")) })

	t.Run("a guest judge", func(t *testing.T) {
		t.Run("is refused when the account that scanned the code is linked to the entry", func(t *testing.T) { onTheTeam(t, asGuest("by-user")) })
		t.Run("is refused when an account they are signed in as is listed by email", func(t *testing.T) { onTheTeam(t, asGuest("outsider", "by-email")) })
		t.Run("can grade a project none of their accounts is on", func(t *testing.T) {
			free(t, asGuest("outsider"))
			free(t, asGuest())
		})
	})

	t.Run("refuses a judge on the portal team that submitted the entry", func(t *testing.T) {
		team := w.id(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'Tide', 'by-portal') RETURNING id`, w.hack)
		w.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, team_id) VALUES ($1, 'by-portal', $2)`, w.hack, team)
		submitter := w.id(`INSERT INTO hackathon_participant (hackathon_id, user_id) VALUES ($1, 'by-submit') RETURNING id`, w.hack)
		project := w.id(`INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description) VALUES ($1, $2, $3, 'Tidewater', '') RETURNING id`, w.hack, team, submitter)
		portal := w.entry("Portal", challenge.ID)
		w.exec(`UPDATE judging_entry SET source_project_id = $1 WHERE id = $2`, project, portal)

		for _, user := range []string{"by-portal", "by-submit"} {
			_, err := load(portal, asMember(user))
			refusal(t, err, connect.CodePermissionDenied, "")
		}
		if _, err := load(portal, asMember("outsider")); err != nil {
			t.Errorf("an outsider was refused: %v", err)
		}
	})

	t.Run("is not found when the project is not judged in the challenge, or was withdrawn", func(t *testing.T) {
		other := dbq.JudgingChallenge{ID: w.challenge("Sponsor", "scheduled", false, nil), Label: "Sponsor"}
		_, err := grade.LoadEntryInChallenge(t.Context(), w.pool, grade.EntryInput{HackathonID: w.hack, EntryID: entry, Challenge: other})
		refusal(t, err, connect.CodeNotFound, "That project is not judged in Sponsor. It may have been withdrawn; go back to the project list.")

		withdrawn := w.entry("Withdrawn", challenge.ID)
		w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, withdrawn)
		_, err = load(withdrawn, nil)
		refusal(t, err, connect.CodeNotFound, "That project is not judged in General. It may have been withdrawn; go back to the project list.")
	})

	t.Run("reads the project without its source project id", func(t *testing.T) {
		got, err := load(entry, nil)
		if err != nil || got.ParticipantCount != 1 || got.DemoLinks == nil {
			t.Errorf("got %+v, %v", got, err)
		}
	})
}
