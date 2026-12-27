package hackathoncontent

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Mass announcements: "registration is open", "results are up". They are separate
// from the acceptance emails because an acceptance also changes a participant's
// status and must go out exactly once, while an announcement writes nothing about
// the person. Composing and sending are two steps: CreateAnnouncement freezes the
// message and audience, SendBatch walks the unsent rows. That split is what makes
// a send resumable when an organiser's tab closes.

// audiences are the groups a message can be addressed to. not_accepted, waitlisted
// and rejected are deliberately last and chosen on purpose: rejected and waitlisted
// applicants are left out of every other audience, because "see you this weekend"
// to somebody turned down is worse than no email, but leaving them out everywhere
// left silence as the only outcome. The narrow ones exist because the two groups
// need different messages: "we have no place for you" is wrong for someone still
// waiting on a seat.
var audiences = []string{
	"interested", "registered", "approved", "checked_in", "not_accepted", "waitlisted", "rejected",
	"judges", "judges_in_person_unanswered", "not_applied", "unfinished",
}

// recipient is one person an announcement reaches. The address is the one on their
// account, not the one on the interest or participant row. Only an address an
// organiser typed can have no account, and then UserID is empty.
type recipient struct{ UserID, Email string }

func recipients[R ~struct{ UserID, Email string }](rows []R, err error) ([]recipient, error) {
	out := make([]recipient, len(rows))
	for i, r := range rows {
		out[i] = recipient(r)
	}
	return out, err
}

// audience is everyone in the group. "registered" is everyone holding a seat at
// any stage; rejected and waitlisted are excluded from it and have to be picked
// deliberately, as not_accepted (both), waitlisted or rejected.
func (s *Service) audience(ctx context.Context, hackathonID, audience string) ([]recipient, error) {
	switch audience {
	case "interested":
		rows, err := s.q.ContentAudienceInterested(ctx, hackathonID)
		return recipients(rows, err)
	case "judges", "judges_in_person_unanswered":
		rows, err := s.q.ContentAudienceJudges(ctx, dbq.ContentAudienceJudgesParams{HackathonID: hackathonID, UnansweredOnly: audience == "judges_in_person_unanswered"})
		return recipients(rows, err)
	case "not_applied", "unfinished":
		people, err := s.listed(ctx, hackathonID, audience, nil, nil)
		return accounts(people), err
	}
	statuses := []string{audience}
	switch audience {
	case "registered":
		statuses = []string{"pending", "approved", "checked_in"}
	case "not_accepted":
		statuses = []string{"rejected", "waitlisted"}
	}
	rows, err := s.q.ContentAudienceParticipants(ctx, dbq.ContentAudienceParticipantsParams{HackathonID: hackathonID, Statuses: statuses})
	return recipients(rows, err)
}

// person is somebody a listed audience (not_applied, unfinished) reaches. The
// times are the draft's, for unfinished only.
type person struct {
	recipient
	name                *string
	savedAt, remindedAt *time.Time
}

func accounts(people []person) []recipient {
	out := make([]recipient, len(people))
	for i, p := range people {
		out[i] = p.recipient
	}
	return out
}

func addressKey(email string) string { return strings.ToLower(jstext.Trim(email)) }

// notApplied is everyone who could apply to the hackathon and has not, sorted by
// address, one per address.
func (s *Service) notApplied(ctx context.Context, hackathonID string, extraEmails, leaveOutEmails []string) ([]person, error) {
	extras := make([]string, len(extraEmails))
	for i, e := range extraEmails {
		extras[i] = addressKey(e)
	}
	rows, err := s.q.ContentNotAppliedAccounts(ctx, dbq.ContentNotAppliedAccountsParams{HackathonID: hackathonID, ExtraEmails: extras})
	if err != nil {
		return nil, err
	}
	var spokenFor []string
	if len(extras) > 0 {
		if spokenFor, err = s.q.ContentAddressesSpokenFor(ctx, extras); err != nil {
			return nil, err
		}
	}

	// Every address that is already in the list or must stay out of it.
	seen := make(map[string]bool, len(rows)+len(extras)+len(leaveOutEmails))
	for _, e := range leaveOutEmails {
		seen[addressKey(e)] = true
	}
	out := make([]person, 0, len(rows)+len(extras))
	add := func(p person) {
		if key := addressKey(p.Email); !seen[key] {
			seen[key] = true
			out = append(out, p)
		}
	}
	for _, r := range rows {
		add(person{recipient: recipient{UserID: r.UserID, Email: r.Email}, name: r.Name})
	}
	for _, e := range spokenFor {
		seen[e] = true
	}
	for _, e := range extras {
		add(person{recipient: recipient{Email: e}})
	}
	slices.SortFunc(out, byAddress)
	return out, nil
}

