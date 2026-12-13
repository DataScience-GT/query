// ports: packages/api/src/services/judging/evaluation-store.test.ts (guest scope, member scope, evaluatedChallenge)
package grade_test

import (
	"maps"
	"slices"
	"testing"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

// General (scheduled)
// Sponsor prize (scheduled)
// MLH Challenges (unscheduled group)
//
//	|- Best Use of MongoDB
//	'- Best Domain Name
func challengeRow(id string, tweak ...func(*dbq.JudgingChallenge)) dbq.JudgingChallenge {
	c := dbq.JudgingChallenge{ID: id, Mode: "scheduled", Label: id}
	for _, f := range tweak {
		f(&c)
	}
	return c
}

func general(c *dbq.JudgingChallenge) { c.IsGeneral = true }
func group(c *dbq.JudgingChallenge)   { c.IsGroup, c.Mode = true, "unscheduled" }
func child(p string) func(*dbq.JudgingChallenge) {
	return func(c *dbq.JudgingChallenge) { c.ParentID = &p }
}

var (
	challenges = []dbq.JudgingChallenge{challengeRow("sponsor"), challengeRow("general", general), challengeRow("mlh", group), challengeRow("mongo", child("mlh")), challengeRow("domain", child("mlh"))}
	member     = &judging.Principal{Kind: judging.KindMember, HackathonID: "h", UserID: "u", JudgeID: "j", DisplayName: "Ada"}
	guest      = &judging.Principal{Kind: judging.KindGuest, HackathonID: "h", RoomChallengeID: "mlh", JudgeID: "g", DisplayName: "Grace", Admitted: true}
)

func seatAt(challengeID string) *grade.Seat {
	return &grade.Seat{RoomID: "room", RoomName: "Room", ChallengeID: challengeID}
}

func sorted(set map[string]bool) []string { return slices.Sorted(maps.Keys(set)) }

func TestGuestScope(t *testing.T) {
	t.Parallel()
	t.Run("is the room's challenge and everything below it", func(t *testing.T) {
		if got := sorted(grade.GuestScope(challenges, "mlh")); !slices.Equal(got, []string{"domain", "mlh", "mongo"}) {
			t.Errorf("got %v", got)
		}
	})
	t.Run("lets members see every challenge, guests only their room's", func(t *testing.T) {
		if !grade.InJudgeScope(member, challenges, "sponsor") || grade.InJudgeScope(member, challenges, "missing") ||
			!grade.InJudgeScope(guest, challenges, "mongo") || grade.InJudgeScope(guest, challenges, "general") {
			t.Error("scope is wrong")
		}
	})
}

func TestMemberScope(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		seat *grade.Seat
		want []string
	}{
		"is General's challenges alone for a judge with no seat":    {nil, []string{"general"}},
		"adds a sponsor's challenge from its room":                  {seatAt("sponsor"), []string{"general", "sponsor"}},
		"adds a group, and what is below it, from its room":         {seatAt("mlh"), []string{"domain", "general", "mlh", "mongo"}},
		"does not let a seat at General open a sponsor's challenge": {seatAt("general"), []string{"general"}},
	} {
		if got := sorted(grade.MemberScope(challenges, c.seat)); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func evaluated(t *testing.T, judge *judging.Principal, cs []dbq.JudgingChallenge, requested string, seat *grade.Seat) string {
	t.Helper()
	got, err := grade.EvaluatedChallenge(judge, cs, requested, seat)
	if err != nil {
		t.Fatalf("EvaluatedChallenge(%s, %q): %v", judge.Kind, requested, err)
	}
	return got.ID
}

func refusedWith(t *testing.T, code connect.Code, message string, judge *judging.Principal, cs []dbq.JudgingChallenge, requested string, seat *grade.Seat) {
	t.Helper()
	_, err := grade.EvaluatedChallenge(judge, cs, requested, seat)
	var ce *connect.Error
	if !asConnect(err, &ce) || ce.Code() != code || (message != "" && ce.Unwrap().Error() != message) {
		t.Errorf("EvaluatedChallenge(%s, %q) = %v, want %v %q", judge.Kind, requested, err, code, message)
	}
}

func TestEvaluatedChallenge(t *testing.T) {
	t.Parallel()
	t.Run("evaluates a child challenge under its root", func(t *testing.T) {
		if got := evaluated(t, member, challenges, "mongo", seatAt("mlh")); got != "mlh" {
			t.Errorf("got %s", got)
		}
	})

	t.Run("defaults a member to their room's challenge, then General", func(t *testing.T) {
		if got := evaluated(t, member, challenges, "", seatAt("sponsor")); got != "sponsor" {
			t.Errorf("got %s", got)
		}
		if got := evaluated(t, member, challenges, "", nil); got != "general" {
			t.Errorf("got %s", got)
		}
	})

	t.Run("has nothing for a member to default to when there is only sponsors'", func(t *testing.T) {
		noGeneral := slices.DeleteFunc(slices.Clone(challenges), func(c dbq.JudgingChallenge) bool { return c.ID == "general" })
		refusedWith(t, connect.CodePermissionDenied, "", member, noGeneral, "", nil)
		if got := evaluated(t, member, noGeneral, "", seatAt("sponsor")); got != "sponsor" {
			t.Errorf("got %s", got)
		}
	})

	t.Run("sponsor challenges", func(t *testing.T) {
		refused := func(label string) string { return "Sponsor judges grade " + label + ". Sit in its room to grade it." }

		t.Run("refuses a table judge with no seat", func(t *testing.T) {
			refusedWith(t, connect.CodePermissionDenied, refused("sponsor"), member, challenges, "sponsor", nil)
		})
		t.Run("refuses a table judge seated at another challenge's room", func(t *testing.T) {
			refusedWith(t, connect.CodePermissionDenied, refused("sponsor"), member, challenges, "sponsor", seatAt("general"))
			refusedWith(t, connect.CodePermissionDenied, refused("sponsor"), member, challenges, "sponsor", seatAt("mlh"))
		})
		t.Run("names the root when the judge asked for a prize inside a group", func(t *testing.T) {
			refusedWith(t, connect.CodePermissionDenied, refused("mlh"), member, challenges, "mongo", nil)
		})
		t.Run("lets a table judge grade it from a seat in its room", func(t *testing.T) {
			if got := evaluated(t, member, challenges, "sponsor", seatAt("sponsor")); got != "sponsor" {
				t.Errorf("got %s", got)
			}
		})
		t.Run("keeps General open whatever the seat", func(t *testing.T) {
			if evaluated(t, member, challenges, "general", nil) != "general" || evaluated(t, member, challenges, "general", seatAt("sponsor")) != "general" {
				t.Error("General was refused")
			}
		})
		t.Run("leaves a guest on their room's challenge, seat or none", func(t *testing.T) {
			if got := evaluated(t, guest, challenges, "mongo", nil); got != "mlh" {
				t.Errorf("got %s", got)
			}
		})
	})

	t.Run("keeps a guest on their room's challenge", func(t *testing.T) {
		if evaluated(t, guest, challenges, "", nil) != "mlh" || evaluated(t, guest, challenges, "domain", nil) != "mlh" {
			t.Error("a guest left their room")
		}
	})
	t.Run("refuses a guest a challenge outside their room", func(t *testing.T) {
		refusedWith(t, connect.CodePermissionDenied, "That challenge is not judged at your room or table.", guest, challenges, "general", nil)
	})
	t.Run("refuses a member an unknown challenge", func(t *testing.T) {
		refusedWith(t, connect.CodeNotFound, "That challenge is not part of this hackathon.", member, challenges, "missing", nil)
	})
	t.Run("explains an edition with no challenges yet", func(t *testing.T) {
		refusedWith(t, connect.CodeFailedPrecondition, "This hackathon has no judging challenges yet. Ask an organizer to import projects first.", member, nil, "", nil)
	})
}
