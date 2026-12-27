package mail

import (
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // the reminder's deadline is read in the venue's zone, which a minimal image does not ship
)

// The constants of packages/core the templates read.
const (
	siteOrigin = "https://datasciencegt.org"
	venueTZ    = "America/New_York"
)

var venue = func() *time.Location {
	loc, err := time.LoadLocation(venueTZ)
	if err != nil {
		panic(err) // time/tzdata is linked in, so the zone is always there
	}
	return loc
}()

// Email is one message in the shape every template shares, as TransactionalEmail
// is in packages/auth/src/email.ts. Paragraphs are plain text, always: each is
// escaped and wrapped when the message is built, so no template can turn a name
// or an organiser's compose box into markup in thousands of inboxes. A template
// that needs a link says so with CTAURL, not by writing an anchor.
type Email struct {
	To, Subject, Heading string
	Paragraphs           []string
	CTALabel, CTAURL     string
	// Hacklytics renders the Hacklytics look; otherwise the DS@GT one.
	Hacklytics bool
}

// isHacklytics is /^hacklytics/i.test(name): a Hacklytics edition gets the
// event's own look.
func isHacklytics(name string) bool {
	return len(name) >= 10 && strings.EqualFold(name[:10], "hacklytics")
}

// or is `value ?? fallback` for a string where empty means absent.
func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// pick is the Hacklytics wording when the edition is one and the other
// otherwise.
func pick(hacklytics bool, ifHacklytics, otherwise string) string {
	if hacklytics {
		return ifHacklytics
	}
	return otherwise
}

// the names a subteam or project and says which it is: "the Data Viz subteam". A
// name that already starts with "the" or ends in the word does not get it twice.
func the(name, kind string) string {
	if len(name) > 4 && strings.EqualFold(name[:4], "the ") {
		name = name[4:]
	}
	if strings.HasSuffix(strings.ToLower(name), " "+kind) {
		return "the " + name
	}
	return "the " + name + " " + kind
}

var blankLines = regexp.MustCompile(`\n{2,}`)

// AnnouncementParams is one announcement to one recipient. Body is plain text
// written by an organiser, split on blank lines into paragraphs.
type AnnouncementParams struct {
	To, HackathonName, Subject, Heading, Body string
	CTALabel, CTAURL                          string
}

