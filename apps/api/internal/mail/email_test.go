// ports: packages/auth/src/email.test.ts
package mail

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	site         = "https://datasciencegt.org"
	digitalBloom = "Hacklytics: Digital Bloom"
)

// rendered is a template's text and HTML, as the sender builds them.
func rendered(e Email) (text, html string) { return render(e, 2026) }

func contains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}

func lacks(t *testing.T, got string, banned ...string) {
	t.Helper()
	for _, s := range banned {
		if strings.Contains(got, s) {
			t.Errorf("has %q in:\n%s", s, got)
		}
	}
}

func TestAcceptance(t *testing.T) {
	t.Run("sends a Hacklytics edition in the Hacklytics look", func(t *testing.T) {
		e := Acceptance(HackathonParams{To: "ada@example.com", HackathonName: digitalBloom, Host: site})
		text, html := rendered(e)

		if e.Subject != "You're accepted to Hacklytics: Digital Bloom!" {
			t.Errorf("Subject = %q", e.Subject)
		}
		contains(t, html, "https://datasciencegt.org/email/digital-bloom-header.jpg", "#ffbfcf")
		lacks(t, html, "email/club-header.jpg")
		// Same content and link as before.
		contains(t, html, "Go to Hackathon Hub", `href="https://datasciencegt.org/hackathons"`)
		contains(t, text, "Go to Hackathon Hub: https://datasciencegt.org/hackathons")
	})

	t.Run("keeps the DS@GT look for any other hackathon", func(t *testing.T) {
		_, html := rendered(Acceptance(HackathonParams{To: "ada@example.com", HackathonName: "Spring Build Jam", Host: site}))
		contains(t, html, "email/club-header.jpg")
		lacks(t, html, "email/digital-bloom-header.jpg")
	})

	t.Run("escapes the hackathon name in the Hacklytics look", func(t *testing.T) {
		_, html := rendered(Acceptance(HackathonParams{To: "ada@example.com", HackathonName: "Hacklytics <b>2027</b>"}))
		contains(t, html, "Hacklytics &lt;b&gt;2027&lt;/b&gt;")
		lacks(t, html, "<b>2027</b>")
	})
}

func TestApplicationReminder(t *testing.T) {
	const hackathonURL = "https://datasciencegt.org/hackathons/abc"

	t.Run("asks a Hacklytics applicant to finish, with the deadline and a way out", func(t *testing.T) {
		// Late evening in Atlanta is already the next day in UTC.
		deadline := time.Date(2027, 1, 16, 3, 30, 0, 0, time.UTC)
		e := ApplicationReminder(ApplicationReminderParams{To: "ada@example.com", HackathonName: digitalBloom, HackathonURL: hackathonURL, Deadline: &deadline})
		text, html := rendered(e)

		if e.Subject != "Finish your Hacklytics application" {
			t.Errorf("Subject = %q", e.Subject)
		}
		contains(t, text,
			"You started your Hacklytics: Digital Bloom application but haven't sent it yet.",
			"Your answers are saved", "Applications close January 15.", "ignore this email", "Hacklytics team",
			"Finish your application: "+hackathonURL)
		// Calm copy: no exclamation marks, none of the stock phrases.
		if regexp.MustCompile(`(?i)!|journey|unlock|seamless`).MatchString(text) {
			t.Errorf("not calm:\n%s", text)
		}
		contains(t, html, `href="`+hackathonURL+`"`, "email/digital-bloom-header.jpg")
	})

	t.Run("leaves the deadline out when the edition has none", func(t *testing.T) {
		text, _ := rendered(ApplicationReminder(ApplicationReminderParams{To: "ada@example.com", HackathonName: digitalBloom, HackathonURL: hackathonURL}))
		lacks(t, text, "Applications close")
	})

	t.Run("names another hackathon and keeps the DS@GT look", func(t *testing.T) {
		e := ApplicationReminder(ApplicationReminderParams{To: "ada@example.com", HackathonName: "Spring Build Jam", HackathonURL: hackathonURL})
		text, html := rendered(e)

		if e.Subject != "Finish your Spring Build Jam application" {
			t.Errorf("Subject = %q", e.Subject)
		}
		contains(t, text, "DS@GT")
		contains(t, html, "email/club-header.jpg")
		lacks(t, html, "email/digital-bloom-header.jpg")
	})
}

func TestDiscordInTheAcceptanceAndJudgeEmails(t *testing.T) {
	t.Run("lets an accepted hacker join the Discord without confirming first", func(t *testing.T) {
		text, _ := rendered(Acceptance(HackathonParams{To: "ada@example.com", HackathonName: digitalBloom, Host: site}))
		contains(t, text, "Join the Hacklytics Discord from the Hackathon Hub to get your flower role, and confirm you're coming there.")
	})

	t.Run("asks an approved or added judge to accept, says the Discord is required, and points to the portal step", func(t *testing.T) {
		p := HackathonParams{To: "judge@example.com", HackathonName: digitalBloom, Host: site}
		for _, e := range []Email{JudgeApproved(p), JudgeAdded(p)} {
			text, _ := rendered(e)
			contains(t, text,
				"Judging is in person at Georgia Tech in Atlanta, on Sunday only.",
				"We can't pay for travel or lodging. Open the judge portal to accept your spot or tell us you can't make it.",
				"Joining the Hacklytics Discord is required for judges. Schedules and room changes are posted there.",
				"Open the judge portal: https://datasciencegt.org/judge")
			lacks(t, text, "!")
		}
	})
}

