package seed

import (
	"slices"
	"time"
)

// hackathon writes the edition with its teams, registrations, projects and
// judging setup. An edition of that name that this seed did not write, the
// TypeScript seed's for one, is left alone, as it was then.
func (s seeder) hackathon(steps int) {
	if s.err != nil {
		return
	}
	hid := id("hackathon")
	var existing string
	s.err = s.tx.QueryRow(s.ctx, `INSERT INTO hackathon (id, name, description, location, start_date, end_date, registration_deadline,
			hacking_start_time, max_participants, status, theme, tracks, judging_active)
		VALUES ($1, $2, 'Fake edition for local testing.', 'Klaus Advanced Computing Building', $3, $4, $5, $3, 300, 'in_progress',
			'Data for good', $6, true)
		ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name RETURNING id`,
		hid, edition, s.now.Add(-day), s.now.Add(day), s.now.Add(-7*day), []string{"Healthcare", "Sports", "Finance"}).Scan(&existing)
	if s.err != nil || existing != hid {
		return
	}

	s.exec(`INSERT INTO judging_config (hackathon_id, state, opened_at) VALUES ($1, 'open', $2) ON CONFLICT DO NOTHING`, hid, s.now)
	general, healthcare, building := id("challenge", "General"), id("challenge", "Healthcare"), id("building", "Klaus")
	s.exec(`INSERT INTO judging_challenge (id, hackathon_id, label, is_general, display_order) VALUES ($1, $2, 'General', true, 0) ON CONFLICT DO NOTHING`, general, hid)
	s.exec(`INSERT INTO judging_challenge (id, hackathon_id, label, display_order) VALUES ($1, $2, 'Healthcare', 1) ON CONFLICT DO NOTHING`, healthcare, hid)
	s.exec(`INSERT INTO judging_building (id, hackathon_id, name) VALUES ($1, $2, 'Klaus') ON CONFLICT DO NOTHING`, building, hid)
	for order, r := range []struct{ challenge, name string }{{general, "1447"}, {healthcare, "2443"}} {
		s.exec(`INSERT INTO judging_room (id, hackathon_id, challenge_id, building_id, name, display_order) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
			id("room", r.name), hid, r.challenge, building, r.name, order)
	}
	for order, r := range []struct {
		kind, label string
		required    bool
	}{
		{"rating", "Technical depth", true},
		{"rating", "Impact", true},
		{"response", "Feedback for the team", false},
	} {
		s.exec(`INSERT INTO judging_rubric_item (id, hackathon_id, kind, label, display_order, required) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
			id("rubric", r.label), hid, r.kind, r.label, order, r.required)
	}
	for _, j := range []struct{ userID, name string }{{adminID, "Ada Admin"}, {"seed-judge", "Dr. Elena Park"}} {
		s.exec(`INSERT INTO judging_judge (id, hackathon_id, kind, user_id, display_name) VALUES ($1, $2, 'member', $3, $4) ON CONFLICT DO NOTHING`,
			id("judging-judge", j.userID), hid, j.userID, j.name)
	}
	// Desk access needs an approved roster row too; the admin gets in as staff.
	s.exec(`INSERT INTO judge (id, hackathon_id, user_id, name, email, is_active) VALUES ($1, $2, 'seed-judge', 'Dr. Elena Park', $3, true) ON CONFLICT DO NOTHING`,
		id("judge"), hid, emailFor("seed-judge"))

	squads := slices.Clone(baseSquads)
	for step := 1; step <= steps; step++ {
		squads = append(squads, bulkSquads(step)...)
	}
	for _, sq := range squads {
		s.squad(hid, general, sq)
	}
	for _, h := range soloHackers {
		s.participant(hid, "", h)
	}

	// An approved volunteer who the registration desk has already checked in.
	s.exec(`INSERT INTO hackathon_volunteer_application (id, user_id, hackathon_id, status, mode, answers, reviewed_by_id, reviewed_at, checked_in_at, checked_in_by_id)
		VALUES ($1, 'seed-volunteer', $2, 'approved', 'in_person', $3::jsonb, $4, $5, $5, $4) ON CONFLICT DO NOTHING`,
		id("volunteer"), hid,
		`{"mode":"in_person","affiliation":"gt_student","acknowledged":true,"phone":"404-555-0100","availability":["fri_checkin","sat_morning"],"roles":["check_in"],"shirtSize":"M","dietary":[]}`,
		adminID, s.now)
}

func (s seeder) participant(hid, teamID string, h hacker) {
	first, last := splitName(h.name)
	var checkedIn *time.Time
	if h.status == "checked_in" {
		checkedIn = &s.now
	}
	s.exec(`INSERT INTO hackathon_participant (id, hackathon_id, user_id, registration_status, team_id, first_name, last_name, school, major,
			level_of_study, agree_to_code_of_conduct, checked_in_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, 'Georgia Tech', 'Data Science', 'Junior', true, $8) ON CONFLICT DO NOTHING`,
		id("participant", h.id), hid, h.id, h.status, nullable(teamID), first, last, checkedIn)
}

// squad writes a team and its registrations, the project it submitted and the
// judging entry that project was promoted to.
func (s seeder) squad(hid, general string, sq squad) {
	teamID, projectID, entryID := id("team", sq.team), id("project", sq.team), id("entry", sq.team)
	captain := sq.hackers[0]
	s.exec(`INSERT INTO hackathon_team (id, hackathon_id, name, captain_id) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, teamID, hid, sq.team, captain.id)
	for _, h := range sq.hackers {
		s.participant(hid, teamID, h)
	}
	s.exec(`INSERT INTO hackathon_project (id, hackathon_id, team_id, submitted_by_id, name, description, technologies, tracks, status, submitted_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'submitted', $9) ON CONFLICT DO NOTHING`,
		projectID, hid, teamID, id("participant", captain.id), sq.project, sq.blurb, []string{"Python", "PyTorch"}, sq.tracks, s.now)

	s.exec(`INSERT INTO judging_entry (id, hackathon_id, source, source_project_id, title, description, demo_links, technologies, universities,
			prize_categories, participant_count, submitted_at)
		VALUES ($1, $2, 'portal', $3, $4, 'Promoted from a portal submission.', $5, $6, $7, $8, $9, $10) ON CONFLICT DO NOTHING`,
		entryID, hid, projectID, sq.project, []string{}, []string{"Python"}, []string{"Georgia Tech"}, sq.prizes, len(sq.hackers), s.now)
	s.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id, is_opt_in) VALUES ($1, $2, $3, false) ON CONFLICT DO NOTHING`, entryID, general, hid)
	for _, label := range sq.prizes {
		s.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, entryID, id("challenge", label), hid)
	}
	for order, h := range sq.hackers {
		s.exec(`INSERT INTO judging_entry_member (id, entry_id, hackathon_id, name, email, display_order, user_id, claimed_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT DO NOTHING`,
			id("entry-member", h.id), entryID, hid, h.name, emailFor(h.id), order, h.id, s.now)
	}
}
