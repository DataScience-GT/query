// ports: packages/api/src/.internal-tests/discord-link.db.test.ts (the volunteer.decide and volunteer.withdraw cases of "volunteer applicants")
package volunteer_test

import (
	"testing"
	"time"

	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/discord/discordtest"
)

var zeros = discord.ZeroMetadata

func account(user string) string { return "d-" + user }

// judge makes the user an approved judge of the edition, which is what lets them link.
func (r *rig) judge(t *testing.T, user, hackathon string) {
	t.Helper()
	r.exec(t, `INSERT INTO judge (user_id, hackathon_id, name, email, is_active) VALUES ($1, $2, 'Judge', $3, true)`, user, hackathon, user+"@gatech.edu")
}

// link signs the user in to Discord as their own account, the way the callback does.
func (r *rig) link(t *testing.T, user, hackathon string) {
	t.Helper()
	state, err := discord.SignState(discord.State{U: user, H: hackathon, T: "portal"}, tokenSecret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.discord.Complete(t.Context(), user, state, "code-"+account(user), false)
	if err != nil || !res.OK {
		t.Fatalf("%s did not link: %+v, %v", user, res, err)
	}
}

func (r *rig) holds(t *testing.T, user string, want discord.Metadata) {
	t.Helper()
	if got, ok := r.world.Last(account(user)); !ok || got != want {
		t.Errorf("Discord holds %+v (written: %v) for %s, want %+v", got, ok, user, want)
	}
}

func (r *rig) eligible(t *testing.T, user, hackathon string) bool {
	t.Helper()
	in, err := r.discord.ResolveConnectTarget(t.Context(), r.pool, user, &hackathon)
	if err != nil {
		t.Fatal(err)
	}
	return in != nil
}

func TestApprovingGivesTheRoleToSomeoneAlreadyLinkedAndDecliningTakesItBackWithNoNewLink(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "decide"), r.user(t, "va-admin", "admin"), r.user(t, "va-decide")
	r.judge(t, u, h)
	r.link(t, u, h)
	r.holds(t, u, discord.Metadata{Judge: 1})

	id := r.apply(t, u, h, venue())
	// Pending changes nothing on Discord.
	r.holds(t, u, discord.Metadata{Judge: 1})

	for _, step := range []struct {
		decision string
		want     discord.Metadata
	}{{"approved", discord.Metadata{Judge: 1, Volunteer: 1}}, {"declined", discord.Metadata{Judge: 1}}, {"approved", discord.Metadata{Judge: 1, Volunteer: 1}}} {
		if _, err := r.decide(t, admin, id, step.decision); err != nil {
			t.Fatal(err)
		}
		r.holds(t, u, step.want)
	}
}

func TestADeclinedApplicantGetsNoVolunteerRoleSoDecliningRevokesIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "declined"), r.user(t, "va-admin", "admin"), r.user(t, "va-declined")
	id := r.apply(t, u, h, venue())
	if _, err := r.decide(t, admin, id, "approved"); err != nil {
		t.Fatal(err)
	}
	r.link(t, u, h)
	r.holds(t, u, discord.Metadata{Volunteer: 1})

	if _, err := r.decide(t, admin, id, "declined"); err != nil {
		t.Fatal(err)
	}
	r.holds(t, u, zeros)
	if r.eligible(t, u, h) {
		t.Error("still eligible to link")
	}
}

func TestAWithdrawnApplicantGetsNoVolunteerRoleFromThePortal(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "withdrawn"), r.user(t, "va-admin", "admin"), r.user(t, "va-withdrawn")
	if _, err := r.decide(t, admin, r.apply(t, u, h, venue()), "approved"); err != nil {
		t.Fatal(err)
	}
	r.link(t, u, h)
	r.holds(t, u, discord.Metadata{Volunteer: 1})

	if err := r.withdraw(t, u, h); err != nil {
		t.Fatal(err)
	}
	r.holds(t, u, zeros)
	if r.eligible(t, u, h) {
		t.Error("still eligible to link")
	}
}

func TestAStaffTierVolunteerIsUnchangedByADecline(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "staff"), r.user(t, "va-admin", "admin"), r.user(t, "va-staff", "volunteer")
	r.link(t, u, h)
	r.holds(t, u, discord.Metadata{Volunteer: 1})

	id := r.apply(t, u, h, venue())
	if _, err := r.decide(t, admin, id, "approved"); err != nil {
		t.Fatal(err)
	}
	r.holds(t, u, discord.Metadata{Volunteer: 1})
	if _, err := r.decide(t, admin, id, "declined"); err != nil {
		t.Fatal(err)
	}
	// Still a volunteer by the tier, so what Discord is told does not change.
	r.holds(t, u, discord.Metadata{Volunteer: 1})
}

func TestADecisionDiscordCannotTakeIsStillOwedAndNeverFailsTheDecision(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "down"), r.user(t, "va-admin", "admin"), r.user(t, "va-down")
	id := r.apply(t, u, h, venue())
	if _, err := r.decide(t, admin, id, "approved"); err != nil {
		t.Fatal(err)
	}
	r.link(t, u, h)
	r.holds(t, u, discord.Metadata{Volunteer: 1})

	r.world.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	got, err := r.decide(t, admin, id, "declined")
	if err != nil || got.Status != "declined" {
		t.Fatalf("decide: %v, %v", got, err)
	}
	r.holds(t, u, discord.Metadata{Volunteer: 1})
	var sig *string
	r.scan(t, `SELECT roles_sig FROM discord_link WHERE user_id = $1`, u)(&sig)
	if sig != nil {
		t.Errorf("the link says it is in step: %q", *sig)
	}

	// The daily sweep owes it, and pays it once Discord is back.
	r.world.Set(func(w *discordtest.World) { w.PutStatus = 200 })
	if checked, synced := r.discord.SweepExpired(t.Context(), discord.SweepOptions{}); checked != 1 || synced != 1 {
		t.Errorf("sweep checked %d, synced %d", checked, synced)
	}
	r.holds(t, u, zeros)
}
