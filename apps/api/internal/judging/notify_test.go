// ports: packages/api/src/services/judging/notify.test.ts
package judging_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/mail/mailtest"
)

func TestUniqueAddresses(t *testing.T) {
	t.Parallel()
	got := judging.UniqueAddresses([]judging.MemberAddress{
		{Listed: "ada@devpost.example", Account: ptr("ada@gatech.edu")},
		{Listed: "grace@devpost.example"},
	})
	if want := []string{"ada@gatech.edu", "grace@devpost.example"}; !slices.Equal(got, want) {
		t.Errorf("mails a linked member at their account, an unlinked one at the listed address: got %v", got)
	}

	got = judging.UniqueAddresses([]judging.MemberAddress{
		{Listed: "Ada@Example.com"},
		{Listed: "ada@example.com "},
		{Listed: "other@example.com", Account: ptr("ada@example.com")},
	})
	if want := []string{"Ada@Example.com"}; !slices.Equal(got, want) {
		t.Errorf("sends one message per address regardless of case or project: got %v", got)
	}

	if got := judging.UniqueAddresses([]judging.MemberAddress{{Listed: "  "}}); len(got) != 0 {
		t.Errorf("skips members with no address: got %v", got)
	}
}

// noticeWorld is an edition with three projects: two with an appointment and one
// without, one pulled, and a hacker in each registration state.
func noticeWorld(t *testing.T) (*world, string, *mailtest.Outbox, *judging.Notifier) {
	w := newWorld(t)
	hackathon := w.hackathon()
	w.exec(`UPDATE hackathon SET name = 'Hacklytics 2027' WHERE id = $1`, hackathon)
	challenge := w.challenge(hackathon, "General", "scheduled", nil)
	room := w.room(hackathon, challenge, "Room 1")
	schedule := w.id(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end) VALUES ($1, now(), now() + interval '1 day') RETURNING id`, hackathon)

	ada := w.user("ada")
	scheduled, other, pulled := w.entry(hackathon, "Tide Pool", 2), w.entry(hackathon, "Reef", 2), w.entry(hackathon, "Pulled", 1)
	for _, e := range []string{scheduled, pulled} {
		w.exec(`INSERT INTO judging_appointment (schedule_id, hackathon_id, entry_id, challenge_id, room_id, starts_at, deadline_at, ends_at)
			VALUES ($1, $2, $3, $4, $5, now(), now() + interval '8 minutes', now() + interval '10 minutes')`, schedule, hackathon, e, challenge, room)
	}
	w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, pulled)
	// Ada is linked, so she is mailed at her account; her Devpost address is not used.
	w.member(hackathon, scheduled, "Ada", "ada@devpost.example", &ada)
	w.member(hackathon, scheduled, "Grace", "Grace@Devpost.example", nil)
	w.member(hackathon, other, "Hal", "hal@devpost.example", nil)
	w.member(hackathon, pulled, "Gone", "gone@devpost.example", nil)

	for status, email := range map[string]string{"approved": "approved", "checked_in": "arrived", "pending": "pending", "rejected": "rejected"} {
		id := w.user(email)
		w.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status) VALUES ($1, $2, $3)`, hackathon, id, status)
	}
	outbox := &mailtest.Outbox{}
	return w, hackathon, outbox, &judging.Notifier{DB: w.pool, Mail: outbox, Origin: "https://portal.example.org", Concurrency: 2}
}

func recipients(o *mailtest.Outbox) []string {
	var to []string
	for _, e := range o.Sent() {
		to = append(to, e.To)
	}
	slices.Sort(to)
	return to
}

func TestNotifyItineraryPosted(t *testing.T) {
	t.Parallel()
	_, hackathon, outbox, n := noticeWorld(t)
	n.ItineraryPosted(t.Context(), hackathon)

	if want := []string{"Grace@Devpost.example", "ada@example.test"}; !slices.Equal(recipients(outbox), want) {
		t.Errorf("one notice per person on a project with an appointment, at their account when linked: got %v", recipients(outbox))
	}
	want := mail.JudgingTimesPosted(mail.JudgingTimesPostedParams{To: "ada@example.test", HackathonName: "Hacklytics 2027", HackathonID: hackathon, Host: "https://portal.example.org"})
	for _, e := range outbox.Sent() {
		if e.To == "ada@example.test" && !reflect.DeepEqual(e, want) {
			t.Errorf("the template:\n got %+v\nwant %+v", e, want)
		}
	}
}

func TestNotifyResultsPublished(t *testing.T) {
	t.Parallel()
	_, hackathon, outbox, n := noticeWorld(t)
	n.ResultsPublished(t.Context(), hackathon)

	// Accepted and checked-in hackers, and every member of a live project; Ada once.
	want := []string{"Grace@Devpost.example", "ada@example.test", "approved@example.test", "arrived@example.test", "hal@devpost.example"}
	if !slices.Equal(recipients(outbox), want) {
		t.Errorf("got %v, want %v", recipients(outbox), want)
	}
	wantMail := mail.ResultsPublished(mail.ResultsPublishedParams{
		To: "hal@devpost.example", HackathonName: "Hacklytics 2027",
		ResultsURL: "https://portal.example.org/hackathons/" + hackathon + "?tab=RESULTS", Host: "https://portal.example.org",
	})
	for _, e := range outbox.Sent() {
		if e.To == "hal@devpost.example" && !reflect.DeepEqual(e, wantMail) {
			t.Errorf("the template:\n got %+v\nwant %+v", e, wantMail)
		}
	}
}

func TestNoticesGoOnPastABouncedAddress(t *testing.T) {
	t.Parallel()
	_, hackathon, outbox, n := noticeWorld(t)
	outbox.Fail = func(e mail.Email) error {
		if strings.HasPrefix(e.To, "ada@") {
			return errors.New("550 mailbox unavailable")
		}
		return nil
	}
	n.ItineraryPosted(t.Context(), hackathon)
	if want := []string{"Grace@Devpost.example"}; !slices.Equal(recipients(outbox), want) {
		t.Errorf("the rest still go: got %v", recipients(outbox))
	}
}

func TestNoticesForAMissingEditionSendNothing(t *testing.T) {
	t.Parallel()
	_, _, outbox, n := noticeWorld(t)
	n.ItineraryPosted(t.Context(), "6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b")
	n.ResultsPublished(t.Context(), "6f1d2c3b-4a5e-4f60-8a7b-9c0d1e2f3a4b")
	if got := outbox.Sent(); len(got) != 0 {
		t.Errorf("sent %v", got)
	}
}

func TestResultsPublishedBefore(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	hackathon := w.hackathon()
	if before, err := judging.ResultsPublishedBefore(t.Context(), w.pool, hackathon); err != nil || before {
		t.Errorf("nothing published yet: %v, %v", before, err)
	}
	// Another edition's publish, and another action on this one, do not count.
	w.exec(`INSERT INTO audit_logs (action, resource_id) VALUES ('judging.results.publish', $1), ('judging.results.unpublish', $2)`, w.hackathon(), hackathon)
	if before, _ := judging.ResultsPublishedBefore(t.Context(), w.pool, hackathon); before {
		t.Error("only this edition's publish counts")
	}
	w.exec(`INSERT INTO audit_logs (action, resource_id) VALUES ('judging.results.publish', $1)`, hackathon)
	if before, err := judging.ResultsPublishedBefore(t.Context(), w.pool, hackathon); err != nil || !before {
		t.Errorf("an earlier publish is remembered: %v, %v", before, err)
	}
}
