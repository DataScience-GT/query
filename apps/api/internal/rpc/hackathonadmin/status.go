package hackathonadmin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/team"
)

// UpdateParticipantStatus moves one applicant.
func (s *Service) UpdateParticipantStatus(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceUpdateParticipantStatusRequest]) (*connect.Response[queryv1.HackathonAdminServiceUpdateParticipantStatusResponse], error) {
	m := req.Msg
	participant, err := dbq.New(s.pool).ParticipantForStatus(ctx, dbq.ParticipantForStatusParams{ID: m.ParticipantId, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Participant not found")
	}
	if err != nil {
		return nil, err
	}

	if participant.Banned && seats(m.Status) {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, "This account is banned from hackathons.")
	}

	// checked_in is reachable from approved and nowhere else. Submitting a project
	// requires it, so it is an authorisation state: setting it on somebody still
	// pending hands them the event with no review. Refused rather than silently
	// allowed, because the remedy is one click.
	if m.Status == "checked_in" && !seats(participant.RegistrationStatus) {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, fmt.Sprintf("This applicant is %s. Accept them first — checking somebody in also lets them submit a project.", participant.RegistrationStatus))
	}

	var rosters []string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if m.Status == "rejected" {
			if _, err := q.TeamLockOfParticipants(ctx, []string{m.ParticipantId}); err != nil {
				return err
			}
		}
		// checked_in seats somebody too: the check above was read before this
		// transaction, and a concurrent "waitlisted" would otherwise be checked in
		// with no seat.
		if seats(m.Status) {
			if err := assertSeats(ctx, q, m.HackathonId, []string{m.ParticipantId}); err != nil {
				return err
			}
		}
		set := dbq.ParticipantSetStatusParams{ID: m.ParticipantId, Status: m.Status, Now: rpc.Now()}
		// Stamp the arrival the first time only: checking somebody in again must not
		// move the time the attendees table shows.
		if m.Status == "checked_in" && participant.CheckedInAt == nil {
			at := rpc.Now()
			set.CheckedInAt = &at
		}
		updated, err := q.ParticipantSetStatus(ctx, set)
		if err != nil {
			return err
		}
		// A concurrent waitlist or reject leaves the seated-only WHERE matching
		// nothing; reporting success would wave them through the desk.
		if len(updated) == 0 {
			return rpc.Refuse(connect.CodeAlreadyExists, "This applicant's status changed just now. Refresh and check again before letting them in.")
		}
		if m.Status == "rejected" {
			if rosters, err = team.ReleaseRejected(ctx, q, updated, rpc.Now()); err != nil {
				return err
			}
		}
		// A linked Discord account is owed a sync, whatever this request reaches.
		return domain.MarkRolesPending(ctx, tx, []string{participant.UserID})
	})
	if err != nil {
		return nil, err
	}

	// After the commit, not inside it: the assignment takes the hackathon row lock
	// itself, and assertSeats above already holds it in the transaction.
	if seats(m.Status) {
		domain.AutoAssignBlooms(ctx, s.pool, m.HackathonId)
	}
	// Whichever way it moved, a linked Discord account follows: out of the accepted
	// statuses it loses its hacker roles, and into them (with the flower just
	// assigned) it may gain them. Nothing is sent when nothing changed.
	s.discord.SyncRoles(ctx, participant.UserID)
	EvictParticipantCaches(rpc.CacheFrom(ctx), m.HackathonId, []string{participant.UserID})
	team.EvictRosters(rpc.CacheFrom(ctx), rosters)
	return connect.NewResponse(&queryv1.HackathonAdminServiceUpdateParticipantStatusResponse{Success: true}), nil
}