func TestVolunteerEmails(t *testing.T) {
	const volunteerURL = "https://datasciencegt.org/hackathons/hacklytics-digital-bloom/volunteer"
	approved := func(mode string) string {
		text, _ := rendered(VolunteerApproved(VolunteerApprovedParams{To: "ada@example.com", HackathonName: digitalBloom, Mode: mode, VolunteerURL: volunteerURL}))
		return text
	}

	t.Run("confirms a Hacklytics volunteer, says the Discord is required and links the portal", func(t *testing.T) {
		e := VolunteerApproved(VolunteerApprovedParams{To: "ada@example.com", HackathonName: digitalBloom, Mode: "in_person", VolunteerURL: volunteerURL})
		text, html := rendered(e)

		if e.Subject != "You're confirmed as a Hacklytics volunteer" {
			t.Errorf("Subject = %q", e.Subject)
		}
		contains(t, text, "It is required for volunteers", "Hacklytics Discord", "Open your volunteer page: "+volunteerURL)
		contains(t, html, `href="`+volunteerURL+`"`, "email/digital-bloom-header.jpg")
		// Calm copy: no exclamation marks, no promise of scanner access.
		if regexp.MustCompile(`(?i)!|scanner`).MatchString(text) {
			t.Errorf("not calm:\n%s", text)
		}
	})

	t.Run("says what their way of helping means: shifts and the venue, mentor channels, or both", func(t *testing.T) {
		inPerson, online, both := approved("in_person"), approved("online"), approved("both")

		contains(t, inPerson, "You'll help in person at the venue.", "Shifts and venue details are shared in the Hacklytics Discord")
		lacks(t, inPerson, "mentor")

		contains(t, online, "You'll help as an online mentor", "The mentor channels in the Hacklytics Discord")
		lacks(t, online, "Shifts and venue details")

		contains(t, both, "You'll help both ways", "Shifts and venue details are shared", "The mentor channels in the Hacklytics Discord")

		// Every one still says the Discord is required, and stays calm.
		for _, text := range []string{inPerson, online, both} {
			contains(t, text, "join the Hacklytics Discord. It is required for volunteers.")
			lacks(t, text, "!")
		}
	})

	t.Run("declines politely and briefly, without a link to anything", func(t *testing.T) {
		e := VolunteerDeclined("ada@example.com", digitalBloom)
		text, html := rendered(e)

		if e.Subject != "Your Hacklytics volunteer application" {
			t.Errorf("Subject = %q", e.Subject)
		}
		contains(t, text, "We can't place you this time.")
		lacks(t, text, "!")
		contains(t, html, "email/digital-bloom-header.jpg")
		lacks(t, html, `<a href="https://datasciencegt.org/hackathons`)
	})

	t.Run("names another hackathon and keeps the DS@GT look", func(t *testing.T) {
		e := VolunteerApproved(VolunteerApprovedParams{To: "ada@example.com", HackathonName: "Spring Build Jam", Mode: "in_person", VolunteerURL: "https://datasciencegt.org/hackathons/spring-build-jam/volunteer"})
		text, html := rendered(e)

		if e.Subject != "You're confirmed as a Spring Build Jam volunteer" {
			t.Errorf("Subject = %q", e.Subject)
		}
		contains(t, text, "join the event Discord")
		contains(t, html, "email/club-header.jpg")
	})
}

func TestEveryEmailAboutAHacklyticsEditionHasItsLook(t *testing.T) {
	for _, name := range []string{digitalBloom, "Spring Build Jam"} {
		want := pick(isHacklytics(name), "email/digital-bloom-header.jpg", "email/club-header.jpg")
		p := HackathonParams{To: "ada@example.com", HackathonName: name}
		for _, e := range []Email{
			Announcement(AnnouncementParams{HackathonName: name, Body: "b"}),
			RegistrationOpen(RegistrationOpenParams{HackathonName: name}),
			JudgeApproved(p), JudgeAdded(p), Acceptance(p),
			JudgingTimesPosted(JudgingTimesPostedParams{HackathonName: name}),
			ResultsPublished(ResultsPublishedParams{HackathonName: name}),
			JudgingClaim(JudgingClaimParams{HackathonName: name}),
		} {
			_, html := rendered(e)
			contains(t, html, want)
		}
	}
}

func TestAnnouncementSplitsTheBodyOnBlankLines(t *testing.T) {
	e := Announcement(AnnouncementParams{To: "ada@example.com", Subject: "s", Heading: "h", Body: "One\nstill one.\n\nTwo.\n\n\n\nThree."})
	want := []string{"One\nstill one.", "Two.", "Three."}
	if len(e.Paragraphs) != len(want) || e.Paragraphs[0] != want[0] || e.Paragraphs[1] != want[1] || e.Paragraphs[2] != want[2] {
		t.Errorf("Paragraphs = %q, want %q", e.Paragraphs, want)
	}
}

func TestSubteamAndProjectEmailsSayWhichTheyAreAbout(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{SubteamApplication(SubteamApplicationParams{SubteamName: "Data Viz", Outcome: "accepted"}).Paragraphs[0], "accepted to the Data Viz subteam."},
		{InitiativeDecision(InitiativeDecisionParams{InitiativeTitle: "Data Viz", Accepted: true, Kind: "application"}).Paragraphs[0], "accepted to the Data Viz project."},
		{the("Mapping Project", "project"), "the Mapping Project"},
		{the("The Sensor Net", "project"), "the Sensor Net project"},
	} {
		contains(t, c.got, c.want)
		lacks(t, c.got, "Project project", "the The")
	}
}