func byAddress(a, b person) int { return strings.Compare(addressKey(a.Email), addressKey(b.Email)) }

// unfinished is everyone who saved a draft for the hackathon and did not apply,
// sorted by address, one per address.
func (s *Service) unfinished(ctx context.Context, hackathonID string, leaveOutEmails []string) ([]person, error) {
	rows, err := s.q.ContentUnfinishedAccounts(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	leftOut := make(map[string]bool, len(leaveOutEmails))
	for _, e := range leaveOutEmails {
		leftOut[addressKey(e)] = true
	}
	at := make(map[string]int, len(rows))
	out := make([]person, 0, len(rows))
	for _, r := range rows {
		key := addressKey(r.Email)
		if leftOut[key] {
			continue
		}
		// Newest save first, so the first account of an address has the latest one.
		// A reminder to any of them was still a reminder to this address.
		if i, ok := at[key]; ok {
			if out[i].remindedAt == nil {
				out[i].remindedAt = r.ReminderSentAt
			}
			continue
		}
		at[key] = len(out)
		out = append(out, person{recipient{UserID: r.UserID, Email: r.Email}, r.Name, &r.UpdatedAt, r.ReminderSentAt})
	}
	slices.SortFunc(out, byAddress)
	return out, nil
}

// listed is who an audience that is shown by name reaches. ListNotApplied,
// AudienceCounts and CreateAnnouncement all read it, so the list an organiser is
// shown is the list that is mailed.
func (s *Service) listed(ctx context.Context, hackathonID, audience string, extraEmails, leaveOutEmails []string) ([]person, error) {
	if audience != "unfinished" {
		return s.notApplied(ctx, hackathonID, extraEmails, leaveOutEmails)
	}
	if len(extraEmails) > 0 {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "Adding addresses only works for people who have not applied.")
	}
	return s.unfinished(ctx, hackathonID, leaveOutEmails)
}

// ListNotApplied is who a not_applied or unfinished announcement would reach, by
// name. It hands over members' addresses and a typed one confirms an account, so a bug tester,
// whom ACCESS_ADMIN lets through for reads, is refused.
func (s *Service) ListNotApplied(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceListNotAppliedRequest]) (*connect.Response[queryv1.HackathonContentServiceListNotAppliedResponse], error) {
	if auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role) {
		return nil, rpc.Forbidden("Admin access required")
	}
	people, err := s.listed(ctx, req.Msg.HackathonId, req.Msg.Audience, req.Msg.ExtraEmails, req.Msg.LeaveOutEmails)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.HackathonContentServiceNotAppliedPerson, len(people))
	for i, p := range people {
		items[i] = &queryv1.HackathonContentServiceNotAppliedPerson{
			Name: p.name, Email: p.Email, SavedAt: rpc.TSPtr(p.savedAt), RemindedAt: rpc.TSPtr(p.remindedAt),
		}
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceListNotAppliedResponse{Items: items}), nil
}

// AudienceCounts is how many people each audience would reach.
func (s *Service) AudienceCounts(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceAudienceCountsRequest]) (*connect.Response[queryv1.HackathonContentServiceAudienceCountsResponse], error) {
	counts := make(map[string]int32, len(audiences))
	for _, a := range audiences {
		rows, err := s.audience(ctx, req.Msg.HackathonId, a)
		if err != nil {
			return nil, err
		}
		counts[a] = int32(len(rows)) //nolint:gosec // an audience is far below int32.
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceAudienceCountsResponse{Counts: counts}), nil
}

// ListAnnouncements is the edition's announcements and how far each got, so a
// reopened tab can pick an unfinished send back up instead of starting a
// duplicate.
func (s *Service) ListAnnouncements(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceListAnnouncementsRequest]) (*connect.Response[queryv1.HackathonContentServiceListAnnouncementsResponse], error) {
	rows, err := s.q.ContentListAnnouncements(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.HackathonContentServiceAnnouncementProgress, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.HackathonContentServiceAnnouncementProgress{
			Id: r.ID, Subject: r.Subject, Audience: r.Audience, CreatedAt: rpc.TS(r.CreatedAt),
			Total: r.Total, Sent: r.Sent, Failed: r.Failed, Pending: r.Pending, InAppOnly: r.InAppOnly,
		}
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceListAnnouncementsResponse{Items: items}), nil
}

