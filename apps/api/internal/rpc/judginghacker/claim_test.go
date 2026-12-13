// ports: packages/api/src/routers/judging/hacker.ts (myClaim, claimByEmail, previewClaim, claimByToken, invite)
package judginghacker_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
)

func (r *rig) myClaim(user string) (*queryv1.JudgingHackerServiceMyClaimResponse, error) {
	res, err := r.as(user).MyClaim(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceMyClaimRequest{HackathonId: r.hack}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) claimByEmail(user, member string) (*queryv1.JudgingHackerServiceClaimByEmailResponse, error) {
	res, err := r.as(user).ClaimByEmail(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceClaimByEmailRequest{HackathonId: r.hack, MemberId: member}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) previewClaim(user, token string) (*queryv1.JudgingHackerServicePreviewClaimResponse, error) {
	res, err := r.as(user).PreviewClaim(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServicePreviewClaimRequest{HackathonId: r.hack, Token: token}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) claimByToken(user, token string) (*queryv1.JudgingHackerServiceClaimByTokenResponse, error) {
	res, err := r.as(user).ClaimByToken(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceClaimByTokenRequest{HackathonId: r.hack, Token: token}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) invite(user, email string) (*queryv1.JudgingHackerServiceInviteResponse, error) {
	res, err := r.as(user).Invite(r.t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceInviteRequest{HackathonId: r.hack, Email: email}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func TestMyClaim(t *testing.T) {
	t.Parallel()
	t.Run("a hacker who is not checked in holds nothing and is offered nothing", func(t *testing.T) {
		r := newRig(t)
		r.user("ada")
		r.member(r.entry("Tide Pool", 1), "Ada", "ada@gatech.edu", nil)
		got, err := r.myClaim("ada")
		if err != nil {
			t.Fatal(err)
		}
		if got.CheckedIn || got.Claim != nil || len(got.Offers) != 0 {
			t.Errorf("got %v", got)
		}
	})

	t.Run("offers the places listed under the caller's own email, whatever its case", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		tide := r.member(r.entry("Tide Pool", 3), "Ada", "ADA@Gatech.edu", nil)
		other := r.entry("Reef", 5)
		r.member(other, "Ada again", "ada@gatech.edu", nil)
		for i := range 5 {
			r.member(other, "Mate", "mate"+string(rune('a'+i))+"@example.test", nil)
		}
		r.member(r.entry("Not Ada", 1), "Grace", "grace@gatech.edu", nil)
		r.member(r.entry("Taken", 1), "Ada", "ada@gatech.edu", ptr("someone"))
		pulled := r.entry("Pulled", 1)
		r.member(pulled, "Ada", "ada@gatech.edu", nil)
		r.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, pulled)

		got, err := r.myClaim("ada")
		if err != nil {
			t.Fatal(err)
		}
		if !got.CheckedIn || got.Claim != nil || len(got.Offers) != 2 {
			t.Fatalf("got %v", got)
		}
		if got.Offers[0].Title != "Reef" || !got.Offers[0].TeamTooLarge || got.Offers[1].Title != "Tide Pool" || got.Offers[1].TeamTooLarge || got.Offers[1].MemberId != tide {
			t.Errorf("offers by title, a team over four marked: %v", got.Offers)
		}
	})

	t.Run("shows the project they hold with its team and no emails", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		entry, own := r.holds("ada", "Tide Pool")
		r.member(entry, "Grace", "grace@example.test", nil)
		r.exec(`UPDATE judging_entry_member SET invited_by_id = 'ada' WHERE id = $1`, r.member(entry, "Lin", "lin@example.test", ptr("lin")))
		r.config("itinerary_published = true")

		got, err := r.myClaim("ada")
		if err != nil {
			t.Fatal(err)
		}
		claim := got.Claim
		if !got.Published || got.Emergency || claim == nil || claim.EntryId != entry || claim.MemberId != own || claim.Title != "Tide Pool" || !claim.CanInvite {
			t.Fatalf("got %v", got)
		}
		members := claim.Team.Members
		if len(members) != 3 || !members[0].IsYou || !members[0].Claimed || members[1].Claimed || !members[2].AddedByTeammate {
			t.Errorf("who has claimed, who is you, who a teammate added: %v", members)
		}
		if len(got.Offers) != 0 {
			t.Errorf("offers once they hold a place: %v", got.Offers)
		}
	})

	t.Run("hides the team and the invite in emergency mode", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		r.holds("ada", "Tide Pool")
		r.config("emergency_mode = true")
		got, err := r.myClaim("ada")
		if err != nil {
			t.Fatal(err)
		}
		if !got.Emergency || got.Claim == nil || got.Claim.Team != nil || got.Claim.CanInvite {
			t.Errorf("got %v", got)
		}
	})

	t.Run("cannot invite once the team is four", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		r.holds("ada", "Tide Pool")
		r.exec(`UPDATE judging_entry SET participant_count = 4 WHERE hackathon_id = $1`, r.hack)
		if got, _ := r.myClaim("ada"); got.Claim.CanInvite {
			t.Error("four is the most")
		}
	})

	t.Run("treats a place on a pulled project as none, and offers again", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		entry, _ := r.holds("ada", "Tide Pool")
		r.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, entry)
		got, err := r.myClaim("ada")
		if err != nil || got.Claim != nil {
			t.Errorf("got %v, %v", got, err)
		}
	})
}