// BatchUpdateParticipantStatus moves a selection in one statement, not one per id:
// 2000 sequential round trips would hold a pool connection for the whole batch.
// The (id, hackathon) scoping stays in the WHERE, and the caller is told how many
// rows really changed.
func (s *Service) BatchUpdateParticipantStatus(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceBatchUpdateParticipantStatusRequest]) (*connect.Response[queryv1.HackathonAdminServiceBatchUpdateParticipantStatusResponse], error) {
	m := req.Msg
	var rows []dbq.BatchSetStatusRow
	var rosters []string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		q := dbq.New(tx)
		if m.Status == "approved" {
			if err := assertSeats(ctx, q, m.HackathonId, m.ParticipantIds); err != nil {
				return err
			}
		}
		if m.Status == "rejected" {
			if _, err := q.TeamLockOfParticipants(ctx, m.ParticipantIds); err != nil {
				return err
			}
		}
		// The same rule as the single path, in the WHERE, so a selection of 2000
		// with a few unreviewed applicants still admits everybody else. It matters
		// more here: "select all N matching" means one wrong click could promote
		// every pending applicant to a state that lets them submit.
		rows, err = q.BatchSetStatus(ctx, dbq.BatchSetStatusParams{Status: m.Status, Now: rpc.Now(), Ids: m.ParticipantIds, HackathonID: m.HackathonId})
		if err != nil {
			return err
		}
		if m.Status == "rejected" {
			ids := pluck(rows, func(r dbq.BatchSetStatusRow) string { return r.ID })
			if rosters, err = team.ReleaseRejected(ctx, q, ids, rpc.Now()); err != nil {
				return err
			}
		}
		// Every linked Discord account among them is owed a sync, however many this
		// request manages to reach.
		return domain.MarkRolesPending(ctx, tx, pluck(rows, func(r dbq.BatchSetStatusRow) string { return r.UserID }))
	})
	if err != nil {
		return nil, err
	}

	users := pluck(rows, func(r dbq.BatchSetStatusRow) string { return r.UserID })
	if len(rows) > 0 && seats(m.Status) {
		domain.AutoAssignBlooms(ctx, s.pool, m.HackathonId)
	}
	// Any direction, as for one person above. Everyone linked among them is
	// already marked pending; this reaches as many as the request has time for.
	s.discord.SyncRolesFor(ctx, users, 0)
	EvictParticipantCaches(rpc.CacheFrom(ctx), m.HackathonId, users)
	team.EvictRosters(rpc.CacheFrom(ctx), rosters)
	return connect.NewResponse(&queryv1.HackathonAdminServiceBatchUpdateParticipantStatusResponse{
		Success: true,
		Updated: rpc.N32(len(rows)),
		// Anything not updated was not in this hackathon, not accepted yet (for a
		// check-in), already checked in (for an approval) or banned. Reported so a
		// run that quietly did less cannot pass for complete.
		Skipped: rpc.N32(len(m.ParticipantIds) - len(rows)),
	}), nil
}

func pluck[T any](rows []T, id func(T) string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = id(r)
	}
	return out
}

