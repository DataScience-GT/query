// ports: packages/api/src/routers/judging/results.ts (compute, publish, unpublish)
package judgingresults_test

import (
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// placing is one row of judging_placement as the tests compare it.
type placing struct {
	scope, label, entry string
	place               int
	score, raw          string
	count               int
}

func (w *scoringWorld) placings() map[string]placing {
	w.t.Helper()
	rows, err := w.pool.Query(w.t.Context(), `SELECT scope, scope_label, entry_id, placement, score::text, raw_score::text, evaluation_count FROM judging_placement WHERE hackathon_id = $1`, w.h)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]placing{}
	for rows.Next() {
		var p placing
		if err := rows.Scan(&p.scope, &p.label, &p.entry, &p.place, &p.score, &p.raw, &p.count); err != nil {
			w.t.Fatal(err)
		}
		out[p.scope+"/"+p.entry] = p
	}
	return out
}

func (w *scoringWorld) compute() (*queryv1.JudgingResultsServiceComputeResponse, error) {
	w.t.Helper()
	res, err := w.as(w.organise).Compute(w.t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceComputeRequest{HackathonId: w.h}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestComputeRanksTheEditionNumberForNumberAsTheTypeScriptDid(t *testing.T) {
	w := newScoringWorld(t)
	res, err := w.compute()
	if err != nil {
		t.Fatal(err)
	}

	want := w.Expected
	if int(res.Placements) != len(want.Placements) || int(res.Scopes) != want.Scopes || int(res.Evaluations) != want.Counted {
		t.Errorf("summary = %d placements, %d scopes, %d evaluations; want %d, %d, %d", res.Placements, res.Scopes, res.Evaluations, len(want.Placements), want.Scopes, want.Counted)
	}
	if !res.ComputedAt.AsTime().Equal(clock) {
		t.Errorf("computedAt = %v, want %v", res.ComputedAt.AsTime(), clock)
	}

	got := w.placings()
	if len(got) != len(want.Placements) {
		t.Errorf("%d placings written, want %d", len(got), len(want.Placements))
	}
	for _, p := range want.Placements {
		g, ok := got[p.Scope+"/"+p.EntryID]
		if !ok {
			t.Errorf("%s in %s: not placed", p.EntryID, p.ScopeLabel)
			continue
		}
		if g.label != p.ScopeLabel || g.place != p.Placement || g.score != p.Score || g.raw != p.RawScore || g.count != p.EvaluationCount {
			t.Errorf("%s in %s: got place %d score %s raw %s of %d, want place %d score %s raw %s of %d",
				p.EntryID, p.ScopeLabel, g.place, g.score, g.raw, g.count, p.Placement, p.Score, p.RawScore, p.EvaluationCount)
		}
	}
	if n := w.count(`SELECT count(*) FROM judging_placement WHERE published_at IS NOT NULL`); n != 0 {
		t.Errorf("%d placings published by a compute", n)
	}
	if n := w.count(`SELECT count(DISTINCT computed_at) FROM judging_placement`); n != 1 {
		t.Errorf("computed_at has %d values, want the one clock", n)
	}

	// The withdrawn and the pulled-from-prizes projects rank nowhere, and a challenge
	// nobody entered has no placing.
	for _, e := range w.Entries {
		if e.Deleted || e.Ineligible {
			if n := w.count(`SELECT count(*) FROM judging_placement WHERE entry_id = $1`, e.ID); n != 0 {
				t.Errorf("%s is placed %d times", e.Title, n)
			}
		}
	}
	if n := w.count(`SELECT count(*) FROM judging_placement WHERE scope_label = 'Mentors Pick'`); n != 0 {
		t.Errorf("an empty challenge has %d placings", n)
	}

	a := w.audits("judging.results.compute")
	if len(a) != 1 || a[0].userID != w.organise || a[0].resourceID != w.h || a[0].severity != "info" {
		t.Fatalf("audit = %+v", a)
	}
	if m := a[0].metadata; m["placements"] != float64(len(want.Placements)) || m["scopes"] != float64(want.Scopes) || m["evaluations"] != float64(want.Counted) {
		t.Errorf("audit metadata = %v", m)
	}
}

func TestComputeAgainReplacesTheDraftPlacingsAndDropsWhoCannotPlaceAnyMore(t *testing.T) {
	w := newScoringWorld(t)
	if _, err := w.compute(); err != nil {
		t.Fatal(err)
	}
	first := w.Entries[0].ID
	if n := w.count(`SELECT count(*) FROM judging_placement WHERE entry_id = $1 AND scope = 'overall'`, first); n != 1 {
		t.Fatalf("the first project is placed %d times overall", n)
	}

	// An organiser pulls the first project from prizes, and the clock moves on.
	w.exec(`UPDATE judging_entry SET prize_ineligible_at = now() WHERE id = $1`, first)
	later := clock.Add(time.Hour)
	w.svc.SetClock(func() time.Time { return later })
	res, err := w.compute()
	if err != nil {
		t.Fatal(err)
	}

	if n := w.count(`SELECT count(*) FROM judging_placement WHERE entry_id = $1`, first); n != 0 {
		t.Errorf("a project pulled from prizes still has %d placings", n)
	}
	if want := len(w.Expected.Placements); int(res.Placements) >= want {
		t.Errorf("placements = %d, want fewer than %d", res.Placements, want)
	}
	if n := w.count(`SELECT count(*) FROM judging_placement`); n != int(res.Placements) {
		t.Errorf("%d rows, want the %d placings of the last compute and no more", n, res.Placements)
	}
	if n := w.count(`SELECT count(*) FROM judging_placement WHERE computed_at = $1`, later); n != int(res.Placements) {
		t.Errorf("%d rows carry the last compute's time", n)
	}
	// Judges still score it, so the evaluations still count.
	if int(res.Evaluations) != w.Expected.Counted {
		t.Errorf("evaluations = %d, want %d", res.Evaluations, w.Expected.Counted)
	}
	if a := w.audits("judging.results.compute"); len(a) != 2 {
		t.Errorf("%d audit rows, want one per compute", len(a))
	}
}

func TestComputeOfAnEditionNobodyHasScoredWritesNothingAndClearsTheOldDraft(t *testing.T) {
	r := newRig(t)
	h := r.hackathon("Hacklytics 2027")
	admin := r.organiser("organizer")
	entry := r.entry(h, "Lonely")
	r.exec(`INSERT INTO judging_placement (hackathon_id, entry_id, scope, placement) VALUES ($1, $2, 'overall', 1)`, h, entry)

	res, err := admin.Compute(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceComputeRequest{HackathonId: h}))
	if err != nil {
		t.Fatal(err)
	}
	if m := res.Msg; m.Placements != 0 || m.Scopes != 0 || m.Evaluations != 0 {
		t.Errorf("res = %v", m)
	}
	if n := r.count(`SELECT count(*) FROM judging_placement`); n != 0 {
		t.Errorf("%d placings left", n)
	}
	if n := r.count(`SELECT count(*) FROM judging_config WHERE hackathon_id = $1`, h); n != 1 {
		t.Error("the edition's judging config was not created for the lock")
	}
}

func TestComputeIsRefusedWhileResultsArePublishedAndKeepsWhatIsPublic(t *testing.T) {
	w := newScoringWorld(t)
	if _, err := w.compute(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.as(w.organise).Publish(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServicePublishRequest{HackathonId: w.h})); err != nil {
		t.Fatal(err)
	}
	key := "hackathon:" + w.h + ":results"
	w.cache.Set(key, "public list", time.Minute)
	before := w.placings()

	_, err := w.compute()
	refused(t, "compute while published", err, connect.CodeFailedPrecondition, "Results are published. Unpublish them first, then compute again and republish.")
	if after := w.placings(); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Error("a refused compute changed the placings")
	}
	if !w.holds(key) {
		t.Error("a refused compute evicted the public results")
	}
	if a := w.audits("judging.results.compute"); len(a) != 1 {
		t.Errorf("%d compute audit rows, want the one before the refusal", len(a))
	}
}