func TestClaimByEmail(t *testing.T) {
	t.Parallel()
	t.Run("takes the place listed under the caller's email, and everything that follows from it", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		entry := r.entry("Tide Pool", 2)
		place := r.member(entry, "Ada", " Ada@GATECH.edu ", nil)
		r.claimLink(place, token(1), time.Hour)
		r.cacheOverview()

		got, err := r.claimByEmail("ada", place)
		if err != nil {
			t.Fatal(err)
		}
		if got.EntryId != entry || got.Title != "Tide Pool" {
			t.Errorf("got %v", got)
		}
		if holder := r.claimed(place); holder == nil || *holder != "ada" {
			t.Errorf("the place is theirs: %v", holder)
		}
		if r.count(`SELECT count(*)::int FROM judging_claim_link WHERE member_id = $1 AND token IS NULL AND consumed_by_id = 'ada'`, place) != 1 {
			t.Error("its own link stops working")
		}
		if r.count(`SELECT count(*)::int FROM judging_config WHERE hackathon_id = $1 AND claims_started_at IS NOT NULL AND inventory_locked_at IS NOT NULL`, r.hack) != 1 {
			t.Error("claims are started and the project list locked")
		}
		if r.overviewCached() {
			t.Error("the judging cache was not swept")
		}
	})

	t.Run("refuses a place listed under someone else's email, and leaves it open", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		place := r.member(r.entry("Tide Pool", 2), "Grace", "grace@gatech.edu", nil)
		r.cacheOverview()
		_, err := r.claimByEmail("ada", place)
		refused(t, "claim", err, connect.CodePermissionDenied, "That place is listed under a different email. Open the claim link an organizer sent to that address instead.")
		if r.claimed(place) != nil {
			t.Error("the place was taken")
		}
		if !r.overviewCached() {
			t.Error("a refused call swept the cache")
		}
	})

	t.Run("refuses a hacker who is not checked in", func(t *testing.T) {
		r := newRig(t)
		r.user("ada")
		place := r.member(r.entry("Tide Pool", 1), "Ada", "ada@gatech.edu", nil)
		_, err := r.claimByEmail("ada", place)
		refused(t, "claim", err, connect.CodePermissionDenied, notCheckedIn)
		if r.claimed(place) != nil {
			t.Error("the place was taken")
		}
	})

	t.Run("a place that is not there is gone, not forbidden", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		_, err := r.claimByEmail("ada", "6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b")
		refused(t, "claim", err, connect.CodeNotFound, "That project is no longer in judging. Ask an organizer at the help desk.")
		other := r.edition(time.Hour, time.Hour)
		foreign := r.id(`INSERT INTO judging_entry (hackathon_id, source, title, demo_links, technologies, universities, prize_categories) VALUES ($1, 'devpost', 'Elsewhere', '{}', '{}', '{}', '{}') RETURNING id`, other)
		place := r.id(`INSERT INTO judging_entry_member (hackathon_id, entry_id, name, email) VALUES ($1, $2, 'Ada', 'ada@gatech.edu') RETURNING id`, other, foreign)
		_, err = r.claimByEmail("ada", place)
		refusedWith(t, "a place of another edition", err, connect.CodeNotFound)
	})

	t.Run("refuses a place someone else holds, and a second place for the same person", func(t *testing.T) {
		r := newRig(t)
		r.hacker("ada")
		r.hacker("grace")
		held := r.member(r.entry("Taken", 1), "Ada", "ada@gatech.edu", ptr("grace"))
		_, err := r.claimByEmail("ada", held)
		refused(t, "taken", err, connect.CodeAlreadyExists, "Someone has already claimed this place. If that was not you, tell an organizer.")

		r.holds("ada", "Tide Pool")
		second := r.member(r.entry("Reef", 1), "Ada", "ada@gatech.edu", nil)
		_, err = r.claimByEmail("ada", second)
		refused(t, "second", err, connect.CodeAlreadyExists, "You already claimed Tide Pool. Each person is on one project per event; an organizer can move you.")
	})
}