// WaveStatus is what the next wave would take, and what the previous ones did.
func (s *Service) WaveStatus(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceWaveStatusRequest]) (*connect.Response[queryv1.HackathonAdminServiceWaveStatusResponse], error) {
	q := dbq.New(s.pool)
	totals, err := q.WaveTotals(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	waves, err := q.WaveRows(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	res := &queryv1.HackathonAdminServiceWaveStatusResponse{Pending: totals.Pending, Accepted: totals.Accepted, NextWave: 1}
	for _, w := range waves {
		res.Waves = append(res.Waves, &queryv1.HackathonAdminServiceWave{Wave: w.Wave, Accepted: w.Accepted, Emailed: w.Emailed})
		res.NextWave = max(res.NextWave, w.Wave+1)
	}
	return connect.NewResponse(res), nil
}

// AcceptWave accepts the oldest N pending applications as one numbered wave.
// Approving only: the acceptance mail is a separate call, because a send of
// hundreds can die mid-flight and the wave is already committed. Picked with SKIP
// LOCKED, so two organisers take disjoint applicants.
func (s *Service) AcceptWave(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceAcceptWaveRequest]) (*connect.Response[queryv1.HackathonAdminServiceAcceptWaveResponse], error) {
	m := req.Msg
	if _, err := dbq.New(s.pool).EditionName(ctx, m.HackathonId); errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Hackathon not found")
	} else if err != nil {
		return nil, err
	}

	var wave int32
	var picked []dbq.WavePickRow
	full := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Serialises waves for this hackathon. SKIP LOCKED below keeps two waves from
		// picking the same people, but both would still read the same highest wave
		// and be recorded as one wave number.
		limit, err := q.SeatsLimitForUpdate(ctx, m.HackathonId)
		if err != nil {
			return err
		}
		highest, err := q.WaveHighest(ctx, m.HackathonId)
		if err != nil {
			return err
		}
		wave = highest + 1

		// Never past capacity: a wave fills what is left and no more.
		size := m.Size
		if limit != nil && *limit != 0 {
			seated, err := q.SeatsTaken(ctx, m.HackathonId)
			if err != nil {
				return err
			}
			size = min(size, max(*limit-seated, 0))
		}
		if size == 0 {
			full = true
			return nil
		}

		if picked, err = q.WavePick(ctx, dbq.WavePickParams{HackathonID: m.HackathonId, Take: size}); err != nil {
			return err
		}
		if len(picked) == 0 {
			return nil
		}
		ids := pluck(picked, func(r dbq.WavePickRow) string { return r.ID })
		if err := q.WaveAccept(ctx, dbq.WaveAcceptParams{Wave: wave, Now: rpc.Now(), Ids: ids}); err != nil {
			return err
		}
		// A linked Discord account is owed a sync, whatever this request reaches. A
		// returning hacker linked at an earlier edition holds accepted: 0 until it
		// runs.
		return domain.MarkRolesPending(ctx, tx, pluck(picked, func(r dbq.WavePickRow) string { return r.UserID }))
	})
	if err != nil {
		return nil, err
	}

	if len(picked) == 0 {
		message := "No pending applications left to accept."
		if full {
			message = "Every seat is taken. Raise the capacity to accept more."
		}
		return connect.NewResponse(&queryv1.HackathonAdminServiceAcceptWaveResponse{Wave: wave, Message: message}), nil
	}

	users := pluck(picked, func(r dbq.WavePickRow) string { return r.UserID })
	domain.AutoAssignBlooms(ctx, s.pool, m.HackathonId)
	// After the flowers, so the metadata carries them.
	s.discord.SyncRolesFor(ctx, users, 0)
	s.warn(ctx, "hackathon.acceptWave", m.HackathonId, map[string]any{"wave": wave, "accepted": len(picked), "requested": m.Size})
	EvictParticipantCaches(rpc.CacheFrom(ctx), m.HackathonId, users)
	return connect.NewResponse(&queryv1.HackathonAdminServiceAcceptWaveResponse{
		Wave:           wave,
		Accepted:       rpc.N32(len(picked)),
		ParticipantIds: pluck(picked, func(r dbq.WavePickRow) string { return r.ID }),
		Message:        fmt.Sprintf("Wave %d: %d accepted. They are not emailed yet.", wave, len(picked)),
	}), nil
}

// massSendBudget is how long after a call starts its sends may run. They no
// longer end with the request, so they have to end well inside Cloud Run's 300 s,
// past which a stamped person could be left unmailed.
const massSendBudget = 4 * time.Minute

