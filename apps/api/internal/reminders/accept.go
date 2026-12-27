package reminders

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
)

const (
	// AcceptBatch is the most reminders to accept a spot one run mails, judges and
	// hackers together: the mail account is shared with sign-in codes.
	AcceptBatch = 100
	// acceptEvery is the gap between two reminders to one person: a week, less half
	// a day so that a daily run starting earlier than last week's, by a moment or
	// by the hour of the spring clock change, still counts.
	acceptEvery = 7*24*time.Hour - 12*time.Hour
	// acceptMost is how many one approval earns.
	acceptMost = 4
	// acceptBudget bounds a run, and releaseBudget giving back the claims after it.
	acceptBudget  = time.Minute
	releaseBudget = 10 * time.Second
)

// spot is one claimed reminder: who, the mail, and how to give the claim back.
type spot struct {
	kind, id string
	mail     mail.Email
	release  func(context.Context) error
}

// SendAcceptance reminds approved judges who have not accepted their spot, then
// accepted hackers who have not confirmed theirs: first three days after they
// were approved, then weekly, at most four times.
//
// Each is claimed by one UPDATE before its mail is sent, so overlapping or
// repeated runs never mail twice, and a crash in between loses one reminder. A
// mail the provider refuses gives its claim back. One sent with no reply keeps
// it, and so does one to an address the server says is no good, which uses up its
// tries. An out-of-quota answer, a failure that is the account's rather than the
// address's, or the end of the time budget stops the run, and the rest wait for
// the next.
func SendAcceptance(ctx context.Context, pool *pgxpool.Pool, sender mail.Sender, now time.Time) (Run, error) {
	ctx, cancel := context.WithTimeout(ctx, acceptBudget)
	defer cancel()
	now = jstime.Millis(now)
	q := dbq.New(pool)

	var (
		claimed, sent, rejected atomic.Int32
		stop                    atomic.Bool
		mu                      sync.Mutex
		refused                 []*spot
		failure                 error
	)
	fanout.ForEach(make([]struct{}, AcceptBatch), width, func(struct{}, int) {
		s, err := claimSpot(ctx, q, now)
		if err != nil || s == nil {
			stop.Store(true)
			// Running out of time is how a run ends, not a failure of it.
			if err != nil && ctx.Err() == nil {
				mu.Lock()
				failure = err
				mu.Unlock()
			}
			return
		}
		claimed.Add(1)
		err = sender.Send(ctx, s.mail)
		if err == nil || errors.Is(err, mail.ErrUnconfirmed) {
			sent.Add(1)
			return
		}
		// The id only: the mail server's reply can quote the address.
		slog.WarnContext(ctx, "reminders: spot reminder not sent", s.kind, s.id, "mailLimited", mail.Limited(err), "rejected", mail.Rejected(err))
		if mail.Rejected(err) {
			rejected.Add(1)
			return
		}
		// The next send would fail the same way.
		if mail.Limited(err) || mail.AccountWide(err) {
			stop.Store(true)
		}
		mu.Lock()
		refused = append(refused, s)
		mu.Unlock()
	}, func() bool { return stop.Load() || ctx.Err() != nil })

	run := Run{Claimed: int(claimed.Load()), Sent: int(sent.Load()), Failed: int(rejected.Load()) + len(refused)}
	// Released after the sends, so this run does not take one of them again, and
	// not cancelled with the request, or a run cut short would lose them.
	release, done := context.WithTimeout(context.WithoutCancel(ctx), releaseBudget)
	defer done()
	for _, s := range refused {
		failure = errors.Join(failure, s.release(release))
	}
	return run, failure
}

// claimSpot takes the next reminder due, a judge's while there is one, and nil
// when nobody is left.
func claimSpot(ctx context.Context, q *dbq.Queries, now time.Time) (*spot, error) {
	approvedBy, remindedBy := now.Add(-after), now.Add(-acceptEvery)

	j, err := q.SpotReminderClaimJudge(ctx, dbq.SpotReminderClaimJudgeParams{Now: now, ApprovedBy: approvedBy, RemindedBy: remindedBy, Most: acceptMost})
	if err == nil {
		return &spot{
			kind: "judge", id: j.ID,
			mail: mail.JudgeSpotReminder(mail.HackathonParams{To: j.Email, HackathonName: j.HackathonName, Host: siteOrigin}),
			release: func(ctx context.Context) error {
				return q.SpotReminderReleaseJudge(ctx, dbq.SpotReminderReleaseJudgeParams{ID: j.ID, Now: now, WasAt: j.WasAt, WasCount: j.WasCount})
			},
		}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	p, err := q.SpotReminderClaimHacker(ctx, dbq.SpotReminderClaimHackerParams{Now: now, ApprovedBy: approvedBy, RemindedBy: remindedBy, Most: acceptMost})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &spot{
		kind: "participant", id: p.ID,
		mail: mail.AttendanceReminder(mail.AttendanceReminderParams{To: p.Email, HackathonName: p.HackathonName, HackathonURL: siteOrigin + "/hackathons/" + p.HackathonID}),
		release: func(ctx context.Context) error {
			return q.SpotReminderReleaseHacker(ctx, dbq.SpotReminderReleaseHackerParams{ID: p.ID, Now: now, WasAt: p.WasAt, WasCount: p.WasCount})
		},
	}, nil
}
