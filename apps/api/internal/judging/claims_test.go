// ports: packages/api/src/services/judging/claims.test.ts
package judging_test

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

const hack = "6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b"

var (
	claimNow = at("2027-02-08T15:00:00Z")
	later    = at("2027-02-09T18:00:00Z")
	earlier  = at("2027-02-07T09:00:00Z")
)

func TestTeamSize(t *testing.T) {
	t.Parallel()
	// Takes the larger of Devpost's count and the roster.
	for _, c := range []struct{ participants, roster, want int32 }{{3, 2, 3}, {2, 4, 4}, {4, 4, judging.MaxTeamSize}} {
		if got := judging.TeamSize(c.participants, c.roster); got != c.want {
			t.Errorf("TeamSize(%d, %d) = %d, want %d", c.participants, c.roster, got, c.want)
		}
	}
}

func TestSameEmail(t *testing.T) {
	t.Parallel()
	if !judging.SameEmail(" Ada@Example.com", "ada@example.com ") || judging.SameEmail("ada@example.com", "ada@example.org") {
		t.Error("ignores case and surrounding space")
	}
}

func TestNewClaimToken(t *testing.T) {
	t.Parallel()
	token := judging.NewClaimToken()
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(token) || judging.NewClaimToken() == token {
		t.Errorf("32 random bytes in URL-safe base64: %s", token)
	}
}

func TestClaimLinkPath(t *testing.T) {
	t.Parallel()
	// Points at the edition's claim page and escapes the token.
	if got, want := judging.ClaimLinkPath(hack, "abc"), "/hackathons/"+hack+"/claim?token=abc"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if got, want := judging.ClaimLinkPath(hack, "a+b/c"), "/hackathons/"+hack+"/claim?token=a%2Bb%2Fc"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestClaimLinkUsable(t *testing.T) {
	t.Parallel()
	live := judging.ClaimLink{Token: ptr("t"), ExpiresAt: later}
	if !judging.ClaimLinkUsable(live, later, claimNow) {
		t.Error("accepts an unused link before the event ends")
	}
	if judging.ClaimLinkUsable(judging.ClaimLink{ExpiresAt: later}, later, claimNow) {
		t.Error("refuses a link with no token")
	}
	if judging.ClaimLinkUsable(judging.ClaimLink{Token: ptr("t"), ConsumedAt: &earlier, ExpiresAt: later}, later, claimNow) {
		t.Error("refuses a used link")
	}
	if judging.ClaimLinkUsable(judging.ClaimLink{Token: ptr("t"), ExpiresAt: claimNow}, later, claimNow) {
		t.Error("refuses once the link has ended")
	}
	// The end date was moved earlier after the link went out.
	if judging.ClaimLinkUsable(live, earlier, claimNow) {
		t.Error("refuses once the event has ended")
	}
}

// refusal is the code and message of a refusal.
func refusal(err error) (connect.Code, string) {
	var ce *connect.Error
	if err == nil || !asConnect(err, &ce) {
		return 0, ""
	}
	return ce.Code(), ce.Message()
}

func TestDecideClaim(t *testing.T) {
	t.Parallel()
	open := func(edit func(*judging.ClaimTarget)) *judging.ClaimTarget {
		target := &judging.ClaimTarget{TeamSize: 3}
		if edit != nil {
			edit(target)
		}
		return target
	}

	if already, err := judging.DecideClaim(open(nil), "u1", ""); already || err != nil {
		t.Errorf("lets a hacker take an open place: %v, %v", already, err)
	}
	if already, err := judging.DecideClaim(open(func(c *judging.ClaimTarget) { c.UserID = ptr("u1") }), "u1", ""); !already || err != nil {
		t.Errorf("treats a repeat claim of the same place as done: %v, %v", already, err)
	}

	for name, target := range map[string]*judging.ClaimTarget{
		"missing": nil,
		"pulled":  open(func(c *judging.ClaimTarget) { c.EntryDeleted = true }),
	} {
		if _, err := judging.DecideClaim(target, "u1", ""); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("refuses a %s project: %v", name, err)
		}
	}

	if _, err := judging.DecideClaim(open(func(c *judging.ClaimTarget) { c.UserID = ptr("u2") }), "u1", ""); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("refuses a place someone else holds: %v", err)
	}

	_, err := judging.DecideClaim(open(nil), "u1", "Tide Pool")
	if code, message := refusal(err); code != connect.CodeAlreadyExists || !strings.Contains(message, "Tide Pool") {
		t.Errorf("allows one project per person, naming the one they hold: %v, %q", code, message)
	}

	if _, err := judging.DecideClaim(open(func(c *judging.ClaimTarget) { c.TeamSize = 4 }), "u1", ""); err != nil {
		t.Errorf("a team of four: %v", err)
	}
	if _, err := judging.DecideClaim(open(func(c *judging.ClaimTarget) { c.TeamSize = 5 }), "u1", ""); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("blocks teams over four: %v", err)
	}
}

