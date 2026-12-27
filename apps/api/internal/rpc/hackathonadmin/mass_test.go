// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Mass acceptance)
package hackathonadmin_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

type massReq = queryv1.HackathonAdminServiceSendMassAcceptanceEmailsRequest

func (r *rig) mass(t *testing.T, admin, hackathon string, resend bool, ids ...string) *queryv1.HackathonAdminServiceSendMassAcceptanceEmailsResponse {
	t.Helper()
	return call(t, r.as(admin).SendMassAcceptanceEmails, &massReq{HackathonId: hackathon, ParticipantIds: ids, Resend: resend})
}

func (r *rig) mailed() []string {
	var to []string
	for _, e := range r.outbox.Sent() {
		to = append(to, e.To)
	}
	return to
}

func (r *rig) stamped(participants ...string) int {
	return one[int](r, `SELECT count(*)::int FROM hackathon_participant WHERE id = ANY($1::uuid[]) AND acceptance_email_sent_at IS NOT NULL`, participants)
}

func TestMassAcceptanceIntoAHackathonThatDoesNotExistIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	err := fails(t, r.as(admin).SendMassAcceptanceEmails, &massReq{HackathonId: "00000000-0000-4000-8000-000000000001", ParticipantIds: []string{"00000000-0000-4000-8000-000000000002"}})
	rpctest.Refused(t, "no such hackathon", err, connect.CodeNotFound, "Hackathon not found")
}

// The recipient query is scoped to the hackathon, like the update: a stale id
// pasted from another one matches no row, and must not be mailed "you've been
// accepted". The count is what really changed, not how many ids were pasted.
func TestMassAcceptanceNeverMailsSomebodyRegisteredForAnotherHackathon(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h, other := r.hackathon("mass"), r.hackathon("mass-other")
	mine, _ := r.applicants(h, 2, "mine")
	foreign, _ := r.applicants(other, 1, "foreign")

	res := r.mass(t, admin, h, false, append(mine, foreign...)...)
	if res.Approved != 2 || res.Emailed != 2 || res.Skipped != 1 {
		t.Errorf("%+v", res)
	}
	if !strings.Contains(res.Message, "1 id(s) are not registered for this hackathon and were skipped.") {
		t.Errorf("message %q", res.Message)
	}
	if got := r.mailed(); len(got) != 2 || strings.Contains(strings.Join(got, ","), "foreign") {
		t.Errorf("mailed %v", got)
	}
	if r.status(foreign[0]) != "pending" || r.status(mine[0]) != "approved" {
		t.Error("the wrong people were accepted")
	}
}

func TestMassAcceptanceOfIdsNobodyHoldsSaysSoAndMailsNobody(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h, other := r.hackathon("mass"), r.hackathon("mass-other")
	foreign, _ := r.applicants(other, 2, "foreign")
	res := r.mass(t, admin, h, false, foreign...)
	if !res.Success || res.Approved != 0 || res.Skipped != 2 || res.Message != "None of the 2 id(s) are registered for this hackathon." || len(r.outbox.Sent()) != 0 {
		t.Errorf("%+v", res)
	}
	// The same id twice is one id.
	res = r.mass(t, admin, h, false, foreign[0], foreign[0])
	if res.Skipped != 1 || res.Message != "None of the 1 id(s) are registered for this hackathon." {
		t.Errorf("a repeated id: %+v", res)
	}
}

