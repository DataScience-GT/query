// ports: packages/auth/src/email.test.ts
package mail

import (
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

func TestTheHacklyticsLookEscapesTheHackathonName(t *testing.T) {
	_, html := rendered(Acceptance(HackathonParams{To: "ada@example.com", HackathonName: "Hacklytics <b>2030</b>"}))
	contains(t, html, "Hacklytics &lt;b&gt;2030&lt;/b&gt;")
	lacks(t, html, "<b>2030</b>")
}

func TestAnApplicationReminderGivesTheDeadlineAsItsAtlantaDate(t *testing.T) {
	p := ApplicationReminderParams{To: "ada@example.com", HackathonName: digitalBloom, HackathonURL: site + "/hackathons/abc"}
	text, _ := rendered(ApplicationReminder(p))
	lacks(t, text, "Applications close")

	// Late evening in Atlanta is already the next day in UTC.
	p.Deadline = new(time.Date(2030, 3, 16, 2, 30, 0, 0, time.UTC))
	text, _ = rendered(ApplicationReminder(p))
	contains(t, text, "Applications close March 15.")
}

func TestAVolunteerIsToldWhatTheirWayOfHelpingMeans(t *testing.T) {
	approved := func(mode string) string {
		text, _ := rendered(VolunteerApproved(VolunteerApprovedParams{To: "ada@example.com", HackathonName: digitalBloom, Mode: mode}))
		return text
	}
	inPerson, online, both := approved("in_person"), approved("online"), approved("both")

	contains(t, inPerson, "in person at the venue", "Shifts and venue details")
	lacks(t, inPerson, "mentor")
	contains(t, online, "online mentor", "mentor channels")
	lacks(t, online, "Shifts and venue details")
	contains(t, both, "Shifts and venue details", "mentor channels")
}

// The other templates' links are followed by the tests of whatever sends them.
func TestLinksNoSenderTestFollows(t *testing.T) {
	for _, c := range []struct {
		e    Email
		want string
	}{
		{JudgingTimesPosted(JudgingTimesPostedParams{HackathonName: digitalBloom, HackathonID: "abc"}), site + "/hackathons/abc?tab=JUDGING"},
		{InitiativeDecision(InitiativeDecisionParams{InitiativeTitle: "Data Viz", Accepted: true, Kind: "application"}), site + "/initiatives"},
		{SubteamApplication(SubteamApplicationParams{SubteamName: "Data Viz", Outcome: "accepted"}), site + "/subteams"},
		{ResultsPublished(ResultsPublishedParams{HackathonName: digitalBloom}), site + "/hackathons"},
	} {
		if c.e.CTAURL != c.want {
			t.Errorf("%q links to %s, want %s", c.e.Subject, c.e.CTAURL, c.want)
		}
	}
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
		{InitiativeDecision(InitiativeDecisionParams{InitiativeTitle: "Data Viz", Kind: "application"}).Paragraphs[0], "was not accepted this time"},
		{InitiativeDecision(InitiativeDecisionParams{InitiativeTitle: "Data Viz", Kind: "proposal"}).Paragraphs[0], "was not taken forward"},
		{the("Mapping Project", "project"), "the Mapping Project"},
		{the("The Sensor Net", "project"), "the Sensor Net project"},
	} {
		contains(t, c.got, c.want)
		lacks(t, c.got, "Project project", "the The")
	}
}