func TestComputeCountsADraftPastItsDeadlineAsAnEvaluation(t *testing.T) {
	r := newRig(t)
	h := r.hackathon("Hacklytics 2027")
	admin := r.organiser("organizer")
	general := r.challenge(h, "General", 0)
	impact := r.ratingItem(h, "Impact", 0)
	entry := r.entry(h, "Late")
	r.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id) VALUES ($1, $2, $3)`, entry, general, h)
	r.exec(`INSERT INTO judging_config (hackathon_id, state) VALUES ($1, 'open')`, h)
	rpctest.User(t, r.pool, "ada")
	judge := r.id(`INSERT INTO judging_judge (hackathon_id, kind, user_id, display_name) VALUES ($1, 'member', 'ada', 'Ada') RETURNING id`, h)
	schedule := r.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, $2, $3) RETURNING id`, h, clock.Add(-3*time.Hour), clock.Add(3*time.Hour))
	room := r.id(`INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, 'Table 1') RETURNING id`, h, general)
	deadline := clock.Add(-time.Hour)
	appointment := r.id(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $7) RETURNING id`,
		schedule, h, entry, general, room, deadline.Add(-8*time.Minute), deadline)
	r.exec(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses, deadline_at) VALUES ($1, $2, $3, $4, $5, $6::jsonb, '{}', $7)`,
		h, judge, entry, general, appointment, fmt.Sprintf(`{%q: 4}`, impact), deadline)

	res, err := admin.Compute(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceComputeRequest{HackathonId: h}))
	if err != nil {
		t.Fatal(err)
	}
	if m := res.Msg; m.Evaluations != 1 || m.Placements != 2 {
		t.Errorf("res = %v, want the draft submitted and ranked overall and in General", m)
	}
	if got := r.count(`SELECT count(*) FROM judging_placement WHERE score = 4.00 AND raw_score = 4.00 AND placement = 1`); got != 2 {
		t.Errorf("%d placings of 4.00, want 2", got)
	}
	if n := r.count(`SELECT count(*) FROM judging_evaluation WHERE auto_submitted_at IS NOT NULL`); n != 1 {
		t.Error("the draft was not submitted at its deadline")
	}

	// A deadline still inside the grace is not ranked without.
	r.exec(`INSERT INTO judging_evaluation_draft (hackathon_id, judge_id, entry_id, challenge_id, appointment_id, ratings, responses, deadline_at) VALUES ($1, $2, $3, $4, $5, '{}', '{}', $6)`,
		h, judge, entry, general, appointment, clock.Add(-5*time.Second))
	_, err = admin.Compute(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceComputeRequest{HackathonId: h}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("compute inside the grace: %v", err)
	}
}