// message is an announcement's text as it is stored: trimmed, and checked.
type message struct {
	subject, heading, body string
	ctaLabel, ctaURL       *string
}

// checkMessage is what the schema cannot say of a message: each part is trimmed
// before its length is checked, the button link is a web address, and the length
// messages are zod's. CreateAnnouncement and SendTestToMe both read it, so a test
// goes through exactly the validation the real send does.
func checkMessage(subject, heading, body string, ctaLabel, ctaURL *string) (message, error) {
	m := message{subject: jstext.Trim(subject), heading: jstext.Trim(heading), body: jstext.Trim(body)}
	var bad []rpc.Violation
	for _, f := range []struct {
		field, value string
		max          int
	}{{"subject", m.subject, 200}, {"heading", m.heading, 200}, {"body", m.body, 5000}} {
		switch n := utf8.RuneCountInString(f.value); {
		case n < 1:
			bad = append(bad, rpc.Violation{Field: f.field, Message: "Too small: expected string to have >=1 characters"})
		case n > f.max:
			bad = append(bad, rpc.Violation{Field: f.field, Message: "Too big: expected string to have <=" + strconv.Itoa(f.max) + " characters"})
		}
	}
	if ctaLabel != nil {
		label := jstext.Trim(*ctaLabel)
		m.ctaLabel = &label
		if utf8.RuneCountInString(label) > 60 {
			bad = append(bad, rpc.Violation{Field: "cta_label", Message: "Too big: expected string to have <=60 characters"})
		}
	}
	if ctaURL != nil {
		m.ctaURL = ctaURL
		// Also rendered as a link on hackers' event pages, which only link a web
		// address: new URL() alone accepts data: and mailto: too. A string that does
		// not parse draws both messages, as zod ran the second check regardless.
		protocol, ok := jstext.URLProtocol(*ctaURL)
		if !ok {
			bad = append(bad, rpc.Violation{Field: "cta_url", Message: "Invalid URL"})
		}
		if protocol != "http:" && protocol != "https:" {
			bad = append(bad, rpc.Violation{Field: "cta_url", Message: "The button link must start with http:// or https://"})
		}
		if utf8.RuneCountInString(*ctaURL) > 500 {
			bad = append(bad, rpc.Violation{Field: "cta_url", Message: "Too big: expected string to have <=500 characters"})
		}
	}
	if len(bad) > 0 {
		return message{}, rpc.Invalid(bad...)
	}
	return m, nil
}

// requireCompleteCta refuses half a button: a label without a target renders a
// dead button, and a target without a label renders nothing, and both are only
// visible once the message is in someone's inbox.
func (m message) requireCompleteCta() error {
	if (m.ctaLabel != nil && *m.ctaLabel != "") != (m.ctaURL != nil && *m.ctaURL != "") {
		return rpc.Refuse(connect.CodeInvalidArgument, "A button needs both a label and a link, or neither.")
	}
	return nil
}

func (m message) email(to, hackathonName, subject string) mail.Email {
	p := mail.AnnouncementParams{To: to, HackathonName: hackathonName, Subject: subject, Heading: m.heading, Body: m.body}
	if m.ctaLabel != nil {
		p.CTALabel = *m.ctaLabel
	}
	if m.ctaURL != nil {
		p.CTAURL = *m.ctaURL
	}
	return mail.Announcement(p)
}

