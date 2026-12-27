// ports: packages/auth/src/email.ts (every template, on fixed input)
package mail

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

// golden.json holds each case: the arguments a template is called with (under
// the TypeScript names it was ported from), and the subject, text and HTML it
// gives. The clock stood at 2026-06-15 for the footer's year.
type goldenFile struct {
	Year  int
	Cases []struct {
		Name, Fn                string
		Args                    map[string]any
		To, Subject, Text, HTML string
	}
}

func str(a map[string]any, key string) string {
	s, _ := a[key].(string)
	return s
}

// templates maps each TypeScript function the golden file names to its Go
// template, taking its arguments by the TypeScript names.
var templates = map[string]func(a map[string]any) Email{
	"sendAnnouncementEmail": func(a map[string]any) Email {
		return Announcement(AnnouncementParams{To: str(a, "email"), Subject: str(a, "subject"), Heading: str(a, "heading"), Body: str(a, "body"), CTALabel: str(a, "ctaLabel"), CTAURL: str(a, "ctaUrl")})
	},
	"sendRegistrationOpenEmail": func(a map[string]any) Email {
		return RegistrationOpen(RegistrationOpenParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), RegisterURL: str(a, "registerUrl")})
	},
	"sendJudgeApprovedEmail": func(a map[string]any) Email {
		return JudgeApproved(HackathonParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), Host: str(a, "host")})
	},
	"sendJudgeAddedEmail": func(a map[string]any) Email {
		return JudgeAdded(HackathonParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), Host: str(a, "host")})
	},
	"sendJudgeSpotReminderEmail": func(a map[string]any) Email {
		return JudgeSpotReminder(HackathonParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), Host: str(a, "host")})
	},
	"sendAttendanceReminderEmail": func(a map[string]any) Email {
		return AttendanceReminder(AttendanceReminderParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), HackathonURL: str(a, "hackathonUrl")})
	},
	"sendJudgingTimesPostedEmail": func(a map[string]any) Email {
		return JudgingTimesPosted(JudgingTimesPostedParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), HackathonID: str(a, "hackathonId"), Host: str(a, "host")})
	},
	"sendInitiativeDecisionEmail": func(a map[string]any) Email {
		accepted, _ := a["accepted"].(bool)
		return InitiativeDecision(InitiativeDecisionParams{To: str(a, "email"), InitiativeTitle: str(a, "initiativeTitle"), Accepted: accepted, Kind: str(a, "kind"), Note: str(a, "note")})
	},
	"sendSubteamApplicationEmail": func(a map[string]any) Email {
		return SubteamApplication(SubteamApplicationParams{To: str(a, "email"), SubteamName: str(a, "subteamName"), Outcome: str(a, "outcome"), Note: str(a, "note")})
	},
	"sendResultsPublishedEmail": func(a map[string]any) Email {
		return ResultsPublished(ResultsPublishedParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), ResultsURL: str(a, "resultsUrl"), Host: str(a, "host")})
	},
	"sendJudgingClaimEmail": func(a map[string]any) Email {
		return JudgingClaim(JudgingClaimParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), ProjectTitle: str(a, "projectTitle"), ClaimURL: str(a, "claimUrl"), InvitedBy: str(a, "invitedBy")})
	},
	"sendApplicationReminderEmail": func(a map[string]any) Email {
		p := ApplicationReminderParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), HackathonURL: str(a, "hackathonUrl")}
		if d, err := time.Parse(time.RFC3339, str(a, "deadline")); err == nil {
			p.Deadline = &d
		}
		return ApplicationReminder(p)
	},
	"sendAcceptanceEmail": func(a map[string]any) Email {
		return Acceptance(HackathonParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), Host: str(a, "host")})
	},
	"sendVolunteerApprovedEmail": func(a map[string]any) Email {
		return VolunteerApproved(VolunteerApprovedParams{To: str(a, "email"), HackathonName: str(a, "hackathonName"), Mode: str(a, "mode"), VolunteerURL: str(a, "volunteerUrl")})
	},
	"sendVolunteerDeclinedEmail": func(a map[string]any) Email {
		return VolunteerDeclined(str(a, "email"), str(a, "hackathonName"))
	},
	"sendTransactionalEmail": func(a map[string]any) Email {
		e := Email{To: str(a, "email"), Subject: str(a, "subject"), Heading: str(a, "heading"), CTALabel: str(a, "ctaLabel"), CTAURL: str(a, "ctaUrl"), Hacklytics: str(a, "theme") == "hacklytics"}
		for _, p := range a["paragraphs"].([]any) {
			e.Paragraphs = append(e.Paragraphs, p.(string))
		}
		return e
	},
}

func TestTemplatesMatchTheGoldenFile(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden goldenFile
	if err := json.Unmarshal(raw, &golden); err != nil {
		t.Fatal(err)
	}

	used := map[string]bool{}
	for _, c := range golden.Cases {
		used[c.Fn] = true
		t.Run(c.Name, func(t *testing.T) {
			build, ok := templates[c.Fn]
			if !ok {
				t.Fatalf("no Go template for %s", c.Fn)
			}
			e := build(c.Args)
			text, html := render(e, golden.Year)
			if e.To != c.To || e.Subject != c.Subject {
				t.Errorf("to %q subject %q, want %q and %q", e.To, e.Subject, c.To, c.Subject)
			}
			if text != c.Text {
				t.Errorf("text:\n%s\nwant:\n%s", text, c.Text)
			}
			if html != c.HTML {
				t.Errorf("html:\n%s\nwant:\n%s", html, c.HTML)
			}
		})
	}
	// Every template is pinned by at least one case.
	for fn := range templates {
		if !used[fn] {
			t.Errorf("%s has no golden case", fn)
		}
	}
}
