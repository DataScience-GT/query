// ports: packages/api/src/.internal-tests/derived-counts.db.test.ts (the helpers; the router cases belong to the services that own those routers)
package membership_test

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/membership"
)

// counted holds an event with 3 check-ins and one capped at 2 with 2, a hackathon
// with 2 approved, 1 checked in, 1 pending and 1 rejected participant (3 seats),
// and a team of three beside an empty one.
type counted struct {
	pool                                      *pgxpool.Pool
	event, capped, hackathon, team, emptyTeam string
	users                                     []string
}

func newCounted(t *testing.T) *counted {
	t.Helper()
	pool, _ := newDB(t)
	c := &counted{pool: pool}
	for _, id := range []string{"u0", "u1", "u2", "u3", "u4", "u5"} {
		user(t, pool, id, id+"@example.test")
		c.users = append(c.users, id)
	}
	insert := func(sql string, args ...any) string {
		var id string
		if err := pool.QueryRow(t.Context(), sql+" RETURNING id", args...).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	c.event = insert(`INSERT INTO event (title, event_date, qr_code, created_by_id) VALUES ('event', $1, 'qr-1', 'u0')`, now)
	c.capped = insert(`INSERT INTO event (title, event_date, qr_code, created_by_id, max_check_ins) VALUES ('capped', $1, 'qr-2', 'u0', 2)`, now)
	for _, u := range c.users[:3] {
		exec(t, pool, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, $2)`, c.event, u)
	}
	for _, u := range c.users[:2] {
		exec(t, pool, `INSERT INTO event_check_in (event_id, user_id) VALUES ($1, $2)`, c.capped, u)
	}
	c.hackathon = hackathon(t, pool, "counted", "open", now.Add(day), now.Add(2*day))
	c.team = insert(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'team', 'u0')`, c.hackathon)
	c.emptyTeam = insert(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'empty', 'u5')`, c.hackathon)
	for i, status := range []string{"approved", "approved", "checked_in", "pending", "rejected"} {
		// Three of the five are on the team.
		var team *string
		if i < 3 {
			team = &c.team
		}
		exec(t, pool, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, team_id) VALUES ($1, $2, $3, $4)`, c.hackathon, c.users[i], status, team)
	}
	return c
}

func TestCountsGroupPerParent(t *testing.T) {
	t.Parallel()
	c := newCounted(t)

	checkIns, err := membership.CheckInCounts(t.Context(), c.pool, []string{c.event, c.capped})
	if err != nil || checkIns[c.event] != 3 || checkIns[c.capped] != 2 {
		t.Errorf("check-ins = %v, %v", checkIns, err)
	}

	// An empty team has no entry, so a lookup reads 0 beside the team of three.
	members, err := membership.TeamMemberCounts(t.Context(), c.pool, []string{c.team, c.emptyTeam})
	if _, listed := members[c.emptyTeam]; err != nil || members[c.team] != 3 || listed || members[c.emptyTeam] != 0 {
		t.Errorf("team members = %v, %v", members, err)
	}

	// Only approved and checked_in participants hold a seat.
	seats, err := membership.SeatedCounts(t.Context(), c.pool, []string{c.hackathon})
	if err != nil || seats[c.hackathon] != 3 {
		t.Errorf("seats = %v, %v", seats, err)
	}

	// The teams one user sits on, without naming them first.
	mine, err := membership.TeamMemberCountsForUser(t.Context(), c.pool, c.users[0])
	if err != nil || len(mine) != 1 || mine[c.team] != 3 {
		t.Errorf("teams of u0 = %v, %v", mine, err)
	}
	if none, err := membership.TeamMemberCountsForUser(t.Context(), c.pool, c.users[3]); err != nil || len(none) != 0 {
		t.Errorf("teams of a user on none = %v, %v", none, err)
	}
}

func TestCountsDoNotQueryForAnEmptyIDList(t *testing.T) {
	t.Parallel()
	// A nil database would panic on the first query.
	for name, count := range map[string]func() (map[string]int32, error){
		"check-ins": func() (map[string]int32, error) { return membership.CheckInCounts(t.Context(), nil, nil) },
		"teams":     func() (map[string]int32, error) { return membership.TeamMemberCounts(t.Context(), nil, []string{}) },
		"seats":     func() (map[string]int32, error) { return membership.SeatedCounts(t.Context(), nil, nil) },
	} {
		if got, err := count(); err != nil || len(got) != 0 {
			t.Errorf("%s = %v, %v", name, got, err)
		}
	}
}

// A deleted user's rows leave every count with nothing to maintain. The delete
// cascades their check-in and participant rows, which is the drift that motivated
// deriving these numbers.
func TestCountsFollowTheRowsWhenAUserIsDeleted(t *testing.T) {
	t.Parallel()
	c := newCounted(t)
	exec(t, c.pool, `DELETE FROM "user" WHERE id = 'u2'`)

	checkIns, _ := membership.CheckInCounts(t.Context(), c.pool, []string{c.event})
	members, _ := membership.TeamMemberCounts(t.Context(), c.pool, []string{c.team})
	seats, _ := membership.SeatedCounts(t.Context(), c.pool, []string{c.hackathon})
	if checkIns[c.event] != 2 || members[c.team] != 2 || seats[c.hackathon] != 2 {
		t.Errorf("check-ins %v, members %v, seats %v", checkIns, members, seats)
	}
}
