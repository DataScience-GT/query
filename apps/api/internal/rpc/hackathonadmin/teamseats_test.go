package hackathonadmin_test

import (
	"fmt"
	"testing"
	"time"
)

// team makes a team of approved people, the first the captain, who registered on
// the given days of March 2030. It returns the team and the participant ids.
func (r *rig) team(h, tag string, days ...int) (team string, participants []string) {
	r.t.Helper()
	for i, day := range days {
		u := r.user(fmt.Sprintf("%s%d", tag, i))
		if i == 0 {
			team = one[string](r, `INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, $2, $3) RETURNING id`, h, tag, u)
		}
		participants = append(participants, one[string](r, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, team_id, registered_at) VALUES ($1, $2, 'approved', $3, $4) RETURNING id`,
			h, u, team, time.Date(2030, 3, day, 12, 0, 0, 0, time.UTC)))
	}
	return team, participants
}

// seated is how many of the participants are still on a team.
func (r *rig) seated(participants ...string) int {
	return one[int](r, `SELECT count(team_id)::int FROM hackathon_participant WHERE id = ANY($1::uuid[])`, participants)
}

// captain is the participant who captains the team.
func (r *rig) captain(team string) string {
	return one[string](r, `SELECT p.id FROM hackathon_team t JOIN hackathon_participant p ON p.user_id = t.captain_id AND p.hackathon_id = t.hackathon_id WHERE t.id = $1`, team)
}

func TestRejectingACaptainFreesTheSeatAndPassesTheCaptaincy(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("seat-admin", "admin")
	h := r.hackathon("seats")
	team, p := r.team(h, "crew", 1, 3, 2)

	call(t, r.as(admin).UpdateParticipantStatus, &updateReq{HackathonId: h, ParticipantId: p[0], Status: "rejected"})
	if r.seated(p[0]) != 0 || r.seated(p[1:]...) != 2 {
		t.Error("the wrong seats were freed")
	}
	// Whoever registered first of those left, not whoever was added first.
	if got := r.captain(team); got != p[2] {
		t.Errorf("captain %s, want %s", got, p[2])
	}
}

func TestRejectionLeavesALockedOrSubmittedTeamAlone(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("kept-admin", "admin")
	locked := r.hackathon("locked", func(e *edition) { e.start = time.Now().Add(-25 * time.Hour) })
	open := r.hackathon("open")
	lockedTeam, lp := r.team(locked, "locked", 1, 2)
	submittedTeam, sp := r.team(open, "submitted", 1, 2)
	r.exec(`INSERT INTO hackathon_project (hackathon_id, team_id, submitted_by_id, name, description, status) VALUES ($1, $2, $3, 'Entry', 'A submitted project', 'submitted')`, open, submittedTeam, sp[0])

	r.batch(t, admin, locked, "rejected", lp[0])
	r.batch(t, admin, open, "rejected", sp[0])
	if r.seated(lp...) != 2 || r.seated(sp...) != 2 || r.captain(lockedTeam) != lp[0] || r.captain(submittedTeam) != sp[0] {
		t.Error("a team that was to be left alone changed")
	}
}

func TestABatchRejectionTakesEveryoneNamedOffTheirTeam(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("pair-admin", "admin")
	h := r.hackathon("pair")
	team, p := r.team(h, "trio", 1, 2, 3)
	gone, q := r.team(h, "duo", 1, 2)

	r.batch(t, admin, h, "rejected", p[0], p[1], q[0], q[1])
	if r.seated(p[0], p[1], q[0], q[1]) != 0 || r.captain(team) != p[2] {
		t.Error("seats or captaincy wrong")
	}
	if n := one[int](r, `SELECT count(*)::int FROM hackathon_team WHERE id = $1`, gone); n != 0 {
		t.Error("an empty team was kept")
	}
}

func TestABanFreesTheSeat(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-seat-admin", "admin")
	h := r.hackathon("banned")
	team, p := r.team(h, "barred", 1, 2)

	r.ban(t, admin, "barred0@example.test", "a reason")
	if r.seated(p[0]) != 0 || r.captain(team) != p[1] {
		t.Error("the banned captain kept the seat or the team")
	}
}