func TestPublishMakesTheDraftsPublicEvictsTheResultsAndTellsHackersOnce(t *testing.T) {
	w := newScoringWorld(t)
	entry := w.Entries[0].ID
	w.exec(`INSERT INTO judging_entry_member (hackathon_id, entry_id, name, email) VALUES ($1, $2, 'Member', 'team@example.test')`, w.h, entry)
	admin := w.as(w.organise)
	publish := func() (*queryv1.JudgingResultsServicePublishResponse, error) {
		res, err := admin.Publish(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServicePublishRequest{HackathonId: w.h}))
		w.svc.Wait()
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	key := "hackathon:" + w.h + ":results"

	// Nothing to publish before a compute, and the refusal leaves the cache alone.
	w.cache.Set(key, "public list", time.Minute)
	_, err := publish()
	refused(t, "publish before compute", err, connect.CodeFailedPrecondition, "There is nothing to publish yet. Compute results first, once judges have submitted. Reopening a grade clears the draft placings, so compute again after one.")
	if !w.holds(key) {
		t.Error("a refused publish evicted the public results")
	}

	if _, err := w.compute(); err != nil {
		t.Fatal(err)
	}
	// A compute evicts the public list too: what it served was the last ranking.
	if w.holds(key) {
		t.Error("a compute left the public results in the cache")
	}
	w.cache.Set(key, "public list", time.Minute)
	w.cache.Set("hackathon:"+w.h+":participants", "roster", time.Minute)

	res, err := publish()
	if err != nil {
		t.Fatal(err)
	}
	want := len(w.Expected.Placements)
	if int(res.Published) != want || !res.PublishedAt.AsTime().Equal(clock) {
		t.Errorf("res = %v, want %d published at %v", res, want, clock)
	}
	if n := w.count(`SELECT count(*) FROM judging_placement WHERE published_at = $1`, clock); n != want {
		t.Errorf("%d placings are public, want %d", n, want)
	}
	if w.holds(key) {
		t.Error("the public results were not evicted")
	}
	if !w.holds("hackathon:" + w.h + ":participants") {
		t.Error("a publish evicted the roster")
	}
	a := w.audits("judging.results.publish")
	if len(a) != 1 || a[0].severity != "warn" || a[0].resourceID != w.h || a[0].userID != w.organise || a[0].metadata["placements"] != float64(want) {
		t.Errorf("audit = %+v", a)
	}
	sent := w.outbox.Sent()
	if len(sent) != 1 || sent[0].To != "team@example.test" || sent[0].Subject != "Hacklytics 2027 results are live" {
		t.Errorf("mail = %+v", sent)
	}

	// Publishing again has nothing left to publish, and says so without a notice.
	again, err := publish()
	if err != nil || again.Published != 0 {
		t.Fatalf("second publish = %v, %v", again, err)
	}
	// Unpublishing and publishing a correction does not tell hackers a second time.
	if _, err := admin.Unpublish(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceUnpublishRequest{HackathonId: w.h})); err != nil {
		t.Fatal(err)
	}
	if again, err = publish(); err != nil || int(again.Published) != want {
		t.Fatalf("republish = %v, %v", again, err)
	}
	if n := len(w.outbox.Sent()); n != 1 {
		t.Errorf("%d notices in all, want the first publish's only", n)
	}
	if a := w.audits("judging.results.publish"); len(a) != 3 || a[1].metadata["placements"] != float64(0) {
		t.Errorf("audit = %+v", a)
	}
}