func TestPreviewClaim(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (r *rig, entry, place string) {
		t.Helper()
		r = newRig(t)
		r.hacker("ada")
		entry = r.entry("Tide Pool", 2)
		place = r.member(entry, "Grace", "grace@example.test", nil)
		r.member(entry, "Lin", "lin@example.test", ptr("lin"))
		r.claimLink(place, token(1), time.Hour)
		return r, entry, place
	}

	t.Run("names the project and its team, and never an email", func(t *testing.T) {
		r, entry, place := setup(t)
		got, err := r.previewClaim("ada", " "+token(1)+" ")
		if err != nil {
			t.Fatal(err)
		}
		if got.EntryId != entry || got.Title != "Tide Pool" || got.Place.MemberId != place || got.Place.Name != "Grace" || got.Refusal != nil {
			t.Errorf("got %v", got)
		}
		if len(got.Members) != 2 || got.Members[0].Claimed || !got.Members[1].Claimed {
			t.Errorf("who has claimed: %v", got.Members)
		}
		if strings.Contains(got.String(), "example.test") {
			t.Errorf("an email leaked: %v", got)
		}
		if r.claimed(place) != nil {
			t.Error("a preview claimed the place")
		}
	})

	t.Run("says why a claim would fail", func(t *testing.T) {
		r, entry, _ := setup(t)
		r.exec(`UPDATE judging_entry SET participant_count = 5 WHERE id = $1`, entry)
		got, err := r.previewClaim("ada", token(1))
		if err != nil || got.Refusal == nil || *got.Refusal != "This team lists more than four people. An organizer has to fix the team list before anyone can claim it." {
			t.Errorf("a team of five: %v, %v", got, err)
		}

		r, _, _ = setup(t)
		r.holds("ada", "Reef")
		got, err = r.previewClaim("ada", token(1))
		if err != nil || got.Refusal == nil || *got.Refusal != "You already claimed Reef. Each person is on one project per event; an organizer can move you." {
			t.Errorf("a hacker who holds another project: %v, %v", got, err)
		}
	})

	t.Run("refuses a token that is wrong, used, expired or another edition's", func(t *testing.T) {
		r, _, place := setup(t)
		_, err := r.previewClaim("ada", token(2))
		refused(t, "wrong token", err, connect.CodeInvalidArgument, linkUnusable)

		r.exec(`UPDATE judging_claim_link SET consumed_at = now(), token = NULL WHERE member_id = $1`, place)
		_, err = r.previewClaim("ada", token(1))
		refused(t, "used link", err, connect.CodeInvalidArgument, linkUnusable)

		r, _, place = setup(t)
		r.exec(`UPDATE judging_claim_link SET expires_at = now() - interval '1 minute' WHERE member_id = $1`, place)
		_, err = r.previewClaim("ada", token(1))
		refused(t, "expired link", err, connect.CodeInvalidArgument, linkUnusable)

		r, _, _ = setup(t)
		r.exec(`UPDATE hackathon SET end_date = now() - interval '1 minute', start_date = now() - interval '2 days' WHERE id = $1`, r.hack)
		_, err = r.previewClaim("ada", token(1))
		refused(t, "ended event", err, connect.CodeInvalidArgument, linkUnusable)

		r, _, _ = setup(t)
		other := r.edition(time.Hour, time.Hour)
		r.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, 'ada', 'checked_in')`, other)
		_, err = r.as("ada").PreviewClaim(t.Context(), connect.NewRequest(&queryv1.JudgingHackerServicePreviewClaimRequest{HackathonId: other, Token: token(1)}))
		refused(t, "other edition", err, connect.CodeInvalidArgument, linkUnusable)
	})

	t.Run("refuses a hacker who is not checked in, and a token of the wrong size", func(t *testing.T) {
		r, _, _ := setup(t)
		r.user("grace")
		_, err := r.previewClaim("grace", token(1))
		refused(t, "not checked in", err, connect.CodePermissionDenied, notCheckedIn)
		for _, bad := range []string{"short", strings.Repeat("t", 129), "   " + strings.Repeat("t", 19) + "   "} {
			_, err = r.previewClaim("ada", bad)
			refusedWith(t, "token "+bad, err, connect.CodeInvalidArgument)
		}
	})
}

func TestClaimByToken(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (r *rig, entry, place string) {
		t.Helper()
		r = newRig(t)
		r.hacker("ada")
		entry = r.entry("Tide Pool", 2)
		place = r.member(entry, "Grace", "grace@example.test", nil)
		r.claimLink(place, token(1), time.Hour)
		r.cacheOverview()
		return r, entry, place
	}

	t.Run("takes the place the link names, even from another email, and the link dies", func(t *testing.T) {
		r, entry, place := setup(t)
		got, err := r.claimByToken("ada", token(1))
		if err != nil || got.EntryId != entry || got.Title != "Tide Pool" {
			t.Fatalf("got %v, %v", got, err)
		}
		if holder := r.claimed(place); holder == nil || *holder != "ada" {
			t.Errorf("the place is theirs: %v", holder)
		}
		if r.count(`SELECT count(*)::int FROM judging_claim_link WHERE member_id = $1 AND token IS NULL AND consumed_by_id = 'ada'`, place) != 1 {
			t.Error("the link is consumed")
		}
		if r.overviewCached() {
			t.Error("the judging cache was not swept")
		}
		// A link opened twice finds it spent, whoever opens it.
		r.hacker("grace")
		_, err = r.claimByToken("ada", token(1))
		refused(t, "reused by the claimer", err, connect.CodeInvalidArgument, linkUnusable)
		_, err = r.claimByToken("grace", token(1))
		refused(t, "reused by someone else", err, connect.CodeInvalidArgument, linkUnusable)
	})

	t.Run("refuses a wrong token and leaves the place open", func(t *testing.T) {
		r, _, place := setup(t)
		_, err := r.claimByToken("ada", token(2))
		refused(t, "wrong token", err, connect.CodeInvalidArgument, linkUnusable)
		if r.claimed(place) != nil || !r.overviewCached() {
			t.Error("a refused claim changed something")
		}
	})

	t.Run("refuses an expired link, and one used after the event ended", func(t *testing.T) {
		r, _, place := setup(t)
		r.exec(`UPDATE judging_claim_link SET expires_at = now() - interval '1 second' WHERE member_id = $1`, place)
		_, err := r.claimByToken("ada", token(1))
		refused(t, "expired", err, connect.CodeInvalidArgument, linkUnusable)

		r, _, place = setup(t)
		r.exec(`UPDATE hackathon SET start_date = now() - interval '2 days', end_date = now() - interval '1 second' WHERE id = $1`, r.hack)
		_, err = r.claimByToken("ada", token(1))
		refused(t, "event ended", err, connect.CodeInvalidArgument, linkUnusable)
		if r.claimed(place) != nil {
			t.Error("the place was taken")
		}
	})

	t.Run("refuses a link of another edition", func(t *testing.T) {
		r, _, place := setup(t)
		other := r.edition(time.Hour, time.Hour)
		r.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, 'ada', 'checked_in')`, other)
		_, err := r.as("ada").ClaimByToken(t.Context(), connect.NewRequest(&queryv1.JudgingHackerServiceClaimByTokenRequest{HackathonId: other, Token: token(1)}))
		refused(t, "other edition", err, connect.CodeInvalidArgument, linkUnusable)
		if r.claimed(place) != nil {
			t.Error("the place was taken")
		}
	})

	t.Run("refuses a hacker who is not checked in, and a token of the wrong size", func(t *testing.T) {
		r, _, place := setup(t)
		r.user("grace")
		_, err := r.claimByToken("grace", token(1))
		refused(t, "not checked in", err, connect.CodePermissionDenied, notCheckedIn)
		_, err = r.claimByToken("ada", "short")
		refusedWith(t, "short token", err, connect.CodeInvalidArgument)
		if r.claimed(place) != nil {
			t.Error("the place was taken")
		}
	})

	t.Run("two taps on one link give the place to one of them", func(t *testing.T) {
		r, _, place := setup(t)
		r.hacker("grace")
		results := make(chan error, 2)
		for _, user := range []string{"ada", "grace"} {
			go func() {
				_, err := r.claimByToken(user, token(1))
				results <- err
			}()
		}
		failures := 0
		for range 2 {
			if err := <-results; err != nil {
				failures++
				refusedWith(t, "the second tap", err, connect.CodeInvalidArgument)
			}
		}
		if holder := r.claimed(place); failures != 1 || holder == nil {
			t.Errorf("one wins, one is refused: %d refused, held by %v", failures, holder)
		}
	})
}