// CreateAnnouncement freezes a message and its audience. It sends nothing. The
// recipient rows are the resume marker: SendBatch only looks at rows with no
// sent_at, so a batch that never ran, a closed tab and a second click converge on
// the same set.
func (s *Service) CreateAnnouncement(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceCreateAnnouncementRequest]) (*connect.Response[queryv1.HackathonContentServiceCreateAnnouncementResponse], error) {
	m := req.Msg
	msg, err := checkMessage(m.Subject, m.Heading, m.Body, m.CtaLabel, m.CtaUrl)
	if err != nil {
		return nil, err
	}
	exists, err := s.q.ContentHackathonExists(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, rpc.Refuse(connect.CodeNotFound, "Hackathon not found")
	}
	if err := msg.requireCompleteCta(); err != nil {
		return nil, err
	}
	var all []recipient
	switch {
	case m.Audience == "not_applied" || m.Audience == "unfinished":
		// Somebody without an account has no event page to read it on.
		if m.GetInAppOnly() {
			return nil, rpc.Refuse(connect.CodeInvalidArgument, "This audience can only be emailed.")
		}
		var people []person
		people, err = s.listed(ctx, m.HackathonId, m.Audience, m.ExtraEmails, m.LeaveOutEmails)
		all = accounts(people)
	case len(m.ExtraEmails) > 0 || len(m.LeaveOutEmails) > 0:
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "Adding or leaving out addresses only works for people who have not applied.")
	default:
		all, err = s.audience(ctx, m.HackathonId, m.Audience)
	}
	if err != nil {
		return nil, err
	}
	// Nobody is in a list twice: an address is on one account, and an account has one
	// row per audience. A listed audience dedupes by address itself.
	userIDs, emails := make([]string, len(all)), make([]string, len(all))
	for i, r := range all {
		userIDs[i], emails[i] = r.UserID, r.Email
	}
	if len(all) == 0 {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "That audience has nobody in it.")
	}

	var id string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		creator := rpc.CallerFrom(ctx).ID
		id, err = q.ContentInsertAnnouncement(ctx, dbq.ContentInsertAnnouncementParams{
			HackathonID: m.HackathonId, Audience: m.Audience, Subject: msg.subject, Heading: msg.heading, Body: msg.body,
			CtaLabel: msg.ctaLabel, CtaUrl: msg.ctaURL, CreatedByID: &creator,
		})
		if err != nil {
			return err
		}
		// An in-app post has no send step to resume: see the query.
		return q.ContentInsertRecipients(ctx, dbq.ContentInsertRecipientsParams{
			AnnouncementID: id, UserIds: userIDs, Emails: emails, InApp: m.GetInAppOnly(), Now: jstime.Millis(s.now()),
		})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceCreateAnnouncementResponse{
		AnnouncementId: id, TotalRecipients: int32(len(all)), //nolint:gosec // an audience is far below int32.
		InAppOnly: m.GetInAppOnly(),
	}), nil
}

// testLimit is the limit on test sends, since every test is a real SMTP message. A
// burst of three covers fixing a typo and trying again, and after that one every
// ten seconds.
var testLimit = ratelimit.Limit{Max: 3, Refill: 0.1}

// SendTestToMe mails the composed message to the caller's own address only. No
// announcement and no recipient rows are written, so a test leaves nothing for
// SendBatch to find and cannot be mistaken for a send.
func (s *Service) SendTestToMe(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceSendTestToMeRequest]) (*connect.Response[queryv1.HackathonContentServiceSendTestToMeResponse], error) {
	m := req.Msg
	msg, err := checkMessage(m.Subject, m.Heading, m.Body, m.CtaLabel, m.CtaUrl)
	if err != nil {
		return nil, err
	}
	if err := msg.requireCompleteCta(); err != nil {
		return nil, err
	}
	userID := rpc.CallerFrom(ctx).ID
	if !rpc.SharedFrom(ctx).Consume(ctx, "announcement-test:"+userID, testLimit, 1).Allowed {
		// Not the limiter's retry-after: that is its backoff and not when the next
		// token refills, so it would say "1 seconds" and then refuse again.
		return nil, rpc.Refuse(connect.CodeResourceExhausted, "Too many test emails. Try again in a few seconds.")
	}
	to, err := s.q.ContentUserEmail(ctx, userID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if to == "" {
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "Your account has no email address to send a test to.")
	}
	var hackathonName string
	if m.HackathonId != nil {
		hackathonName, err = s.q.ContentHackathonName(ctx, *m.HackathonId)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	// Marked so a test is never mistaken for the real one in an inbox.
	switch err := s.mail.Send(ctx, msg.email(to, hackathonName, "[Test] "+msg.subject)); {
	case mail.Limited(err):
		// Out of quota is not a failed test: nothing is wrong with the message, and
		// the page says so instead of reporting an error.
		return connect.NewResponse(&queryv1.HackathonContentServiceSendTestToMeResponse{Limited: true}), nil
	case err != nil:
		slog.Error("announcement test failed", "err", err)
		return nil, rpc.Refuse(connect.CodeInternal, "The test email could not be sent.")
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceSendTestToMeResponse{SentTo: &to}), nil
}

// ListForMe is the latest announcements addressed to the caller, for their event
// page. Only the message comes back, not the audience, other recipients or send
// state.
func (s *Service) ListForMe(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceListForMeRequest]) (*connect.Response[queryv1.HackathonContentServiceListForMeResponse], error) {
	rows, err := s.q.ContentMyAnnouncements(ctx, dbq.ContentMyAnnouncementsParams{HackathonID: req.Msg.HackathonId, UserID: rpc.CallerFrom(ctx).ID})
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.HackathonContentServiceMyAnnouncement, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.HackathonContentServiceMyAnnouncement{Id: r.ID, Subject: r.Subject, Heading: r.Heading, Body: r.Body}
		if r.CtaLabel != nil && *r.CtaLabel != "" && r.CtaUrl != nil && *r.CtaUrl != "" {
			items[i].Cta = &queryv1.HackathonContentServiceButton{Label: *r.CtaLabel, Url: *r.CtaUrl}
		}
		// Not yet emailed to this person, or the address bounced: the message is
		// still theirs, dated from when it was composed.
		items[i].SentAt = rpc.TS(r.CreatedAt)
		if r.DeliveredAt != nil {
			items[i].SentAt = rpc.TS(*r.DeliveredAt)
		}
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceListForMeResponse{Items: items}), nil
}

