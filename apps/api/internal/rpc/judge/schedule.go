package judge

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// approveBudget is the time limit after which a daily run stops starting new
// approvals. The rest go next run.
const approveBudget = 100 * time.Second

// atlantaDate is the calendar day it is in Atlanta at now.
func atlantaDate(now time.Time) pgtype.Date {
	y, m, d := now.In(jstime.Eastern).Date()
	return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
}

// ScheduleApprovals sets or clears the date from which pending judges are
// approved: those named by id, and those whose account has one of the emails. It
// never creates a judge.
func (s *Service) ScheduleApprovals(ctx context.Context, req *connect.Request[queryv1.JudgeServiceScheduleApprovalsRequest]) (*connect.Response[queryv1.JudgeServiceScheduleApprovalsResponse], error) {
	m, q := req.Msg, dbq.New(s.db)
	if len(m.Emails) == 0 && len(m.JudgeIds) == 0 {
		return nil, rpc.Invalid(rpc.Violation{Field: "emails", Message: "Add at least one email"})
	}
	var date pgtype.Date
	if m.Date != "" {
		day, err := time.Parse(time.DateOnly, m.Date)
		if err != nil {
			return nil, rpc.Invalid(rpc.Violation{Field: "date", Message: "Invalid date"})
		}
		if day.Before(atlantaDate(rpc.Now()).Time) {
			return nil, rpc.BadRequest("The date can't be in the past.")
		}
		if err := s.editionRuns(ctx, m.HackathonId, day); err != nil {
			return nil, err
		}
		date = pgtype.Date{Time: day, Valid: true}
	}

	// The addresses as sent, and lowercased to match on.
	var sent, wanted []string
	seen := map[string]bool{}
	for _, email := range m.Emails {
		email = jstext.Trim(email)
		if key := strings.ToLower(email); key != "" && !seen[key] {
			seen[key] = true
			sent, wanted = append(sent, email), append(wanted, key)
		}
	}
	rows, err := q.JudgeScheduleCandidates(ctx, dbq.JudgeScheduleCandidatesParams{HackathonID: m.HackathonId, Ids: m.JudgeIds, Emails: wanted})
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgeServiceScheduleApprovalsResponse{}
	var pending []string
	found := map[string]bool{}
	for _, r := range rows {
		account, typed := strings.ToLower(jstext.Trim(r.AccountEmail)), jstext.Trim(r.Email)
		found[account], found[strings.ToLower(typed)] = true, true
		switch {
		case r.IsActive:
			res.AlreadyApproved++
		// The daily run would pass over these, so they are not reported as dated.
		case date.Valid && (r.Banned || typed == "" || r.CanAttendInPerson != nil && !*r.CanAttendInPerson):
			res.Ineligible++
		// The account's email was proven by signing in. The application's was typed
		// into a form, so a match on it alone is handed back to be confirmed by id.
		case seen[account] || slices.Contains(m.JudgeIds, r.ID):
			pending = append(pending, r.ID)
		default:
			res.DifferentAccount = append(res.DifferentAccount, &queryv1.JudgeServiceDifferentAccount{
				JudgeId: r.ID, Name: r.Name, AccountEmail: r.AccountEmail, ApplicationEmail: typed,
			})
		}
	}
	for i, key := range wanted {
		if !found[key] {
			res.NotFound = append(res.NotFound, sent[i])
		}
	}
	if len(pending) == 0 {
		return connect.NewResponse(res), nil
	}

	n, err := q.JudgeSetApproveOn(ctx, dbq.JudgeSetApproveOnParams{ApproveOn: date, Ids: pending})
	if err != nil {
		return nil, err
	}
	res.Scheduled = rpc.N32(n)
	action := "judge.scheduleApproval"
	if !date.Valid {
		action = "judge.unscheduleApproval"
	}
	// Ids only: no address belongs in the trail.
	s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: action, ResourceID: m.HackathonId, Metadata: map[string]any{"judgeIds": pending}})
	return connect.NewResponse(res), nil
}

// editionRuns refuses a date the daily run would never act on for the edition.
func (s *Service) editionRuns(ctx context.Context, hackathonID string, day time.Time) error {
	h, err := dbq.New(s.db).JudgeEdition(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return rpc.NotFound("Hackathon not found")
	}
	if err != nil {
		return err
	}
	if !slices.Contains(editable, h.Status) || h.EndDate.Before(rpc.Now()) {
		return rpc.BadRequest("This edition is over or not open to judges.")
	}
	// Not the last day either: the edition can end before that day's run.
	if !day.Before(atlantaDate(h.EndDate).Time) {
		return rpc.BadRequest("The date must be before the edition's last day.")
	}
	return nil
}

// ApproveScheduled approves the pending judges whose date has come at now, for the
// daily run, and tells each as SetActive does. c is the cache the RPC services
// read through. It returns how many were approved and how many failed.
func (s *Service) ApproveScheduled(ctx context.Context, c *cache.Cache, now time.Time) (approved, failed int, err error) {
	today := atlantaDate(now)
	due, err := dbq.New(s.db).JudgesDueForApproval(ctx, dbq.JudgesDueForApprovalParams{Today: today, Now: now})
	if err != nil {
		return 0, 0, err
	}
	stopAt := time.Now().Add(approveBudget)
	for _, d := range due {
		if ctx.Err() != nil || !time.Now().Before(stopAt) {
			break
		}
		// There is nowhere to tell them, so they are not approved unseen.
		if !d.HasEmail {
			slog.WarnContext(ctx, "judge: scheduled approval skipped, no email", "judge", d.ID)
			continue
		}
		// A judge once started is finished even if the request is cut off. One send
		// is bounded at a minute, and this bounds the database around it.
		one, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		done, err := s.approveDue(one, c, d.ID, today)
		cancel()
		if err != nil {
			// The id only: the mail server's reply can quote the address.
			slog.ErrorContext(ctx, "judge: scheduled approval failed", "judge", d.ID, "mailLimited", mail.Limited(err))
			failed++
			// Every further send would be refused the same way.
			if mail.Limited(err) {
				break
			}
			continue
		}
		if done {
			approved++
		}
	}
	return approved, failed, nil
}

// approveDue approves one due judge. The claim, the application's status and the
// email are one transaction, so nothing shows until the email has gone and a
// refused one leaves no trace. It reports false with no error for a judge that is
// no longer due: another run, or an organizer, got there first.
func (s *Service) approveDue(ctx context.Context, c *cache.Cache, judgeID string, today pgtype.Date) (bool, error) {
	var userID, hackathonID string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		j, err := q.JudgeClaimScheduled(ctx, dbq.JudgeClaimScheduledParams{ID: judgeID, Today: today, Now: rpc.Now()})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := mirrorApproval(ctx, q, judgeID, j.HackathonID, true); err != nil {
			return err
		}
		userID, hackathonID = j.UserID, j.HackathonID
		err = s.deliver(ctx, q, j.HackathonID, *j.Email, mail.JudgeApproved)
		// It may well have arrived, and trying again could send it twice.
		if errors.Is(err, mail.ErrUnconfirmed) {
			slog.WarnContext(ctx, "judge: approval email unconfirmed", "judge", judgeID)
			return nil
		}
		return err
	})
	if err != nil || userID == "" {
		return false, err
	}
	// Committed. What is left only makes it show sooner, and logs its own failures.
	c.Delete("judge:" + userID + ":" + hackathonID)
	s.approvalMoved(ctx, c, userID)
	return true, nil
}