func TestDecideInvite(t *testing.T) {
	t.Parallel()
	ready := &judging.Invitee{CheckedIn: true}

	if got, err := judging.DecideInvite(judging.InviteInput{TeamSize: 3, Invitee: ready}); got != judging.InviteAdd || err != nil {
		t.Errorf("adds a checked-in hacker with no project to a team with room: %q, %v", got, err)
	}
	if got, err := judging.DecideInvite(judging.InviteInput{TeamSize: 4, Invitee: ready, Listed: true}); got != judging.InviteResend || err != nil {
		t.Errorf("resends to someone already listed who has not claimed: %q, %v", got, err)
	}

	_, err := judging.DecideInvite(judging.InviteInput{TeamSize: 2, Invitee: ready, Listed: true, ListedClaimed: true})
	if connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("says when they are already on the team (listed): %v", err)
	}
	_, err = judging.DecideInvite(judging.InviteInput{TeamSize: 2, Invitee: &judging.Invitee{CheckedIn: true, HeldProject: judging.HeldThis}})
	if code, message := refusal(err); code != connect.CodeAlreadyExists || message != "They are already on your team." {
		t.Errorf("says when they are already on the team (held): %v, %q", code, message)
	}

	answers := map[string]judging.InviteInput{
		"no account":     {TeamSize: 2},
		"not checked in": {TeamSize: 2, Invitee: &judging.Invitee{}},
		"another team":   {TeamSize: 2, Invitee: &judging.Invitee{CheckedIn: true, HeldProject: judging.HeldOther}},
	}
	messages := map[string]bool{}
	for name, in := range answers {
		_, err := judging.DecideInvite(in)
		code, message := refusal(err)
		if code != connect.CodeInvalidArgument {
			t.Errorf("gives one answer for no account, not checked in and another team, %s: %v", name, err)
		}
		messages[message] = true
	}
	if len(messages) != 1 {
		t.Errorf("one message for all three: %v", messages)
	}

	// Stops at four, counting places not yet claimed.
	if _, err := judging.DecideInvite(judging.InviteInput{TeamSize: 4, Invitee: ready}); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Errorf("stops at four: %v", err)
	}
}

// claimWorld is an edition with two projects, a checked-in hacker and an unclaimed
// place on each.
type claimWorld struct {
	*world
	hackathon, tidePool, reef, tideAda, reefGrace, ada, grace string
	end                                                       time.Time
}

func newClaimWorld(t *testing.T) *claimWorld {
	w := newWorld(t)
	c := &claimWorld{world: w, hackathon: w.hackathon(), ada: w.user("ada"), grace: w.user("grace")}
	c.tidePool, c.reef = w.entry(c.hackathon, "Tide Pool", 2), w.entry(c.hackathon, "Reef", 2)
	c.tideAda = w.member(c.hackathon, c.tidePool, "Ada", "ada@devpost.example", nil)
	c.reefGrace = w.member(c.hackathon, c.reef, "Grace", "grace@devpost.example", nil)
	c.end = time.Now().Add(24 * time.Hour).Truncate(time.Millisecond)
	return c
}

func inTx(t *testing.T, w *world, f func(tx pgx.Tx) error) error {
	t.Helper()
	tx, err := w.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit(t.Context())
}