// The recovery case. A mass send that died partway leaves everyone before the
// failure point already emailed; running it again is the obvious next move, and
// without reading the marker it congratulates them all again. An acceptance email
// cannot be unsent.
func TestMassAcceptanceDoesNotEmailAnyoneWhoAlreadyReceivedTheirAcceptance(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, users := r.applicants(h, 2, "twice")
	r.exec(`UPDATE hackathon_participant SET acceptance_email_sent_at = now() WHERE id = $1`, ids[0])

	res := r.mass(t, admin, h, false, ids...)
	if res.Emailed != 1 || res.AlreadyEmailed != 1 || res.Approved != 2 {
		t.Errorf("%+v", res)
	}
	if got := r.mailed(); len(got) != 1 || got[0] != users[1][len("ha-"):]+"@example.test" {
		t.Errorf("mailed %v", got)
	}
	// Both are still approved: only the mail is skipped.
	if r.status(ids[0]) != "approved" || r.status(ids[1]) != "approved" {
		t.Error("an emailed participant was not accepted")
	}
	if !strings.Contains(res.Message, "1 had already been emailed and were left alone.") {
		t.Errorf("message %q", res.Message)
	}
}

// Deliberately resending is still possible; it just is not the default.
func TestMassAcceptanceResendsToEveryoneWhenAskedFor(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, _ := r.applicants(h, 2, "again")
	r.exec(`UPDATE hackathon_participant SET acceptance_email_sent_at = now() WHERE id = $1`, ids[0])
	if res := r.mass(t, admin, h, true, ids...); res.Emailed != 2 || res.AlreadyEmailed != 0 {
		t.Errorf("%+v", res)
	}
}

// A send that the provider rejected must not be reported as delivered: "sent to
// 500" when 0 arrived gives the organiser no reason to look again.
func TestMassAcceptanceCountsEmailsThatLeftSeparatelyFromApprovals(t *testing.T) {
	t.Parallel()
	r := newRig(t, map[string]string{"EMAIL_MAX_CONNECTIONS": "1"})
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, users := r.applicants(h, 2, "bounce")
	bounced := users[0][len("ha-"):] + "@example.test"
	r.outbox.Fail = func(e mail.Email) error {
		if e.To == bounced {
			return errors.New("450 mailbox unavailable")
		}
		return nil
	}

	res := r.mass(t, admin, h, false, ids...)
	if res.Approved != 2 || res.Emailed != 1 || res.Limited || len(res.FailedEmails) != 1 || res.FailedEmails[0] != bounced {
		t.Errorf("%+v", res)
	}
	if !strings.Contains(res.Message, "1 could not be delivered.") {
		t.Errorf("message %q", res.Message)
	}
	// Only the person who got their mail is marked as mailed, so a second run mails the other.
	if r.stamped(ids...) != 1 {
		t.Errorf("%d stamped", r.stamped(ids...))
	}
}

func TestMassAcceptanceSaysWhoWasMailedAndWhatItWas(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, _ := r.applicants(h, 1, "words")
	res := r.mass(t, admin, h, false, ids...)
	if res.Message != "Approved 1 participant(s); 1 acceptance email(s) sent." {
		t.Errorf("message %q", res.Message)
	}
	sent := r.outbox.Sent()
	if len(sent) != 1 || sent[0].Subject != "You're accepted to HA mass!" || sent[0].CTAURL != "https://datasciencegt.org/hackathons" {
		t.Errorf("sent %+v", sent)
	}
}

// Gmail's quota is per account and per day: once it is spent, every send after it
// fails the same way. Carrying on only burns attempts and, worse, used to list
// hundreds of good addresses as undeliverable. The run stops, says so, and stamps
// nobody it did not reach, so a retry an hour later mails exactly them.
func TestMassAcceptanceStopsWhenTheMailAccountIsOutOfQuota(t *testing.T) {
	t.Parallel()
	// One connection, so "the rest" is deterministic: with five, five sends are
	// already in flight when the first one fails.
	r := newRig(t, map[string]string{"EMAIL_MAX_CONNECTIONS": "1"})
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, _ := r.applicants(h, 12, "quota")
	var attempts atomic.Int32
	r.outbox.Fail = func(mail.Email) error {
		if attempts.Add(1) > 1 {
			return errors.New("Mail command failed: 550-5.4.5 Daily user sending quota exceeded.")
		}
		return nil
	}

	res := r.mass(t, admin, h, false, ids...)
	// The second send hit the quota; the other ten were never tried.
	if attempts.Load() != 2 {
		t.Errorf("%d sends were tried", attempts.Load())
	}
	if !res.Limited || res.Approved != 12 || res.Emailed != 1 || res.NotEmailed != 11 || len(res.FailedEmails) != 0 {
		t.Errorf("%+v", res)
	}
	if !strings.Contains(strings.ToLower(res.Message), "email limit") {
		t.Errorf("message %q", res.Message)
	}
	if r.stamped(ids...) != 1 {
		t.Errorf("%d stamped", r.stamped(ids...))
	}
	// An hour later the account is back, and exactly the others are mailed.
	r.outbox.Fail = nil
	again := r.mass(t, admin, h, false, ids...)
	if again.Emailed != 11 || again.AlreadyEmailed != 1 || again.Limited {
		t.Errorf("the second run: %+v", again)
	}
}