func TestInvite(t *testing.T) {
	t.Parallel()
	// ada holds Tide Pool, with a teammate listed; grace is checked in with no project.
	setup := func(t *testing.T) (r *rig, entry string) {
		t.Helper()
		r = newRig(t)
		r.hacker("ada")
		r.hacker("grace")
		entry, _ = r.holds("ada", "Tide Pool")
		return r, entry
	}

	t.Run("adds a checked-in teammate, issues their link and mails it", func(t *testing.T) {
		r, entry := setup(t)
		r.cacheOverview()
		got, err := r.invite("ada", "  Grace@GATECH.edu ")
		if err != nil {
			t.Fatal(err)
		}
		if !got.Added || !got.Emailed || got.Message != "Added. They have an email with a link to claim their place, or can claim it from their Judging tab." {
			t.Errorf("got %v", got)
		}
		member := r.id(`SELECT id FROM judging_entry_member WHERE entry_id = $1 AND email = 'grace@gatech.edu' AND invited_by_id = 'ada' AND user_id IS NULL AND name = 'Name of grace' AND display_order = 1`, entry)
		if r.count(`SELECT participant_count FROM judging_entry WHERE id = $1`, entry) != 2 {
			t.Error("the team count follows the roster")
		}
		link := r.id(`SELECT token FROM judging_claim_link WHERE member_id = $1 AND sent_at IS NOT NULL AND expires_at = (SELECT end_date FROM hackathon WHERE id = $2)`, member, r.hack)
		sent := r.outbox.Sent()
		if len(sent) != 1 || sent[0].To != "grace@gatech.edu" || sent[0].CTAURL != origin+judging.ClaimLinkPath(r.hack, link) ||
			sent[0].Subject != "Claim your place on Tide Pool" || !strings.Contains(strings.Join(sent[0].Paragraphs, " "), "Name of ada added you to Tide Pool") {
			t.Errorf("the mail: %+v", sent)
		}
		if r.overviewCached() {
			t.Error("the judging cache was not swept")
		}
	})

	t.Run("sends the link again to someone already listed, without a second place", func(t *testing.T) {
		r, entry := setup(t)
		r.member(entry, "Grace", "grace@gatech.edu", nil)
		got, err := r.invite("ada", "grace@gatech.edu")
		if err != nil || got.Added || !got.Emailed || got.Message != "They were already on the team list. The claim email went out again." {
			t.Fatalf("got %v, %v", got, err)
		}
		if r.count(`SELECT count(*)::int FROM judging_entry_member WHERE entry_id = $1`, entry) != 2 || len(r.outbox.Sent()) != 1 {
			t.Error("one place, one mail")
		}
	})

	t.Run("stops resending to one teammate after three, so the mail quota is not spent on one inbox", func(t *testing.T) {
		r, entry := setup(t)
		r.member(entry, "Grace", "grace@gatech.edu", nil)
		for range 3 {
			if _, err := r.invite("ada", "grace@gatech.edu"); err != nil {
				t.Fatal(err)
			}
		}
		_, err := r.invite("ada", "grace@gatech.edu")
		refused(t, "fourth resend", err, connect.CodeResourceExhausted, "They were emailed a moment ago. Check their inbox, or wait a few minutes before resending.")
		if len(r.outbox.Sent()) != 3 {
			t.Errorf("%d mails", len(r.outbox.Sent()))
		}
	})

	t.Run("keeps the place when the mail does not go out, says so, and resends on the next try", func(t *testing.T) {
		r, entry := setup(t)
		r.outbox.Fail = func(mail.Email) error { return errors.New("smtp down") }
		got, err := r.invite("ada", "grace@gatech.edu")
		if err != nil || !got.Added || got.Emailed || got.Message != "Their place is held, but the email did not send. They can claim it from their Judging tab, or add the same address again to resend." {
			t.Fatalf("got %v, %v", got, err)
		}
		member := r.id(`SELECT id FROM judging_entry_member WHERE entry_id = $1 AND email = 'grace@gatech.edu'`, entry)
		if r.count(`SELECT count(*)::int FROM judging_claim_link WHERE member_id = $1 AND token IS NOT NULL AND sent_at IS NULL`, member) != 1 {
			t.Error("the place is held with a live link that was never stamped as sent")
		}

		r.outbox.Fail = nil
		got, err = r.invite("ada", "grace@gatech.edu")
		if err != nil || got.Added || !got.Emailed || len(r.outbox.Sent()) != 1 {
			t.Errorf("adding the same address again resends: %v, %v", got, err)
		}
		if r.count(`SELECT count(*)::int FROM judging_claim_link WHERE member_id = $1 AND sent_at IS NOT NULL`, member) != 1 {
			t.Error("the resend is stamped")
		}
	})

	t.Run("answers every way an address can fail the same, so it tells nothing", func(t *testing.T) {
		r, _ := setup(t)
		r.user("lin")          // an account that is not checked in
		r.hacker("zed")        // checked in, on another project
		r.holds("zed", "Reef") //
		unavailable := "That email cannot be added. Use the address your teammate signs in to the portal with, and check they have been checked in at the event."
		for _, email := range []string{"nobody@gatech.edu", "lin@gatech.edu", "zed@gatech.edu"} {
			_, err := r.invite("ada", email)
			refused(t, email, err, connect.CodeInvalidArgument, unavailable)
		}
		if len(r.outbox.Sent()) != 0 || r.count(`SELECT count(*)::int FROM judging_entry_member WHERE hackathon_id = $1`, r.hack) != 2 {
			t.Error("nothing was added or sent")
		}
	})

	t.Run("refuses someone already on the team, and a team already four", func(t *testing.T) {
		r, entry := setup(t)
		r.member(entry, "Grace", "grace@gatech.edu", ptr("grace"))
		_, err := r.invite("ada", "grace@gatech.edu")
		refused(t, "already on the team", err, connect.CodeAlreadyExists, "They are already on your team.")

		r, entry = setup(t)
		r.exec(`UPDATE judging_entry SET participant_count = 4 WHERE id = $1`, entry)
		_, err = r.invite("ada", "grace@gatech.edu")
		refused(t, "a full team", err, connect.CodeAlreadyExists, "Your team already has four people, counting anyone added who has not claimed yet.")
	})

	t.Run("refuses a caller with no project, in emergency mode, and after the event", func(t *testing.T) {
		r, _ := setup(t)
		_, err := r.invite("grace", "ada@gatech.edu")
		refused(t, "no project", err, connect.CodePermissionDenied, "Claim your project before adding teammates.")

		r.config("emergency_mode = true")
		_, err = r.invite("ada", "grace@gatech.edu")
		refused(t, "emergency", err, connect.CodeFailedPrecondition, "Team changes are paused while organizers run judging from the posted list. Ask at the help desk.")

		r, _ = setup(t)
		r.exec(`UPDATE hackathon SET start_date = now() - interval '2 days', end_date = now() - interval '1 second' WHERE id = $1`, r.hack)
		_, err = r.invite("ada", "grace@gatech.edu")
		refused(t, "ended", err, connect.CodeFailedPrecondition, "The event has ended, so teams can no longer change.")
	})

	t.Run("refuses an email that is not one", func(t *testing.T) {
		r, _ := setup(t)
		for _, bad := range []string{"", "grace", "grace@", "grace@gatech", strings.Repeat("a", 250) + "@gatech.edu"} {
			_, err := r.invite("ada", bad)
			refusedWith(t, "email "+bad, err, connect.CodeInvalidArgument)
		}
	})

	t.Run("stops a user after ten invitations in a row", func(t *testing.T) {
		r, _ := setup(t)
		for range 10 {
			_, err := r.invite("ada", "nobody@gatech.edu")
			refusedWith(t, "an invitation", err, connect.CodeInvalidArgument)
		}
		_, err := r.invite("ada", "nobody@gatech.edu")
		refused(t, "the eleventh", err, connect.CodeResourceExhausted, "Too many invitations in a row. Wait a minute, then try again.")
		if _, err := r.invite("grace", "nobody@gatech.edu"); connect.CodeOf(err) == connect.CodeResourceExhausted {
			t.Error("the limit is per user")
		}
	})
}