func TestClaimPlace(t *testing.T) {
	t.Parallel()
	claim := func(c *claimWorld, member, user string) (judging.ClaimedProject, error) {
		var got judging.ClaimedProject
		err := inTx(t, c.world, func(tx pgx.Tx) error {
			if _, err := judging.LockConfig(t.Context(), tx, c.hackathon); err != nil {
				return err
			}
			var err error
			got, err = judging.ClaimPlace(t.Context(), tx, judging.ClaimInput{HackathonID: c.hackathon, MemberID: member, UserID: user, Now: time.Now()})
			return err
		})
		return got, err
	}

	t.Run("gives the place, consumes its link, starts claims and locks the inventory", func(t *testing.T) {
		c := newClaimWorld(t)
		token := "link-token"
		c.exec(`INSERT INTO judging_claim_link (member_id, hackathon_id, token, expires_at) VALUES ($1, $2, $3, $4)`, c.tideAda, c.hackathon, token, c.end)

		got, err := claim(c, c.tideAda, c.ada)
		if err != nil || got.EntryID != c.tidePool || got.Title != "Tide Pool" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if n := c.count(`SELECT count(*)::int FROM judging_entry_member WHERE id = $1 AND user_id = $2 AND claimed_at IS NOT NULL`, c.tideAda, c.ada); n != 1 {
			t.Errorf("the place is the hacker's: %d", n)
		}
		if n := c.count(`SELECT count(*)::int FROM judging_claim_link WHERE member_id = $1 AND token IS NULL AND consumed_at IS NOT NULL AND consumed_by_id = $2`, c.tideAda, c.ada); n != 1 {
			t.Errorf("the link is consumed: %d", n)
		}
		config, err := judging.EnsureConfig(t.Context(), c.pool, c.hackathon)
		if err != nil || config.ClaimsStartedAt == nil || config.InventoryLockedAt == nil || config.InventoryLockedByID == nil || *config.InventoryLockedByID != c.ada {
			t.Errorf("claims started and inventory locked: %+v, %v", config, err)
		}
	})

	t.Run("treats a repeat claim of the same place as done", func(t *testing.T) {
		c := newClaimWorld(t)
		if _, err := claim(c, c.tideAda, c.ada); err != nil {
			t.Fatal(err)
		}
		got, err := claim(c, c.tideAda, c.ada)
		if err != nil || got.Title != "Tide Pool" {
			t.Errorf("got %+v, %v", got, err)
		}
	})

	t.Run("refuses a second project and names the one held", func(t *testing.T) {
		c := newClaimWorld(t)
		if _, err := claim(c, c.tideAda, c.ada); err != nil {
			t.Fatal(err)
		}
		_, err := claim(c, c.reefGrace, c.ada)
		if code, message := refusal(err); code != connect.CodeAlreadyExists || !strings.Contains(message, "Tide Pool") {
			t.Errorf("got %v, %q", code, message)
		}
	})

	t.Run("frees a place held on a project an organiser pulled", func(t *testing.T) {
		c := newClaimWorld(t)
		if _, err := claim(c, c.tideAda, c.ada); err != nil {
			t.Fatal(err)
		}
		c.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, c.tidePool)
		got, err := claim(c, c.reefGrace, c.ada)
		if err != nil || got.Title != "Reef" {
			t.Fatalf("got %+v, %v", got, err)
		}
		if n := c.count(`SELECT count(*)::int FROM judging_entry_member WHERE id = $1 AND user_id IS NULL AND claimed_at IS NULL`, c.tideAda); n != 1 {
			t.Errorf("the old place is free again: %d", n)
		}
	})

	t.Run("refuses a place someone else holds, a pulled project and a missing place", func(t *testing.T) {
		c := newClaimWorld(t)
		if _, err := claim(c, c.tideAda, c.grace); err != nil {
			t.Fatal(err)
		}
		if _, err := claim(c, c.tideAda, c.ada); connect.CodeOf(err) != connect.CodeAlreadyExists {
			t.Errorf("held by someone else: %v", err)
		}
		c.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, c.reef)
		if _, err := claim(c, c.reefGrace, c.ada); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("pulled: %v", err)
		}
		if _, err := claim(c, "6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b", c.ada); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("missing: %v", err)
		}
	})

	t.Run("blocks a team over four", func(t *testing.T) {
		c := newClaimWorld(t)
		c.exec(`UPDATE judging_entry SET participant_count = 5 WHERE id = $1`, c.tidePool)
		if _, err := claim(c, c.tideAda, c.ada); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("got %v", err)
		}
	})
}

