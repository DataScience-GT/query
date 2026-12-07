// ports: packages/api/src/.internal-tests/schedule-judges.test.ts (a full event: 63 tables, 4 sponsors, 60 table judges)
package judgingschedule_test

import (
	"testing"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
)

func TestAFullEventLeavesOutEnoughTablesThatEveryPresentationHasAJudgeAndSavesTheSameSchedule(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	hack := r.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ('Hacklytics full', $1, $2) RETURNING id`, at("08:00"), at("20:00"))
	challenge := func(label string, general bool) string {
		return r.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, is_general, is_group) VALUES ($1, $2, 'scheduled', $3, false) RETURNING id`, hack, label, general)
	}
	general := challenge("General", true)
	var sponsors []string
	for _, label := range []string{"Sponsor 1", "Sponsor 2", "Sponsor 3", "Sponsor 4"} {
		sponsors = append(sponsors, challenge(label, false))
	}
	eng := r.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, 'ENG') RETURNING id`, hack)
	r.exec(`INSERT INTO judging_room (hackathon_id, challenge_id, building_id, name, kind) SELECT $1, $2, $3, 'Table ' || n, 'table' FROM generate_series(1, 63) n`, hack, general, eng)
	for i, sponsor := range sponsors {
		r.exec(`INSERT INTO judging_room (hackathon_id, challenge_id, building_id, name, kind) VALUES ($1, $2, $3, $4, 'table'), ($1, $2, $3, $5, 'table')`,
			hack, sponsor, eng, "Sponsor "+string(rune('1'+i))+" A", "Sponsor "+string(rune('1'+i))+" B")
	}
	// 300 projects; the first 120 also present for a sponsor: 420 in all.
	r.exec(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories)
		SELECT $1, 'devpost', 'Project ' || n, '{}', '{}', '{}', '{}' FROM generate_series(0, 299) n`, hack)
	r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) SELECT id, $2, $1 FROM judging_entry WHERE hackathon_id = $1`, hack, general)
	r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id)
		SELECT id, ($2::uuid[])[n % 4 + 1], $1 FROM (SELECT id, substring(title from 9)::int AS n FROM judging_entry WHERE hackathon_id = $1) e WHERE n < 120`, hack, sponsors)
	r.exec(`INSERT INTO judging_judge (hackathon_id, kind, display_name) SELECT $1, 'member', 'Judge ' || n FROM generate_series(0, 59) n`, hack)

	window := timing("16:00", "19:00")
	preview := mustCall(t, r.as(r.admin).Preview, &queryv1.JudgingScheduleServicePreviewRequest{HackathonId: hack, Timing: window})
	if !preview.Ok {
		t.Fatalf("the event fits the window: %v", preview.Diagnostics)
	}
	for _, a := range preview.Advice {
		if a.Kind == "judges" {
			t.Errorf("advice asks for more judges: %v", a)
		}
	}
	if preview.RoomsLeftOut <= 0 {
		t.Errorf("rooms left out = %d", preview.RoomsLeftOut)
	}
	if preview.Presentations != 420 {
		t.Errorf("presentations = %d", preview.Presentations)
	}

	saved := mustCall(t, r.as(r.admin).Save, &queryv1.JudgingScheduleServiceSaveRequest{HackathonId: hack, Timing: window, CandidateKey: preview.GetCandidateKey()})
	if saved.Appointments != 420 || saved.Judged != 420 {
		t.Errorf("saved = %v", saved)
	}
}