func TestAQuotaErrorIsNotCalledABadAddress(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, _ := r.applicants(h, 3, "quota")
	r.outbox.Fail = func(mail.Email) error { return errors.New("550-5.4.5 Daily user sending quota exceeded.") }
	res := r.mass(t, admin, h, false, ids...)
	if !res.Limited || len(res.FailedEmails) != 0 || res.Emailed != 0 || r.stamped(ids...) != 0 {
		t.Errorf("%+v, %d stamped", res, r.stamped(ids...))
	}
}

func TestMassAcceptanceCarriesOnPastAnAddressTheServerRefusesForItself(t *testing.T) {
	t.Parallel()
	r := newRig(t, map[string]string{"EMAIL_MAX_CONNECTIONS": "1"})
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, users := r.applicants(h, 3, "refused")
	first := users[0][len("ha-"):] + "@example.test"
	var attempts atomic.Int32
	r.outbox.Fail = func(e mail.Email) error {
		attempts.Add(1)
		if e.To == first {
			return errors.New("Recipient command failed: 550 5.1.1 The email account that you tried to reach does not exist")
		}
		return nil
	}
	res := r.mass(t, admin, h, false, ids...)
	if attempts.Load() != 3 || res.Limited || res.Emailed != 2 || len(res.FailedEmails) != 1 || res.FailedEmails[0] != first {
		t.Errorf("%d sends: %+v", attempts.Load(), res)
	}
}

// A resend mid-event with "select all" includes people already in the room.
// Accepting them again would undo check-in, which submitting needs.
func TestMassAcceptanceLeavesCheckedInParticipantsAloneEvenOnResend(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	inside := r.participant(h, r.user("inside"), "checked_in")
	waiting, users := r.applicants(h, 1, "waiting")

	res := r.mass(t, admin, h, true, inside, waiting[0])
	if res.Approved != 1 || res.Emailed != 1 {
		t.Errorf("%+v", res)
	}
	if got := r.mailed(); len(got) != 1 || got[0] != users[0][len("ha-"):]+"@example.test" {
		t.Errorf("mailed %v", got)
	}
	if r.status(inside) != "checked_in" {
		t.Errorf("a checked-in participant is %s", r.status(inside))
	}
	if !strings.Contains(res.Message, "1 already checked in and were left alone.") {
		t.Errorf("message %q", res.Message)
	}
}

// The mass mail is accepted whole or not at all: capacity is checked first, in the
// same transaction.
func TestMassAcceptanceIsRefusedPastCapacityAndMailsNobody(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass", capacity(1))
	ids, _ := r.applicants(h, 2, "cap")
	err := fails(t, r.as(admin).SendMassAcceptanceEmails, &massReq{HackathonId: h, ParticipantIds: ids})
	rpctest.Refused(t, "past capacity", err, connect.CodeAlreadyExists, "Only 1 seat left of 1; this would accept 2. Raise the capacity or accept fewer.")
	if len(r.outbox.Sent()) != 0 || r.status(ids[0]) != "pending" {
		t.Error("a refused mass acceptance accepted or mailed somebody")
	}
}

