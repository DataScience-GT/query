package judging

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/fanout"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
)

// maskEmail is a***@domain: enough to tell which address failed without logging it
// whole.
func maskEmail(email string) string {
	local, domain, _ := strings.Cut(email, "@")
	if i := strings.Index(domain, "@"); i >= 0 {
		domain = domain[:i]
	}
	first := ""
	if local != "" {
		first = string([]rune(local)[0])
	}
	return first + "***@" + domain
}

// MemberAddress is a team member's addresses. Listed is the address Devpost listed,
// or the one the portal member signed up with. Account is the portal account's own
// address once the member is linked to one.
type MemberAddress struct {
	Listed  string
	Account *string
}

// UniqueAddresses is one address per person. A linked member is mailed at the
// account they sign in with, since the Devpost address is often not one they read
// here; an unlinked one at the address Devpost listed. Teammates sharing an address,
// or a person listed on two projects, get one message.
func UniqueAddresses(members []MemberAddress) []string {
	var addresses []string
	seen := map[string]bool{}
	for _, m := range members {
		address := m.Listed
		if m.Account != nil {
			address = *m.Account
		}
		address = jstext.Trim(address)
		key := strings.ToLower(address)
		if address == "" || seen[key] {
			continue
		}
		seen[key] = true
		addresses = append(addresses, address)
	}
	return addresses
}

// Notifier sends the notices judging owes people. Both methods are meant to run
// after the change that caused them commits, on a context that outlives the
// request when they run in the background: they log what could not be sent instead
// of returning it, so a failed notice never undoes the change.
type Notifier struct {
	DB   dbq.DBTX
	Mail mail.Sender
	// Origin is the portal origin for the links in the mail (see PortalOrigin).
	Origin string
	// Concurrency is how many sends run at once (fanout.EmailConcurrency).
	Concurrency int
}

// ItineraryPosted tells the teams that have a presentation on the schedule that
// their times and rooms are now on the Judging tab.
func (n *Notifier) ItineraryPosted(ctx context.Context, hackathonID string) {
	hackathon, err := dbq.New(n.DB).JudgingHackathonByID(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	var rows []dbq.JudgingAppointmentTeamAddressesRow
	if err == nil {
		rows, err = dbq.New(n.DB).JudgingAppointmentTeamAddresses(ctx, hackathonID)
	}
	if err != nil {
		slog.Error("judging: itinerary notices failed", "hackathon", hackathonID, "err", err)
		return
	}
	members := make([]MemberAddress, len(rows))
	for i, r := range rows {
		members[i] = MemberAddress{r.ListedEmail, r.AccountEmail}
	}
	n.send(ctx, "itinerary", UniqueAddresses(members), func(to string) mail.Email {
		return mail.JudgingTimesPosted(mail.JudgingTimesPostedParams{To: to, HackathonName: hackathon.Name, HackathonID: hackathonID, Host: n.Origin})
	})
}

// ResultsPublishedBefore says whether this edition's results were published before.
// The placings carry only the current publish, so the audit trail is what remembers
// an earlier one; a republish after a correction must not announce the results
// again. Read it before the new publish is recorded.
func ResultsPublishedBefore(ctx context.Context, db dbq.DBTX, hackathonID string) (bool, error) {
	return dbq.New(db).JudgingResultsPublishedBefore(ctx, hackathonID)
}

// ResultsPublished tells the edition's accepted hackers, and every member of a
// judged project, that the results are on the Results tab. Call it after the first
// publish.
func (n *Notifier) ResultsPublished(ctx context.Context, hackathonID string) {
	q := dbq.New(n.DB)
	hackathon, err := q.JudgingHackathonByID(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	var hackers []string
	var team []dbq.JudgingTeamAddressesRow
	if err == nil {
		hackers, err = q.JudgingAcceptedHackerEmails(ctx, hackathonID)
	}
	if err == nil {
		team, err = q.JudgingTeamAddresses(ctx, hackathonID)
	}
	if err != nil {
		slog.Error("judging: results notices failed", "hackathon", hackathonID, "err", err)
		return
	}
	var members []MemberAddress
	for _, email := range hackers {
		members = append(members, MemberAddress{Listed: email})
	}
	for _, r := range team {
		members = append(members, MemberAddress{r.ListedEmail, r.AccountEmail})
	}
	resultsURL := n.Origin + "/hackathons/" + hackathonID + "?tab=RESULTS"
	n.send(ctx, "results", UniqueAddresses(members), func(to string) mail.Email {
		return mail.ResultsPublished(mail.ResultsPublishedParams{To: to, HackathonName: hackathon.Name, ResultsURL: resultsURL, Host: n.Origin})
	})
}

// send mails every address, a few at a time, and logs each that bounced. Deliberate
// operational logging: it is the only record of which address the provider
// rejected.
func (n *Notifier) send(ctx context.Context, notice string, addresses []string, build func(to string) mail.Email) {
	fanout.ForEach(addresses, n.Concurrency, func(to string, _ int) {
		if err := n.Mail.Send(ctx, build(to)); err != nil {
			slog.Error("judging: notice failed", "notice", notice, "to", maskEmail(to), "err", err)
		}
	}, nil)
}