func Announcement(p AnnouncementParams) Email {
	return Email{
		To: p.To, Subject: p.Subject, Heading: p.Heading,
		Paragraphs: blankLines.Split(p.Body, -1),
		CTALabel:   p.CTALabel, CTAURL: p.CTAURL,
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// RegistrationOpenParams: registration has opened on an edition the recipient
// asked to hear about. RegisterURL is empty for the Hacklytics page.
type RegistrationOpenParams struct {
	To, HackathonName, RegisterURL string
}

func RegistrationOpen(p RegistrationOpenParams) Email {
	return Email{
		To:      p.To,
		Subject: "Registration is open for " + p.HackathonName,
		Heading: "Registration is open",
		Paragraphs: []string{
			"You asked to hear when " + p.HackathonName + " opened. It just did.",
			"Spots are limited and applications are reviewed as they arrive, so it is worth registering early.",
		},
		CTALabel:   "Register now",
		CTAURL:     or(p.RegisterURL, siteOrigin+"/hacklytics"),
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// HackathonParams is what the messages about one hackathon to one person share.
// Host is empty for the site's own origin.
type HackathonParams struct {
	To, HackathonName, Host string
}

// JudgeApproved is a judge's application approved.
func JudgeApproved(p HackathonParams) Email {
	return Email{
		To:      p.To,
		Subject: "Accept your spot as a judge for " + p.HackathonName,
		Heading: "Accept your spot as a judge",
		Paragraphs: []string{
			"Your application to judge " + p.HackathonName + " has been approved.",
			"Judging is in person at Georgia Tech in Atlanta, on Sunday only. You're welcome to join us earlier in the weekend, but nothing is scheduled for judges before Sunday.",
			"We can't pay for travel or lodging. Open the judge portal to accept your spot or tell us you can't make it.",
			"Joining the Hacklytics Discord is required for judges. Schedules and room changes are posted there. Use the Join the Hacklytics Discord step in the judge portal.",
			"Club judges: sign in on your phone before you scan the code at your room or table, so your scores count under your account.",
			"On the day, scan the QR code at your judging room or table to take your seat, then score each project as it presents.",
		},
		CTALabel:   "Open the judge portal",
		CTAURL:     or(p.Host, siteOrigin) + "/judge",
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// JudgeSpotReminder chases an approved judge who has not accepted their spot.
func JudgeSpotReminder(p HackathonParams) Email {
	return Email{
		To:      p.To,
		Subject: "Reminder: accept your spot as a judge for " + p.HackathonName,
		Heading: "Accept your spot as a judge",
		Paragraphs: []string{
			"You're approved to judge " + p.HackathonName + ", but you haven't accepted your spot yet.",
			"Please open the judge portal to accept it or tell us you can't make it.",
		},
		CTALabel:   "Open the judge portal",
		CTAURL:     or(p.Host, siteOrigin) + "/judge",
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

type AttendanceReminderParams struct {
	To, HackathonName, HackathonURL string
}

// AttendanceReminder chases an accepted hacker who has not confirmed. Its page
// has the confirm button, and withdrawing the registration is the way to say no.
func AttendanceReminder(p AttendanceReminderParams) Email {
	return Email{
		To:      p.To,
		Subject: "Reminder: confirm your spot at " + p.HackathonName,
		Heading: "Confirm your spot",
		Paragraphs: []string{
			"You're accepted to " + p.HackathonName + ", but you haven't confirmed that you're coming.",
			"Please confirm, or withdraw your registration if you can't make it.",
		},
		CTALabel: "Confirm your spot", CTAURL: p.HackathonURL,
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// JudgeAdded is for someone an organiser added as a judge, so there was no
// application to approve. Reusing the approval copy would thank them for one
// they never made.
func JudgeAdded(p HackathonParams) Email {
	return Email{
		To:      p.To,
		Subject: "You've been added as a judge for " + p.HackathonName,
		Heading: "You've been added as a judge",
		Paragraphs: []string{
			"An organizer added you as a judge for " + p.HackathonName + ". There is nothing to apply for or wait on.",
			"Judging is in person at Georgia Tech in Atlanta, on Sunday only. You're welcome to join us earlier in the weekend, but nothing is scheduled for judges before Sunday.",
			"We can't pay for travel or lodging. Open the judge portal to accept your spot or tell us you can't make it.",
			"Joining the Hacklytics Discord is required for judges. Schedules and room changes are posted there. Use the Join the Hacklytics Discord step in the judge portal.",
			"Sign in on your phone before you scan the code at your room or table, so your scores count under your account.",
			"On the day, scan the QR code at your judging room or table to take your seat, then score each project as it presents.",
		},
		CTALabel:   "Open the judge portal",
		CTAURL:     or(p.Host, siteOrigin) + "/judge",
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// JudgingTimesPostedParams: the judging itinerary went live.
type JudgingTimesPostedParams struct {
	To, HackathonName, HackathonID, Host string
}

func JudgingTimesPosted(p JudgingTimesPostedParams) Email {
	return Email{
		To:      p.To,
		Subject: "Your judging times are posted for " + p.HackathonName,
		Heading: "Your judging times are posted",
		Paragraphs: []string{
			"Where and when your project presents at " + p.HackathonName + " is now on the Judging tab.",
			"If the tab asks you to claim your place on the project, do that first and your times appear.",
			"Check it before you head to your room or table, and be there a few minutes early.",
		},
		CTALabel:   "See your judging times",
		CTAURL:     or(p.Host, siteOrigin) + "/hackathons/" + p.HackathonID + "?tab=JUDGING",
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// InitiativeDecisionParams: a decision on an application to join an initiative,
// or on a proposal to run one. Kind is "application" or "proposal".
type InitiativeDecisionParams struct {
	To, InitiativeTitle string
	Accepted            bool
	Kind, Note          string
}

func InitiativeDecision(p InitiativeDecisionParams) Email {
	name := the(p.InitiativeTitle, "project")
	proposal := p.Kind == "proposal"
	subject := "An update on " + name
	if p.Accepted {
		subject = "You're in: " + name
	}

	var paragraphs []string
	switch {
	case p.Accepted && proposal:
		paragraphs = []string{"Your proposal for " + name + " was approved. You can now set it up and open it for applications."}
	case p.Accepted:
		paragraphs = []string{"You've been accepted to " + name + ". Your leader will be in touch with what happens next."}
	case proposal:
		paragraphs = []string{"Your proposal for " + name + " was not taken forward this time."}
	default:
		paragraphs = []string{
			"Your application to " + name + " was not accepted this time.",
			"Other projects are open, and applying again later is welcome.",
		}
	}
	if p.Note != "" {
		paragraphs = append(paragraphs, p.Note)
	}

	e := Email{
		To: p.To, Subject: subject, Paragraphs: paragraphs,
		Heading:  pick(p.Accepted, "Good news", "An update"),
		CTALabel: "See projects", CTAURL: siteOrigin + "/initiatives",
	}
	if p.Accepted && proposal {
		e.CTALabel, e.CTAURL = "Open your project", siteOrigin+"/lead"
	}
	return e
}

// SubteamApplicationParams: an application to join a subteam, received,
// accepted or turned down. The receipt exists because an application nobody
// acknowledges reads as lost. Outcome is "received", "accepted" or "rejected".
type SubteamApplicationParams struct {
	To, SubteamName, Outcome, Note string
}

func SubteamApplication(p SubteamApplicationParams) Email {
	name := the(p.SubteamName, "subteam")
	var subject, heading string
	var paragraphs []string
	switch p.Outcome {
	case "received":
		subject, heading = "We got your application to "+name, "Application received"
		paragraphs = []string{
			"Your application to " + name + " is in. An organizer will review it and you will hear back by email.",
			"You can check its status, or withdraw it while it is waiting, from the subteams page.",
		}
	case "accepted":
		subject, heading = "You're in: "+name, "Good news"
		paragraphs = []string{"You've been accepted to " + name + ". An organizer will be in touch with what happens next."}
	default:
		subject, heading = "An update on "+name, "An update"
		paragraphs = []string{
			"Your application to " + name + " was not accepted this time.",
			"Applying again later is welcome.",
		}
	}
	if p.Note != "" {
		paragraphs = append(paragraphs, p.Note)
	}
	return Email{
		To: p.To, Subject: subject, Heading: heading, Paragraphs: paragraphs,
		CTALabel: "See subteams", CTAURL: siteOrigin + "/subteams",
	}
}

// ResultsPublishedParams: results are published and public. ResultsURL and
// Host are empty for the hackathons page of the site.
type ResultsPublishedParams struct {
	To, HackathonName, ResultsURL, Host string
}

func ResultsPublished(p ResultsPublishedParams) Email {
	return Email{
		To:      p.To,
		Subject: p.HackathonName + " results are live",
		Heading: "Results are live",
		Paragraphs: []string{
			"The judging for " + p.HackathonName + " is finished and the results are published.",
			"Thank you for building with us.",
		},
		CTALabel:   "See the results",
		CTAURL:     or(p.ResultsURL, or(p.Host, siteOrigin)+"/hackathons"),
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// JudgingClaimParams: a link that attaches a judged project to the recipient's
// portal account. Devpost lists the address someone signed up there with, which
// is often not the one they sign in with here, so matching on email alone
// strands them. InvitedBy is the teammate who added them, when Devpost did not
// list them.
type JudgingClaimParams struct {
	To, HackathonName, ProjectTitle, ClaimURL, InvitedBy string
}

func JudgingClaim(p JudgingClaimParams) Email {
	intro := p.ProjectTitle + " is entered for judging at " + p.HackathonName + ", and you are listed on its team."
	if p.InvitedBy != "" {
		intro = p.InvitedBy + " added you to " + p.ProjectTitle + " for judging at " + p.HackathonName + "."
	}
	return Email{
		To:      p.To,
		Subject: "Claim your place on " + p.ProjectTitle,
		Heading: "Claim your project",
		Paragraphs: []string{
			intro,
			"Open the link while signed in to the portal account you checked in with. Where and when you present, and your feedback, then appear on the Judging tab.",
			"The link works once and stops working when the event ends.",
		},
		CTALabel:   "Claim your place",
		CTAURL:     p.ClaimURL,
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// ApplicationReminderParams: sent once, on the first Monday at least three days
// after somebody last touched an application they never submitted. The only
// message here that nobody asked for, so it is short, says plainly that nothing
// is lost, and tells them they can ignore it. HackathonURL is the edition's page
// in the portal, where the form reopens on their draft. Deadline is when
// applications close, if the edition has one.
type ApplicationReminderParams struct {
	To, HackathonName, HackathonURL string
	Deadline                        *time.Time
}

func ApplicationReminder(p ApplicationReminderParams) Email {
	hacklytics := isHacklytics(p.HackathonName)
	paragraphs := []string{
		"You started your " + p.HackathonName + " application but haven't sent it yet. Your answers are saved, so you can pick up where you left off.",
	}
	if p.Deadline != nil {
		paragraphs = append(paragraphs, "Applications close "+p.Deadline.In(venue).Format("January 2")+".")
	}
	paragraphs = append(paragraphs,
		"If you've changed your mind, ignore this email. We won't send another reminder.",
		pick(hacklytics, "Hacklytics team", "DS@GT"),
	)
	return Email{
		To:         p.To,
		Subject:    pick(hacklytics, "Finish your Hacklytics application", "Finish your "+p.HackathonName+" application"),
		Heading:    "Finish your application",
		Paragraphs: paragraphs,
		CTALabel:   "Finish your application", CTAURL: p.HackathonURL,
		Hacklytics: hacklytics,
	}
}

// Acceptance is an applicant accepted.
func Acceptance(p HackathonParams) Email {
	return Email{
		To:      p.To,
		Subject: "You're accepted to " + p.HackathonName + "!",
		Heading: "You're accepted!",
		Paragraphs: []string{
			"Congratulations! You have been accepted to participate in " + p.HackathonName + ".",
			"Head over to the Hackathon Hub to view the event details, find a team, and get ready to build.",
			"Join the Hacklytics Discord from the Hackathon Hub to get your flower role, and confirm you're coming there.",
		},
		CTALabel: "Go to Hackathon Hub", CTAURL: or(p.Host, siteOrigin) + "/hackathons",
		Hacklytics: isHacklytics(p.HackathonName),
	}
}

// VolunteerApprovedParams: a volunteer application was approved. Calm and
// specific: what is confirmed, what their way of helping means, what to do next,
// and where to change plans. Approving does not give check-in scanner access, so
// the mail does not promise it. Mode is how they offered to help: "in_person",
// "online" or "both". VolunteerURL is the edition's volunteer page in the portal.
type VolunteerApprovedParams struct {
	To, HackathonName, Mode, VolunteerURL string
}

func VolunteerApproved(p VolunteerApprovedParams) Email {
	hacklytics := isHacklytics(p.HackathonName)
	discord := pick(hacklytics, "Hacklytics", "event")
	inPerson := "Shifts and venue details are shared in the " + discord + " Discord before the weekend."
	mentoring := "The mentor channels in the " + discord + " Discord are where hackers' questions come in."
	meaning := map[string]string{
		"in_person": "You'll help in person at the venue. " + inPerson,
		"online":    "You'll help as an online mentor, answering hackers' questions from wherever you are. " + mentoring,
		"both":      "You'll help both ways: in person at the venue and as an online mentor. " + inPerson + " " + mentoring,
	}[p.Mode]
	title := "You're confirmed as a " + pick(hacklytics, "Hacklytics", p.HackathonName) + " volunteer"
	return Email{
		To: p.To, Subject: title, Heading: title,
		Paragraphs: []string{
			"An organizer approved your application to volunteer at " + p.HackathonName + ". Thank you for giving the weekend your time.",
			meaning,
			"Next, join the " + discord + " Discord. It is required for volunteers.",
			"Your application stays in the portal with the times you offered. If your plans change, withdraw there so organizers can plan around you.",
			pick(hacklytics, "Hacklytics team", "DS@GT"),
		},
		CTALabel: "Open your volunteer page", CTAURL: p.VolunteerURL,
		Hacklytics: hacklytics,
	}
}

// VolunteerDeclined is a volunteer application declined. Short, and without a
// reason: the roster follows the roles and times the event needs, which is not a
// verdict on the person.
func VolunteerDeclined(to, hackathonName string) Email {
	hacklytics := isHacklytics(hackathonName)
	return Email{
		To:      to,
		Subject: "Your " + pick(hacklytics, "Hacklytics", hackathonName) + " volunteer application",
		Heading: "About your volunteer application",
		Paragraphs: []string{
			"Thank you for offering to volunteer at " + hackathonName + ". We can't place you this time.",
			"Shifts follow the roles and times the weekend needs, so a decline says little about you.",
			pick(hacklytics, "Hacklytics team", "DS@GT"),
		},
		Hacklytics: hacklytics,
	}
}