// One mass call mails at most MassEmailBatch people, which is what the UI chunks to.
func TestMassAcceptanceTakesNoMoreThanOneMailableBatch(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("00000000-0000-4000-8000-%012x", i)
		}
		return out
	}
	if res := r.mass(t, admin, h, false, ids(mail.MassEmailBatch)...); res.Skipped != mail.MassEmailBatch {
		t.Errorf("a full batch: %+v", res)
	}
	err := fails(t, r.as(admin).SendMassAcceptanceEmails, &massReq{HackathonId: h, ParticipantIds: ids(mail.MassEmailBatch + 1)})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("one over: %v", err)
	}
	err = fails(t, r.as(admin).SendMassAcceptanceEmails, &massReq{HackathonId: h})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("none: %v", err)
	}
}

func TestMassAcceptanceIsAuditedAsAWarning(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, _ := r.applicants(h, 2, "audit")
	r.mass(t, admin, h, false, ids...)
	var severity, resource, approved, emailed string
	err := r.pool.QueryRow(t.Context(), `SELECT severity::text, resource_id, metadata->>'approved', metadata->>'emailed' FROM audit_logs WHERE action = 'hackathon.sendMassAcceptanceEmails'`).Scan(&severity, &resource, &approved, &emailed)
	if err != nil {
		t.Fatal(err)
	}
	if severity != "warn" || resource != h || approved != "2" || emailed != "2" {
		t.Errorf("audit %s %s %s %s", severity, resource, approved, emailed)
	}
}

// The claim is what stops two sends mailing one person.
func TestAMassMailClaimLosesToANewerStamp(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	h := r.hackathon("mass")
	ids, _ := r.applicants(h, 1, "claim")
	q := dbq.New(r.pool)
	first := time.Date(2030, 3, 1, 12, 0, 0, 0, time.UTC)
	second := first.Add(time.Minute)

	if n, err := q.MassClaimMail(t.Context(), dbq.MassClaimMailParams{ID: ids[0], Now: first}); err != nil || n != 1 {
		t.Fatalf("first claim: %d %v", n, err)
	}
	// Read before the first claim, so it still expects no stamp.
	if n, err := q.MassClaimMail(t.Context(), dbq.MassClaimMailParams{ID: ids[0], Now: second}); err != nil || n != 0 {
		t.Errorf("stale claim took %d rows, %v", n, err)
	}
	if n, err := q.MassClaimMail(t.Context(), dbq.MassClaimMailParams{ID: ids[0], Now: second, Was: &first}); err != nil || n != 1 {
		t.Fatalf("resend claim: %d %v", n, err)
	}
	// The first send giving up late leaves the newer stamp alone.
	if err := q.MassReleaseMail(t.Context(), dbq.MassReleaseMailParams{ID: ids[0], Now: first}); err != nil {
		t.Fatal(err)
	}
	if r.stamped(ids[0]) != 1 {
		t.Error("a late release removed a newer stamp")
	}
}

func TestMassAcceptanceThatCannotReachTheMailServerKeepsNoMark(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("mass-admin", "admin")
	h := r.hackathon("mass")
	ids, _ := r.applicants(h, 2, "down")
	// A real mailer against a closed port: the failure an outage gives.
	down := mail.FromEnv(func(key string) string {
		return map[string]string{"EMAIL_SERVER_HOST": "127.0.0.1", "EMAIL_SERVER_PORT": "1"}[key]
	})
	r.outbox.Fail = func(e mail.Email) error { return down.Send(context.Background(), e) }
	res := r.mass(t, admin, h, false, ids...)
	if !res.Unreachable || res.Limited || res.NotEmailed != 2 || len(res.FailedEmails) != 0 || r.stamped(ids...) != 0 {
		t.Errorf("%+v, %d marked", res, r.stamped(ids...))
	}
}