func TestUnpublishTakesEveryPlacingBackToADraftAndEvictsTheResults(t *testing.T) {
	w := newScoringWorld(t)
	admin := w.as(w.organise)
	key := "hackathon:" + w.h + ":results"
	unpublish := func() int32 {
		t.Helper()
		res, err := admin.Unpublish(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceUnpublishRequest{HackathonId: w.h}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Unpublished
	}

	// Nothing public yet: it succeeds with zero, and still evicts, as the tRPC one did.
	w.cache.Set(key, "public list", time.Minute)
	if n := unpublish(); n != 0 {
		t.Errorf("unpublished = %d with nothing public", n)
	}
	if w.holds(key) {
		t.Error("the public results were not evicted")
	}

	if _, err := w.compute(); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Publish(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServicePublishRequest{HackathonId: w.h})); err != nil {
		t.Fatal(err)
	}
	if n := int(unpublish()); n != len(w.Expected.Placements) {
		t.Errorf("unpublished = %d, want %d", n, len(w.Expected.Placements))
	}
	if n := w.count(`SELECT count(*) FROM judging_placement WHERE published_at IS NOT NULL`); n != 0 {
		t.Errorf("%d placings are still public", n)
	}
	if n := w.count(`SELECT count(*) FROM judging_placement`); n != len(w.Expected.Placements) {
		t.Errorf("%d placings left, want the drafts kept", n)
	}
	if a := w.audits("judging.results.unpublish"); len(a) != 2 || a[1].severity != "warn" || a[1].metadata["placements"] != float64(len(w.Expected.Placements)) {
		t.Errorf("audit = %+v", a)
	}
	// Drafts again, so a compute is allowed.
	if _, err := w.compute(); err != nil {
		t.Errorf("compute after unpublish: %v", err)
	}
}

func TestComputePublishAndUnpublishNeedTheEditionToExist(t *testing.T) {
	r := newRig(t)
	admin := r.organiser("organizer")
	missing := uuidOf(404)
	const message = "That hackathon does not exist. Pick an edition from the judging page and try again."
	for _, c := range calls()[:3] {
		refused(t, c.name, c.run(t.Context(), admin, missing), connect.CodeNotFound, message)
	}
	if n := r.count(`SELECT count(*) FROM audit_logs WHERE action LIKE 'judging.results.%'`); n != 0 {
		t.Errorf("%d audit rows for refused calls", n)
	}
}
