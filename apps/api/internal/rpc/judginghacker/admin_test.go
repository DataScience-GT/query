// ports: packages/api/src/routers/judging/hacker.ts (claimOverview, claimLink, sendClaimEmails)
package judginghacker_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
)

func (r *rig) overview(search *string) (*queryv1.JudgingHackerServiceClaimOverviewResponse, error) {
	res, err := r.as("owen").ClaimOverview(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceClaimOverviewRequest{HackathonId: r.hack, Search: search}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) link(member string) (*queryv1.JudgingHackerServiceClaimLinkResponse, error) {
	res, err := r.as("owen").ClaimLink(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceClaimLinkRequest{HackathonId: r.hack, MemberId: member}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) send(cursor, member *string) (*queryv1.JudgingHackerServiceSendClaimEmailsResponse, error) {
	res, err := r.as("owen").SendClaimEmails(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceSendClaimEmailsRequest{HackathonId: r.hack, Cursor: cursor, MemberId: member}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// organised is a rig with an admin called owen.
func organised(t *testing.T) *rig {
	t.Helper()
	r := newRig(t)
	r.staff("owen", "admin")
	return r
}

func TestClaimOverview(t *testing.T) {
	t.Parallel()
	r := organised(t)
	r.hacker("ada")
	tide := r.entry("Tide Pool", 3)
	ada := r.member(tide, "Ada", "ada@devpost.test", ptr("ada"))
	r.exec(`UPDATE judging_entry_member SET claimed_at = now() WHERE id = $1`, ada)
	grace := r.member(tide, "Grace", "Grace@Devpost.test", nil)
	r.exec(`UPDATE judging_entry_member SET display_order = 1 WHERE id = $1`, grace)
	r.claimLink(grace, token(1), time.Hour)
	r.exec(`UPDATE judging_claim_link SET sent_at = now() WHERE member_id = $1`, grace)
	lin := r.member(tide, "Lin", "lin@devpost.test", nil)
	r.exec(`UPDATE judging_entry_member SET display_order = 2, invited_by_id = 'ada' WHERE id = $1`, lin)
	reef := r.entry("Reef", 5)
	r.member(reef, "Zed", "zed@devpost.test", nil)
	pulled := r.entry("Pulled", 1)
	r.member(pulled, "Gone", "gone@devpost.test", nil)
	r.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, pulled)

	t.Run("counts claims and what is left to send, and lists each team", func(t *testing.T) {
		got, err := r.overview(nil)
		if err != nil {
			t.Fatal(err)
		}
		s := got.Summary
		if s.Projects != 2 || s.Members != 4 || s.Claimed != 1 || s.Unclaimed != 3 || s.Emailed != 1 || s.Unsent != 1 || s.TeamsTooLarge != 1 {
			t.Errorf("summary: %v", s)
		}
		if got.ClaimsStartedAt != nil || got.LinksExpireAt == nil || !got.LinksExpireAt.AsTime().After(time.Now()) {
			t.Errorf("claims not started, links end with the event: %v %v", got.ClaimsStartedAt, got.LinksExpireAt)
		}
		if len(got.Entries) != 2 || got.Entries[0].Title != "Reef" || got.Entries[1].Title != "Tide Pool" || !got.Entries[0].TeamTooLarge || got.Entries[0].TeamSize != 5 || got.Entries[1].TeamSize != 3 || got.Entries[1].Source != "devpost" {
			t.Fatalf("entries by title: %v", got.Entries)
		}
		members := got.Entries[1].Members
		if len(members) != 3 || members[0].MemberId != ada || !members[0].Claimed || members[0].ClaimedAt == nil || members[0].ClaimedBy.GetEmail() != "ada@gatech.edu" || members[0].ClaimedBy.GetName() != "Name of ada" {
			t.Errorf("who claimed: %v", members)
		}
		if members[1].MemberId != grace || members[1].Email != "Grace@Devpost.test" || members[1].EmailedAt == nil || members[1].LinkUsedAt != nil || members[1].Claimed || !members[2].AddedByTeammate || members[2].EmailedAt != nil {
			t.Errorf("who was emailed: %v", members)
		}
	})

	t.Run("filters by project, name or email, and a blank search is none", func(t *testing.T) {
		for search, want := range map[string][]string{
			" REEF ":        {"Reef"},
			"grace@devpost": {"Tide Pool"},
			"zed":           {"Reef"},
			"nobody":        nil,
			"   ":           {"Reef", "Tide Pool"},
		} {
			got, err := r.overview(&search)
			if err != nil {
				t.Fatal(err)
			}
			var titles []string
			for _, e := range got.Entries {
				titles = append(titles, e.Title)
			}
			if !slices.Equal(titles, want) || got.Summary.Projects != 2 {
				t.Errorf("%q: got %v, want %v (the summary counts every project)", search, titles, want)
			}
		}
		_, err := r.overview(ptr(strings.Repeat("a", 201)))
		refusedWith(t, "search", err, connect.CodeInvalidArgument)
	})

	t.Run("says when claims started", func(t *testing.T) {
		r.config("claims_started_at = now()")
		if got, _ := r.overview(nil); got.ClaimsStartedAt == nil {
			t.Error("claims started")
		}
	})
}

func TestClaimLink(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (r *rig, entry, place string) {
		t.Helper()
		r = organised(t)
		entry = r.entry("Tide Pool", 2)
		place = r.member(entry, "Grace", "grace@devpost.test", nil)
		r.cacheOverview()
		return r, entry, place
	}

	t.Run("issues the place's link, the same one on a second ask, and audits it", func(t *testing.T) {
		r, entry, place := setup(t)
		got, err := r.link(place)
		if err != nil {
			t.Fatal(err)
		}
		stored := r.id(`SELECT token FROM judging_claim_link WHERE member_id = $1 AND hackathon_id = $2 AND expires_at = (SELECT end_date FROM hackathon WHERE id = $2)`, place, r.hack)
		if got.Url != origin+judging.ClaimLinkPath(r.hack, stored) || !got.ExpiresAt.AsTime().After(time.Now()) {
			t.Errorf("got %v, stored token %s", got, stored)
		}
		if again, err := r.link(place); err != nil || again.Url != got.Url {
			t.Errorf("the same link on a second ask: %v, %v", again, err)
		}
		audits := r.audits("judging.hacker.claimLink")
		if len(audits) != 2 || audits[0].userID != "owen" || audits[0].resourceID != place || audits[0].severity != "info" ||
			audits[0].metadata["hackathonId"] != r.hack || audits[0].metadata["entryId"] != entry {
			t.Errorf("audit: %v", audits)
		}
		if strings.Contains(fmt.Sprint(audits[0].metadata), stored) || r.overviewCached() {
			t.Error("the token stays out of the audit, and the cache is swept")
		}
		if len(r.outbox.Sent()) != 0 {
			t.Error("a copied link sends no mail")
		}
	})

	t.Run("refuses a place that is gone, taken, or on a team too big, and leaves no trace", func(t *testing.T) {
		r, entry, place := setup(t)
		_, err := r.link("6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b")
		refused(t, "unknown", err, connect.CodeNotFound, "That team member is not on a project in judging any more.")

		r.exec(`UPDATE judging_entry SET participant_count = 5 WHERE id = $1`, entry)
		_, err = r.link(place)
		refused(t, "too big", err, connect.CodeFailedPrecondition, "Tide Pool lists 5 people. Cut the team to four before sending claim links.")
		r.exec(`UPDATE judging_entry SET participant_count = 2 WHERE id = $1`, entry)

		r.hacker("ada")
		r.exec(`UPDATE judging_entry_member SET user_id = 'ada' WHERE id = $1`, place)
		_, err = r.link(place)
		refused(t, "claimed", err, connect.CodeAlreadyExists, "Grace has already claimed their place, so there is no link to send.")

		r.exec(`UPDATE judging_entry_member SET user_id = NULL WHERE id = $1`, place)
		r.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, entry)
		_, err = r.link(place)
		refused(t, "pulled", err, connect.CodeNotFound, "That team member is not on a project in judging any more.")

		if r.count(`SELECT count(*)::int FROM judging_claim_link`) != 0 || len(r.audits("judging.hacker.claimLink")) != 0 || !r.overviewCached() {
			t.Error("a refused call left a link, an audit row or swept the cache")
		}
	})

	t.Run("refuses once the event has ended", func(t *testing.T) {
		r, _, place := setup(t)
		r.exec(`UPDATE hackathon SET start_date = now() - interval '2 days', end_date = now() - interval '1 second' WHERE id = $1`, r.hack)
		_, err := r.link(place)
		refused(t, "ended", err, connect.CodeFailedPrecondition, "The event has ended, so claim links no longer work. Move the event's end date first if judging is still running.")
	})
}

// sendAll pages through every call a send takes, and totals what they report.
func (r *rig) sendAll() (sent int32, failed []string, skipped []*queryv1.JudgingHackerServiceSkipped) {
	r.t.Helper()
	var cursor *string
	for range 10 {
		got, err := r.send(cursor, nil)
		if err != nil {
			r.t.Fatal(err)
		}
		sent, failed, skipped = sent+got.Sent, append(failed, got.Failed...), append(skipped, got.Skipped...)
		if cursor = got.NextCursor; cursor == nil {
			return sent, failed, skipped
		}
	}
	r.t.Fatal("the send never ended")
	return
}

func TestSendClaimEmails(t *testing.T) {
	t.Parallel()
	// seven unclaimed places on two teams, and a claimed one that is never mailed.
	setup := func(t *testing.T) (r *rig, places []string) {
		t.Helper()
		r = organised(t)
		r.hacker("ada")
		tide, reef := r.entry("Tide Pool", 4), r.entry("Reef", 3)
		for _, name := range []string{"a", "b", "c", "d"} {
			places = append(places, r.member(tide, name, name+"@devpost.test", nil))
		}
		for _, name := range []string{"e", "f", "g"} {
			places = append(places, r.member(reef, name, name+"@devpost.test", nil))
		}
		r.member(reef, "Ada", "ada@devpost.test", ptr("ada"))
		r.exec(`UPDATE judging_entry SET participant_count = 4 WHERE id = $1`, reef)
		r.cacheOverview()
		return r, places
	}
	byID := func(r *rig) []string {
		return r.strings(`SELECT id FROM judging_entry_member WHERE user_id IS NULL ORDER BY id`)
	}
	sentAt := func(r *rig) int {
		return r.count(`SELECT count(*)::int FROM judging_claim_link WHERE sent_at IS NOT NULL`)
	}

	t.Run("mails five a call and pages on with the cursor, each with its own link", func(t *testing.T) {
		r, _ := setup(t)
		order := byID(r)
		first, err := r.send(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if first.Sent != 5 || len(first.Failed) != 0 || len(first.Skipped) != 0 || first.Limited || first.NextCursor == nil || *first.NextCursor != order[4] {
			t.Fatalf("first call: %v", first)
		}
		if r.count(`SELECT count(*)::int FROM judging_config WHERE hackathon_id = $1 AND claims_started_at IS NOT NULL`, r.hack) != 1 || r.overviewCached() {
			t.Error("the first send starts claims and sweeps the cache")
		}
		second, err := r.send(first.NextCursor, nil)
		if err != nil || second.Sent != 2 || second.NextCursor != nil {
			t.Fatalf("second call: %v, %v", second, err)
		}

		sent := r.outbox.Sent()
		if len(sent) != 7 || sentAt(r) != 7 {
			t.Fatalf("seven mails, seven stamps: %d, %d", len(sent), sentAt(r))
		}
		tokens := map[string]bool{}
		for _, e := range sent {
			member := r.id(`SELECT id FROM judging_entry_member WHERE email = $1`, e.To)
			stored := r.id(`SELECT token FROM judging_claim_link WHERE member_id = $1 AND expires_at = (SELECT end_date FROM hackathon WHERE id = $2)`, member, r.hack)
			if e.CTAURL != origin+judging.ClaimLinkPath(r.hack, stored) || !strings.HasPrefix(e.Subject, "Claim your place on ") || !strings.HasSuffix(e.To, "@devpost.test") || e.To == "ada@devpost.test" {
				t.Errorf("mail to %s: %+v", e.To, e)
			}
			tokens[stored] = true
		}
		if len(tokens) != 7 {
			t.Errorf("a link each: %d distinct", len(tokens))
		}

		third, err := r.send(nil, nil)
		if err != nil || third.Sent != 0 || third.NextCursor != nil || len(r.outbox.Sent()) != 7 {
			t.Errorf("nobody is left to mail: %v, %v", third, err)
		}
		audits := r.audits("judging.hacker.sendClaimEmails")
		if len(audits) != 3 || audits[0].userID != "owen" || audits[0].resourceID != r.hack || audits[0].severity != "warn" ||
			audits[0].metadata["sent"] != float64(5) || audits[0].metadata["failed"] != float64(0) || audits[0].metadata["limited"] != false || audits[0].metadata["memberId"] != nil {
			t.Errorf("audit: %v", audits)
		}
	})

	t.Run("skips a team over four and says why, and carries on with the rest", func(t *testing.T) {
		r, places := setup(t)
		r.exec(`UPDATE judging_entry SET participant_count = 6 WHERE title = 'Tide Pool'`)
		sent, failed, skipped := r.sendAll()
		if sent != 3 || len(failed) != 0 || len(skipped) != 4 || skipped[0].Reason != "Tide Pool lists 6 people. Cut the team to four before sending claim links." || !slices.Contains(places, skipped[0].MemberId) {
			t.Errorf("sent %d, failed %v, skipped %v", sent, failed, skipped)
		}
		if sentAt(r) != 3 {
			t.Errorf("only the others are stamped: %d", sentAt(r))
		}
	})

	t.Run("resends to one person even after they were mailed, and says why when it cannot", func(t *testing.T) {
		r, places := setup(t)
		for range 2 {
			got, err := r.send(nil, &places[0])
			if err != nil || got.Sent != 1 || got.NextCursor != nil {
				t.Fatalf("a send to one person: %v, %v", got, err)
			}
		}
		sent := r.outbox.Sent()
		if len(sent) != 2 || sent[0].To != "a@devpost.test" || sent[1].CTAURL != sent[0].CTAURL || sentAt(r) != 1 {
			t.Errorf("mailed twice, the same live link: %+v", sent)
		}
		before := len(sent)

		r.exec(`UPDATE judging_entry SET participant_count = 6 WHERE title = 'Tide Pool'`)
		_, err := r.send(nil, &places[0])
		refused(t, "too big", err, connect.CodeFailedPrecondition, "Tide Pool lists 6 people. Cut the team to four before sending claim links.")
		r.hacker("grace")
		r.exec(`UPDATE judging_entry_member SET user_id = 'grace' WHERE id = $1`, places[4])
		_, err = r.send(nil, &places[4])
		refused(t, "claimed", err, connect.CodeAlreadyExists, "e has already claimed their place, so there is no link to send.")
		if len(r.outbox.Sent()) != before {
			t.Error("a refused resend mailed someone")
		}
	})

	t.Run("lists an address the provider rejects, and leaves it unstamped for the next send", func(t *testing.T) {
		r, _ := setup(t)
		r.outbox.Fail = func(e mail.Email) error {
			if e.To == "b@devpost.test" {
				return errors.New("550 no such mailbox")
			}
			return nil
		}
		sent, failed, _ := r.sendAll()
		if sent != 6 || !slices.Equal(failed, []string{"b@devpost.test"}) {
			t.Fatalf("sent %d, failed %v", sent, failed)
		}
		if r.count(`SELECT count(*)::int FROM judging_claim_link l JOIN judging_entry_member m ON m.id = l.member_id WHERE m.email = 'b@devpost.test' AND l.sent_at IS NULL`) != 1 || sentAt(r) != 6 {
			t.Error("the rejected address is not stamped")
		}
		r.outbox.Fail = nil
		again, err := r.send(nil, nil)
		if err != nil || again.Sent != 1 || r.outbox.Sent()[6].To != "b@devpost.test" {
			t.Errorf("the next send mails the rejected one: %v, %v", again, err)
		}
	})

	t.Run("stops when the mail account is out of quota, and starts over from the top next time", func(t *testing.T) {
		r, _ := setup(t)
		r.outbox.Fail = func(mail.Email) error { return errors.New("550 5.4.5 Daily user sending quota exceeded") }
		got, err := r.send(nil, nil)
		if err != nil || got.Sent != 0 || !got.Limited || len(got.Failed) != 0 || got.NextCursor != nil {
			t.Fatalf("got %v, %v", got, err)
		}
		if sentAt(r) != 0 || len(r.outbox.Sent()) != 0 {
			t.Error("nobody is stamped")
		}
		audits := r.audits("judging.hacker.sendClaimEmails")
		if len(audits) != 1 || audits[0].metadata["limited"] != true {
			t.Errorf("audit: %v", audits)
		}
		r.outbox.Fail = nil
		again, err := r.send(nil, nil)
		if err != nil || again.Sent != 5 {
			t.Errorf("the people it never reached are first in line: %v, %v", again, err)
		}
	})

	t.Run("refuses once the event has ended, and mails nobody", func(t *testing.T) {
		r, _ := setup(t)
		r.exec(`UPDATE hackathon SET start_date = now() - interval '2 days', end_date = now() - interval '1 second' WHERE id = $1`, r.hack)
		_, err := r.send(nil, nil)
		refused(t, "ended", err, connect.CodeFailedPrecondition, "The event has ended, so claim links no longer work. Move the event's end date first if judging is still running.")
		if len(r.outbox.Sent()) != 0 || !r.overviewCached() {
			t.Error("a refused call mailed or swept")
		}
	})

	t.Run("refuses a cursor or member that is not an id", func(t *testing.T) {
		r, _ := setup(t)
		_, err := r.send(ptr("not-an-id"), nil)
		refusedWith(t, "cursor", err, connect.CodeInvalidArgument)
		_, err = r.send(nil, ptr("not-an-id"))
		refusedWith(t, "member", err, connect.CodeInvalidArgument)
	})
}
