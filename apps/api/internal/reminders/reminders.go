// Package reminders is the mail that chases people. The weekly nudge to finish a
// hackathon application (this file): one email to each person who started one,
// stopped, and has not touched it for three days; the cron route runs it on
// Mondays. The reminders to accept a spot (accept.go) run daily.
package reminders

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
)

const (
	// after is how long a draft sits untouched before its owner is nudged.
	after = 3 * 24 * time.Hour
	// Batch is the most reminders one run sends. The mail account behind this is
	// shared with sign-in codes and acceptances and caps out near 500 a day, and a
	// draft left over from one run is picked up by the next.
	Batch = 100
	// width is how many are mailed at once. The mailer pools its connections; this
	// keeps a run well inside a request.
	width = 10
	// siteOrigin is SITE_ORIGIN of packages/core: the link in the mail is always to
	// the production site, whatever origin this process is configured with.
	siteOrigin = "https://datasciencegt.org"
)

// Run is what one run did.
type Run struct {
	// Claimed is the reminders this run took the right to mail.
	Claimed int
	Sent    int
	// Failed is the mails the provider refused. Their claim is released, so the
	// next run tries them again, but for an address a reminder to accept a spot
	// finds no good (accept.go).
	Failed int
}

// Send mails one reminder to each person who started an application, stopped, and
// has not touched it for three days.
//
// A draft qualifies when it was last saved at or before now minus three days, has
// not been mailed, and its edition is still open with the deadline ahead. The
// owner must have no application for that edition, no judge row for it (they
// could not apply) and no ban.
//
// At most once per draft, and safe to run twice at the same time. The claim is a
// single UPDATE that stamps reminder_sent_at where it is still null, and only the
// rows that UPDATE returns are mailed, so a second run finds them taken. The stamp
// comes before the mail on purpose: a crash in between loses one reminder, where
// the other order could send it twice. A mail the provider refuses has its stamp
// cleared again, so an outage costs a week, not the reminder. Editing a draft
// afterwards does not clear the stamp.
func Send(ctx context.Context, pool *pgxpool.Pool, sender mail.Sender, now time.Time) (Run, error) {
	now = jstime.Millis(now)
	q := dbq.New(pool)
	claimed, err := q.RemindersClaim(ctx, dbq.RemindersClaimParams{Now: &now, Cutoff: now.Add(-after), Batch: Batch})
	if err != nil || len(claimed) == 0 {
		return Run{}, err
	}
	recipients, err := q.RemindersRecipients(ctx, claimed)
	if err != nil {
		return Run{Claimed: len(claimed)}, err
	}

	var (
		sent    atomic.Int32
		mu      sync.Mutex
		refused []string
	)
	fanout.ForEach(recipients, width, func(r dbq.RemindersRecipientsRow, _ int) {
		err := sender.Send(ctx, mail.ApplicationReminder(mail.ApplicationReminderParams{
			To: r.Email, HackathonName: r.HackathonName, HackathonURL: siteOrigin + "/hackathons/" + r.HackathonID, Deadline: r.Deadline,
		}))
		if err == nil {
			sent.Add(1)
			return
		}
		mu.Lock()
		refused = append(refused, r.ID)
		mu.Unlock()
	}, nil)

	run := Run{Claimed: len(claimed), Sent: int(sent.Load()), Failed: len(refused)}
	if len(refused) == 0 {
		return run, nil
	}
	// Only our own stamp: a run that has since claimed one of these keeps its. Not
	// cancelled with the request, or a run that was cut short would lose the
	// reminders it had not reached.
	return run, q.RemindersRelease(context.WithoutCancel(ctx), dbq.RemindersReleaseParams{Ids: refused, Now: &now})
}