// SendBatch mails the next batch. Call it until done. Each recipient is marked
// the moment their send returns, so nothing depends on the caller keeping count:
// the client's offset arithmetic used to be the only thing between a dropped
// connection and a second delivery to everyone already reached.
func (s *Service) SendBatch(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceSendBatchRequest]) (*connect.Response[queryv1.HackathonContentServiceSendBatchResponse], error) {
	id := req.Msg.AnnouncementId
	a, err := s.q.ContentAnnouncement(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Announcement not found")
	}
	if err != nil {
		return nil, err
	}
	now := s.now()
	claimed, err := s.q.ContentClaimRecipients(ctx, dbq.ContentClaimRecipientsParams{
		Now: jstime.Millis(now), AnnouncementID: id, Cutoff: jstime.Millis(now.Add(-mail.ClaimTimeout)), Batch: mail.MaxRecipientsPerCall,
	})
	if err != nil {
		return nil, err
	}

	msg := message{subject: a.Subject, heading: a.Heading, body: a.Body, ctaLabel: a.CtaLabel, ctaURL: a.CtaUrl}
	var sent atomic.Int32
	var limited, unreachable atomic.Bool
	var mu sync.Mutex
	var failed []string
	var writeErr error
	// A closed tab must not mark everyone it did not reach as failed.
	sendCtx := context.WithoutCancel(ctx)
	// Fanned out to the width of the SMTP pool: one at a time, a few hundred
	// recipients outran Cloud Run's 300 s limit.
	fanout.ForEach(claimed, fanout.EmailConcurrency(os.Getenv), func(r dbq.ContentClaimRecipientsRow, _ int) {
		err := s.mail.Send(sendCtx, msg.email(r.Email, a.HackathonName, a.Subject))
		switch {
		case err == nil:
			sent.Add(1)
			err = s.q.ContentMarkSent(sendCtx, dbq.ContentMarkSentParams{ID: r.ID, At: jstime.Millis(s.now())})
		case mail.Limited(err):
			// Not marked failed: that is permanent, and this address is fine. It stays
			// pending for the next batch, once the quota is back.
			limited.Store(true)
			return
		case mail.AccountWide(err):
			// Nor is this about the address: the send never got as far as naming it.
			unreachable.Store(true)
			slog.Error("announcement stopped: mail server not reached", "err", err)
			return
		default:
			mu.Lock()
			failed = append(failed, r.Email)
			mu.Unlock()
			// The only record of which address the provider rejected.
			slog.Error("announcement failed", "email", r.Email, "err", err)
			err = s.q.ContentMarkFailed(sendCtx, dbq.ContentMarkFailedParams{ID: r.ID, At: jstime.Millis(s.now())})
		}
		if err != nil {
			mu.Lock()
			writeErr = err
			mu.Unlock()
		}
	}, func() bool { return limited.Load() || unreachable.Load() })
	if writeErr != nil {
		return nil, writeErr
	}

	// Hand back the claim on everyone this batch never reached, or a retry within
	// the claim window finds nothing to send.
	if limited.Load() || unreachable.Load() {
		ids := make([]string, len(claimed))
		for i, r := range claimed {
			ids[i] = r.ID
		}
		if err := s.q.ContentReleaseClaims(sendCtx, ids); err != nil {
			return nil, err
		}
	}
	remaining, err := s.q.ContentRemainingRecipients(ctx, id)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceSendBatchResponse{
		Sent: sent.Load(), Failed: failed, Limited: limited.Load(), Unreachable: unreachable.Load(), Remaining: remaining, Done: remaining == 0,
	}), nil
}