// SendMassAcceptanceEmails accepts a selection and mails each person their
// acceptance. Each row is stamped just before its mail goes, so a run
// that died partway can be run again and mails only who is left.
func (s *Service) SendMassAcceptanceEmails(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceSendMassAcceptanceEmailsRequest]) (*connect.Response[queryv1.HackathonAdminServiceSendMassAcceptanceEmailsResponse], error) {
	stopAt := time.Now().Add(massSendBudget)
	m := req.Msg
	// Deduplicated, so the skipped count means "not registered for this hackathon"
	// and not "you sent the same id twice".
	ids := slices.Compact(slices.Sorted(slices.Values(m.ParticipantIds)))
	q := dbq.New(s.pool)

	name, err := q.EditionName(ctx, m.HackathonId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Hackathon not found")
	}
	if err != nil {
		return nil, err
	}

	// Scoped to this hackathon, like the UPDATE below: a stale id pasted from
	// another event matches no row, and must not be mailed "you've been accepted".
	people, err := q.MassRecipients(ctx, dbq.MassRecipientsParams{Ids: ids, HackathonID: m.HackathonId})
	if err != nil {
		return nil, err
	}
	registered := len(people)
	people = slices.DeleteFunc(people, func(r dbq.MassRecipientsRow) bool { return r.Banned })
	banned := registered - len(people)
	if len(people) == 0 {
		message := fmt.Sprintf("None of the %d id(s) are registered for this hackathon.", len(ids))
		if banned > 0 {
			message = fmt.Sprintf("Nobody was accepted: %d banned account(s) skipped.", banned)
		}
		return connect.NewResponse(&queryv1.HackathonAdminServiceSendMassAcceptanceEmailsResponse{
			Success: true, Skipped: rpc.N32(len(ids)), Message: message,
		}), nil
	}

	// Already in the building: accepting again would undo check-in, and the email
	// congratulates somebody on an event they are standing in.
	var toAccept []dbq.MassRecipientsRow
	for _, p := range people {
		if p.RegistrationStatus != "checked_in" {
			toAccept = append(toAccept, p)
		}
	}
	checkedIn := len(people) - len(toAccept)
	acceptIDs := pluck(toAccept, func(r dbq.MassRecipientsRow) string { return r.ID })
	acceptUsers := pluck(toAccept, func(r dbq.MassRecipientsRow) string { return r.UserID })

	// One statement rather than one per recipient: this runs against the full
	// accepted list, and a 500-round-trip transaction holds a pool connection for
	// its whole duration. Checked against capacity first, in the same transaction,
	// so the batch is accepted whole or not at all.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := assertSeats(ctx, q, m.HackathonId, acceptIDs); err != nil {
			return err
		}
		// Repeated in SQL for a check-in that lands after the read above: submitting
		// a project requires checked_in.
		everyone := pluck(people, func(r dbq.MassRecipientsRow) string { return r.ID })
		if err := q.MassAccept(ctx, dbq.MassAcceptParams{Now: rpc.Now(), Ids: everyone, HackathonID: m.HackathonId}); err != nil {
			return err
		}
		return domain.MarkRolesPending(ctx, tx, acceptUsers)
	})
	if err != nil {
		return nil, err
	}

	// Before the mail: a send of hundreds can die at the request limit, and the
	// acceptances above are already committed. The Discord sync goes before it for
	// the same reason.
	if len(toAccept) > 0 {
		domain.AutoAssignBlooms(ctx, s.pool, m.HackathonId)
		s.discord.SyncRolesFor(ctx, acceptUsers, 0)
	}

	var (
		emailed, alreadyEmailed, takenElsewhere atomic.Int32
		// limited is set when the mail account is out of quota. Every send after
		// that fails too, so none is started; those people stay unstamped, and a run
		// an hour later mails exactly them.
		limited, unreachable atomic.Bool
		// unclaimed is set when a claim could not be written, so nothing was sent.
		unclaimed atomic.Bool
		mu        sync.Mutex
		failed    []string
	)
	// A closed tab must not stop the send part way through somebody's mail.
	writeCtx := context.WithoutCancel(ctx)
	sendCtx, cancel := context.WithDeadline(writeCtx, stopAt)
	defer cancel()
	// The clock and not sendCtx.Err: a socket deadline can fire before the
	// context reports it.
	outOfTime := func() bool { return !time.Now().Before(stopAt) }
	// The width of the SMTP pool; the per-row marker makes a partial batch safe to
	// resume.
	fanout.ForEach(toAccept, s.mailWidth, func(p dbq.MassRecipientsRow, _ int) {
		if p.Email == "" {
			return
		}
		// The marker is read here, not just written below. Running again after a
		// batch died partway is the normal recovery, and without this everyone before
		// the failure point is congratulated a second time.
		if p.AcceptanceEmailSentAt != nil && !m.Resend {
			alreadyEmailed.Add(1)
			return
		}
		// Claimed before the send: another send running now, or this one run again,
		// finds the mark and leaves them alone.
		at := rpc.Now()
		claimed, err := q.MassClaimMail(writeCtx, dbq.MassClaimMailParams{ID: p.ID, Now: at, Was: p.AcceptanceEmailSentAt})
		if err != nil {
			unclaimed.Store(true)
			slog.ErrorContext(ctx, "acceptance email not claimed", "participant", p.ID, "err", err)
			return
		}
		if claimed == 0 {
			takenElsewhere.Add(1)
			return
		}
		err = s.mail.Send(sendCtx, mail.Acceptance(mail.HackathonParams{To: p.Email, HackathonName: name, Host: s.host}))
		// Sent with no reply counts as sent: a second one cannot be taken back.
		if errors.Is(err, mail.ErrUnconfirmed) {
			err = nil
		}
		if err != nil {
			if release := q.MassReleaseMail(writeCtx, dbq.MassReleaseMailParams{ID: p.ID, Now: at, Was: p.AcceptanceEmailSentAt}); release != nil {
				slog.ErrorContext(ctx, "acceptance email claim not released", "participant", p.ID, "err", release)
			}
		}
		switch {
		case err == nil:
			emailed.Add(1)
		case outOfTime():
			// Cut off by us: nothing is known against the address.
		case mail.Limited(err):
			limited.Store(true)
		case mail.AccountWide(err):
			unreachable.Store(true)
			slog.ErrorContext(ctx, "acceptance emails stopped: mail server not reached", "err", err)
		default:
			mu.Lock()
			failed = append(failed, p.Email)
			mu.Unlock()
			// Deliberate operational logging: the only record of which address the
			// provider rejected.
			slog.ErrorContext(ctx, "acceptance email failed", "email", p.Email, "err", err)
		}
	}, func() bool { return limited.Load() || unreachable.Load() || unclaimed.Load() || outOfTime() })

	// Thousands of emails that cannot be unsent, in one action.
	s.warn(writeCtx, "hackathon.sendMassAcceptanceEmails", m.HackathonId, map[string]any{
		"approved": len(toAccept), "checkedIn": checkedIn, "emailed": emailed.Load(), "alreadyEmailed": alreadyEmailed.Load(),
		"failed": len(failed), "limited": limited.Load(), "unreachable": unreachable.Load(), "resend": m.Resend,
	})
	EvictParticipantCaches(rpc.CacheFrom(ctx), m.HackathonId, pluck(people, func(r dbq.MassRecipientsRow) string { return r.UserID }))

	skipped := len(ids) - len(people)
	// Approved but neither mailed, already mailed, left to another send nor
	// rejected by the provider: what a stopped send did not reach.
	notEmailed := 0
	if limited.Load() || unreachable.Load() || unclaimed.Load() || outOfTime() {
		notEmailed = len(toAccept) - int(emailed.Load()) - int(alreadyEmailed.Load()) - int(takenElsewhere.Load()) - len(failed)
	}
	// Approved and emailed are reported separately because they differ: the provider
	// throttles and addresses bounce, and an organiser told "sent to 500" when 80
	// landed has no reason to look again.
	message := fmt.Sprintf("Approved %d participant(s); %d acceptance email(s) sent.", len(toAccept), emailed.Load())
	if checkedIn > 0 {
		message += fmt.Sprintf(" %d already checked in and were left alone.", checkedIn)
	}
	if n := alreadyEmailed.Load(); n > 0 {
		message += fmt.Sprintf(" %d had already been emailed and were left alone.", n)
	}
	if n := takenElsewhere.Load(); n > 0 {
		message += fmt.Sprintf(" %d left to another send running now.", n)
	}
	if len(failed) > 0 {
		message += fmt.Sprintf(" %d could not be delivered.", len(failed))
	}
	if limited.Load() {
		message += fmt.Sprintf(" The email limit was reached: %d not emailed yet. Run it again in an hour and only they are mailed.", notEmailed)
	} else if unreachable.Load() {
		message += fmt.Sprintf(" Could not reach the mail server: %d not emailed yet. Run it again later and only they are mailed.", notEmailed)
	} else if notEmailed > 0 {
		message += fmt.Sprintf(" %d not emailed yet. Run it again and only they are mailed.", notEmailed)
	}
	if unknown := len(ids) - registered; unknown > 0 {
		message += fmt.Sprintf(" %d id(s) are not registered for this hackathon and were skipped.", unknown)
	}
	if banned > 0 {
		message += fmt.Sprintf(" %d banned account(s) were skipped.", banned)
	}
	return connect.NewResponse(&queryv1.HackathonAdminServiceSendMassAcceptanceEmailsResponse{
		Success:        true,
		Approved:       rpc.N32(len(toAccept)),
		Emailed:        emailed.Load(),
		AlreadyEmailed: alreadyEmailed.Load(),
		FailedEmails:   failed,
		Limited:        limited.Load(),
		Unreachable:    unreachable.Load(),
		NotEmailed:     rpc.N32(notEmailed),
		Skipped:        rpc.N32(skipped),
		Message:        message,
	}), nil
}