func TestClaimLinks(t *testing.T) {
	t.Parallel()
	t.Run("locks an open place for a link, and refuses the rest", func(t *testing.T) {
		c := newClaimWorld(t)
		lock := func(member string) (string, error) {
			var title string
			err := inTx(t, c.world, func(tx pgx.Tx) error {
				place, err := judging.LockPlaceForLink(t.Context(), tx, c.hackathon, member)
				title = place.Title
				return err
			})
			return title, err
		}
		if title, err := lock(c.tideAda); err != nil || title != "Tide Pool" {
			t.Errorf("an open place: %q, %v", title, err)
		}
		if _, err := lock("6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b"); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("a missing place: %v", err)
		}
		c.exec(`UPDATE judging_entry_member SET user_id = $2 WHERE id = $1`, c.reefGrace, c.grace)
		_, err := lock(c.reefGrace)
		if code, message := refusal(err); code != connect.CodeAlreadyExists || message != "Grace has already claimed their place, so there is no link to send." {
			t.Errorf("a taken place: %v, %q", code, message)
		}
		c.exec(`UPDATE judging_entry SET participant_count = 6 WHERE id = $1`, c.tidePool)
		_, err = lock(c.tideAda)
		if code, message := refusal(err); code != connect.CodeFailedPrecondition || message != "Tide Pool lists 6 people. Cut the team to four before sending claim links." {
			t.Errorf("a team too big: %v, %q", code, message)
		}
		c.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, c.tidePool)
		if _, err := lock(c.tideAda); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("a pulled project: %v", err)
		}
	})

	t.Run("issues one token per place, keeps it, follows the event's end and reissues a used one", func(t *testing.T) {
		c := newClaimWorld(t)
		issue := func(end time.Time) string {
			var token string
			err := inTx(t, c.world, func(tx pgx.Tx) error {
				var err error
				token, err = judging.IssueClaimToken(t.Context(), tx, c.hackathon, c.tideAda, end)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			return token
		}
		first := issue(c.end)
		if first == "" || issue(c.end) != first {
			t.Fatal("a live token is kept")
		}
		moved := c.end.Add(-2 * time.Hour)
		if issue(moved) != first {
			t.Error("a moved end keeps the token")
		}
		var expires time.Time
		if err := c.pool.QueryRow(t.Context(), `SELECT expires_at FROM judging_claim_link WHERE member_id = $1`, c.tideAda).Scan(&expires); err != nil || !expires.Equal(moved) {
			t.Errorf("the expiry follows the event's end: %v, %v", expires, err)
		}

		// Used while the place is still unclaimed: its claimer's account was deleted.
		c.exec(`UPDATE judging_claim_link SET token = NULL, consumed_at = now(), sent_at = now() WHERE member_id = $1`, c.tideAda)
		fresh := issue(c.end)
		if fresh == "" || fresh == first {
			t.Errorf("a fresh token: %q", fresh)
		}
		if n := c.count(`SELECT count(*)::int FROM judging_claim_link WHERE member_id = $1 AND token = $2 AND consumed_at IS NULL AND sent_at IS NULL`, c.tideAda, fresh); n != 1 {
			t.Errorf("the link is live again: %d", n)
		}
	})
}

func TestClaimReads(t *testing.T) {
	t.Parallel()
	c := newClaimWorld(t)
	ctx := t.Context()

	flags, err := judging.ReadConfigFlags(ctx, c.pool, c.hackathon)
	if err != nil || flags.ItineraryPublished || flags.EmergencyMode || flags.ClaimsStartedAt != nil {
		t.Errorf("an edition with no config reads as nothing published: %+v, %v", flags, err)
	}
	if n := c.count(`SELECT count(*)::int FROM judging_config`); n != 0 {
		t.Errorf("hacker reads never write: %d", n)
	}
	c.exec(`INSERT INTO judging_config (hackathon_id, itinerary_published, emergency_mode) VALUES ($1, true, true)`, c.hackathon)
	if flags, err := judging.ReadConfigFlags(ctx, c.pool, c.hackathon); err != nil || !flags.ItineraryPublished || !flags.EmergencyMode {
		t.Errorf("flags: %+v, %v", flags, err)
	}

	if held, err := judging.FindHeldPlace(ctx, c.pool, c.hackathon, c.ada); err != nil || held != nil {
		t.Errorf("no place yet: %+v, %v", held, err)
	}
	c.exec(`UPDATE judging_entry_member SET user_id = $2 WHERE id = $1`, c.tideAda, c.ada)
	if held, err := judging.FindHeldPlace(ctx, c.pool, c.hackathon, c.ada); err != nil || held == nil || held.MemberID != c.tideAda || held.Title != "Tide Pool" || held.ParticipantCount != 2 {
		t.Errorf("the held place: %+v, %v", held, err)
	}

	c.exec(`UPDATE judging_entry_member SET display_order = 1 WHERE id = $1`, c.tideAda)
	extra := c.member(c.hackathon, c.tidePool, "Hal", "hal@devpost.example", nil)
	roster, err := judging.LoadRoster(ctx, c.pool, c.tidePool)
	if err != nil || len(roster) != 2 || roster[0].ID != extra || roster[1].ID != c.tideAda {
		t.Errorf("the team list in display order: %+v, %v", roster, err)
	}
	if size, err := judging.RosterSize(ctx, c.pool, c.tidePool); err != nil || size != 2 {
		t.Errorf("roster size: %d, %v", size, err)
	}

	if in, err := judging.IsCheckedIn(ctx, c.pool, c.hackathon, c.ada); err != nil || in {
		t.Errorf("not registered: %v, %v", in, err)
	}
	if err := judging.RequireCheckedIn(ctx, c.pool, c.hackathon, c.ada); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Errorf("refuses a hacker who has not checked in: %v", err)
	}
	c.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, 'approved')`, c.hackathon, c.ada)
	if in, _ := judging.IsCheckedIn(ctx, c.pool, c.hackathon, c.ada); in {
		t.Error("approved is not checked in")
	}
	c.exec(`UPDATE hackathon_participant SET registration_status = 'checked_in' WHERE user_id = $1`, c.ada)
	if err := judging.RequireCheckedIn(ctx, c.pool, c.hackathon, c.ada); err != nil {
		t.Errorf("a checked-in hacker: %v", err)
	}
}
