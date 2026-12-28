// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Volunteer scan tier, Bug tester tier, Participant status transitions), participant-edge.test.ts (6. Registration under contention: freeing a seat and the concurrent unseat), qr-checkin.test.ts (a batch update reports what changed), discord-link.db.test.ts (flowers are assigned when someone is accepted)
package hackathonadmin_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/hackathonadmin"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

type (
	batchReq  = queryv1.HackathonAdminServiceBatchUpdateParticipantStatusRequest
	updateReq = queryv1.HackathonAdminServiceUpdateParticipantStatusRequest
)

func (r *rig) batch(t *testing.T, admin, hackathon, status string, ids ...string) *queryv1.HackathonAdminServiceBatchUpdateParticipantStatusResponse {
	t.Helper()
	return call(t, r.as(admin).BatchUpdateParticipantStatus, &batchReq{HackathonId: hackathon, ParticipantIds: ids, Status: status})
}

func (r *rig) update(t *testing.T, admin, hackathon, participant, status string) {
	t.Helper()
	call(t, r.as(admin).UpdateParticipantStatus, &updateReq{HackathonId: hackathon, ParticipantId: participant, Status: status})
}

func TestABannedAccountIsNotGivenASeat(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("ban-admin", "admin")
	h := r.hackathon("ban")
	ids, users := r.applicants(h, 2, "bn")
	r.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ('bn0@example.test', 'test')`)
	r.exec(`UPDATE "user" SET email = ' ' || upper(email) WHERE id = $1`, users[0])

	err := fails(t, r.as(admin).UpdateParticipantStatus, &updateReq{HackathonId: h, ParticipantId: ids[0], Status: "approved"})
	rpctest.Refused(t, "one banned", err, connect.CodeAlreadyExists, "This account is banned from hackathons.")
	if res := r.batch(t, admin, h, "approved", ids...); res.Updated != 1 || res.Skipped != 1 {
		t.Errorf("batch %+v", res)
	}
	if res := r.mass(t, admin, h, false, ids...); res.Approved != 1 || res.Skipped != 1 {
		t.Errorf("mass %+v", res)
	}
	if r.status(ids[0]) != "pending" {
		t.Error("a banned applicant was accepted")
	}

	// A ban that lands after the handler's read still holds at the write.
	q := dbq.New(r.pool)
	if updated, err := q.ParticipantSetStatus(context.Background(), dbq.ParticipantSetStatusParams{ID: ids[0], Status: "approved", Now: time.Now()}); err != nil || len(updated) != 0 {
		t.Errorf("single write %v %v", updated, err)
	}
	if err := q.MassAccept(context.Background(), dbq.MassAcceptParams{Now: time.Now(), Ids: ids[:1], HackathonID: h}); err != nil {
		t.Fatal(err)
	}
	if r.status(ids[0]) != "pending" {
		t.Error("a write accepted a banned applicant")
	}
}

// A volunteer holds an admin row, so without an explicit role check they would
// pass every admin gate in the API, including the one that deletes the hackathon
// and cascades every participant, team and vote with it.
func TestAVolunteerIsRefusedEveryFullStaffAction(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	volunteer := r.staff("volunteer", "volunteer")
	h := r.hackathon("volunteer")
	p, _ := r.applicants(h, 1, "v")
	c := r.as(volunteer)
	denied := func(what string, err error) {
		t.Helper()
		rpctest.Refused(t, what, err, connect.CodePermissionDenied, "Admin access required")
	}
	denied("roster", fails(t, c.AdminGetAttendees, &queryv1.HackathonAdminServiceAdminGetAttendeesRequest{HackathonId: h}))
	denied("export", fails(t, c.ExportAttendees, &queryv1.HackathonAdminServiceExportAttendeesRequest{HackathonId: h}))
	denied("batch", fails(t, c.BatchUpdateParticipantStatus, &batchReq{HackathonId: h, ParticipantIds: p, Status: "approved"}))
	denied("update", fails(t, c.UpdateParticipantStatus, &updateReq{HackathonId: h, ParticipantId: p[0], Status: "approved"}))
	denied("wave", fails(t, c.AcceptWave, &queryv1.HackathonAdminServiceAcceptWaveRequest{HackathonId: h, Size: 1}))
	denied("mass", fails(t, c.SendMassAcceptanceEmails, &queryv1.HackathonAdminServiceSendMassAcceptanceEmailsRequest{HackathonId: h, ParticipantIds: p}))
	denied("bans", fails(t, c.ListBans, &queryv1.HackathonAdminServiceListBansRequest{}))
	if r.status(p[0]) != "pending" {
		t.Error("a refused volunteer moved somebody")
	}
}

// A bug tester may read, and every write is refused at the gate, for each of these.
func TestABugTesterIsRefusedEveryMutation(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	tester := r.staff("tester", "bug_tester")
	h := r.hackathon("tester")
	p, _ := r.applicants(h, 1, "t")
	c := r.as(tester)
	const message = "Bug testers have read-only access. Ask an admin to make this change."
	for what, err := range map[string]error{
		"batch":  fails(t, c.BatchUpdateParticipantStatus, &batchReq{HackathonId: h, ParticipantIds: p, Status: "approved"}),
		"update": fails(t, c.UpdateParticipantStatus, &updateReq{HackathonId: h, ParticipantId: p[0], Status: "approved"}),
		"wave":   fails(t, c.AcceptWave, &queryv1.HackathonAdminServiceAcceptWaveRequest{HackathonId: h, Size: 1}),
		"mass":   fails(t, c.SendMassAcceptanceEmails, &queryv1.HackathonAdminServiceSendMassAcceptanceEmailsRequest{HackathonId: h, ParticipantIds: p}),
		"ban":    fails(t, c.BanFromHackathons, &queryv1.HackathonAdminServiceBanFromHackathonsRequest{Email: "a@example.test", Reason: "Test"}),
		"lift":   fails(t, c.LiftHackathonBan, &queryv1.HackathonAdminServiceLiftHackathonBanRequest{Email: "a@example.test"}),
	} {
		rpctest.Refused(t, what, err, connect.CodePermissionDenied, message)
	}
	if r.status(p[0]) != "pending" || len(r.outbox.Sent()) != 0 {
		t.Error("a refused bug tester wrote something")
	}
}

// maxParticipants caps acceptances. Two seats, both taken: accepting one more is
// refused whole rather than going over.
func TestAcceptanceIsRefusedPastCapacity(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("cap-admin", "admin")
	h := r.hackathon("cap", capacity(2))
	r.participant(h, r.user("cap-a"), "approved")
	r.participant(h, r.user("cap-b"), "checked_in")
	p, _ := r.applicants(h, 1, "cap")

	err := fails(t, r.as(admin).BatchUpdateParticipantStatus, &batchReq{HackathonId: h, ParticipantIds: p, Status: "approved"})
	rpctest.Refused(t, "batch", err, connect.CodeAlreadyExists, "Only 0 seats left of 2; this would accept 1. Raise the capacity or accept fewer.")
	err = fails(t, r.as(admin).UpdateParticipantStatus, &updateReq{HackathonId: h, ParticipantId: p[0], Status: "approved"})
	rpctest.Refused(t, "single", err, connect.CodeAlreadyExists, "Only 0 seats left of 2; this would accept 1. Raise the capacity or accept fewer.")
	if r.status(p[0]) != "pending" {
		t.Error("a refused acceptance moved somebody")
	}
}

func TestAcceptanceWorksWhileSeatsRemainAndNamesTheOneSeatLeft(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("seat-admin", "admin")
	h := r.hackathon("seat", capacity(3))
	r.participant(h, r.user("seat-a"), "approved")
	p, _ := r.applicants(h, 3, "seat")

	err := fails(t, r.as(admin).BatchUpdateParticipantStatus, &batchReq{HackathonId: h, ParticipantIds: p, Status: "approved"})
	rpctest.Refused(t, "three into two", err, connect.CodeAlreadyExists, "Only 2 seats left of 3; this would accept 3. Raise the capacity or accept fewer.")
	if res := r.batch(t, admin, h, "approved", p[:2]...); res.Updated != 2 {
		t.Errorf("updated %d", res.Updated)
	}
	err = fails(t, r.as(admin).BatchUpdateParticipantStatus, &batchReq{HackathonId: h, ParticipantIds: p[2:], Status: "approved"})
	rpctest.Refused(t, "the last", err, connect.CodeAlreadyExists, "Only 0 seats left of 3; this would accept 1. Raise the capacity or accept fewer.")
	// Somebody who already holds a seat is not counted twice.
	if res := r.batch(t, admin, h, "approved", p[0]); res.Updated != 1 {
		t.Errorf("approving a seated person again: %+v", res)
	}
}

func TestAnEditionWithNoCapacityAcceptsEveryone(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("nocap-admin", "admin")
	h := r.hackathon("nocap")
	p, _ := r.applicants(h, 5, "nocap")
	if res := r.batch(t, admin, h, "approved", p...); res.Updated != 5 {
		t.Errorf("updated %d", res.Updated)
	}
}

// BUG in the old tests: updated was the number of ids submitted, not the number
// changed. Each write is scoped by (id, hackathon), so foreign ids are no-ops, and
// the caller is told how many rows really changed.
func TestABatchUpdateReportsHowManyParticipantsItActuallyChanged(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("batch-admin", "admin")
	h, other := r.hackathon("batch"), r.hackathon("batch-other")
	mine, _ := r.applicants(h, 1, "batch")
	foreign, _ := r.applicants(other, 2, "foreign")

	res := r.batch(t, admin, h, "approved", append(mine, foreign...)...)
	if res.Updated != 1 || res.Skipped != 2 || !res.Success {
		t.Errorf("%+v", res)
	}
	for _, id := range foreign {
		if r.status(id) != "pending" {
			t.Error("a participant of another hackathon was moved")
		}
	}
}

func TestABatchOfTwoThousandFiveHundredPassesAndOneMoreDoesNot(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("big-admin", "admin")
	h := r.hackathon("big")
	ids := make([]string, 2501)
	for i := range ids {
		ids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012x", i)
	}
	if res := r.batch(t, admin, h, "approved", ids[:2500]...); res.Updated != 0 || res.Skipped != 2500 {
		t.Errorf("%+v", res)
	}
	err := fails(t, r.as(admin).BatchUpdateParticipantStatus, &batchReq{HackathonId: h, ParticipantIds: ids, Status: "approved"})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("2501 ids: %v", err)
	}
	err = fails(t, r.as(admin).BatchUpdateParticipantStatus, &batchReq{HackathonId: h, Status: "approved"})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no ids: %v", err)
	}
}

// Checking in only reaches somebody seated: the filter is in the WHERE, so a
// selection with a few unreviewed applicants still admits everybody else. The
// arrival keeps the time of somebody who was already inside.
func TestABatchCheckInReachesOnlyTheSeatedAndKeepsTheFirstArrival(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("in-admin", "admin")
	h := r.hackathon("in")
	waiting, _ := r.applicants(h, 2, "waiting")
	seated := r.participant(h, r.user("in-seated"), "approved")
	inside := r.participant(h, r.user("in-inside"), "checked_in")
	earlier := time.Now().Add(-48 * time.Hour).Truncate(time.Millisecond)
	r.exec(`UPDATE hackathon_participant SET checked_in_at = $2 WHERE id = $1`, inside, earlier)

	res := r.batch(t, admin, h, "checked_in", append([]string{seated, inside}, waiting...)...)
	if res.Updated != 2 || res.Skipped != 2 {
		t.Errorf("%+v", res)
	}
	if r.status(seated) != "checked_in" || r.status(waiting[0]) != "pending" {
		t.Error("the wrong people were checked in")
	}
	if got := one[*time.Time](r, `SELECT checked_in_at FROM hackathon_participant WHERE id = $1`, inside); got == nil || !got.Equal(earlier) {
		t.Errorf("an arrival moved from %v to %v", earlier, got)
	}
	if got := one[*time.Time](r, `SELECT checked_in_at FROM hackathon_participant WHERE id = $1`, seated); got == nil || time.Since(*got) > time.Minute {
		t.Errorf("the arrival was not stamped: %v", got)
	}
}

func TestUpdateRefusesAParticipantOfAnotherHackathon(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("other-admin", "admin")
	h, other := r.hackathon("one"), r.hackathon("two")
	p, _ := r.applicants(other, 1, "x")
	err := fails(t, r.as(admin).UpdateParticipantStatus, &updateReq{HackathonId: h, ParticipantId: p[0], Status: "approved"})
	rpctest.Refused(t, "another hackathon", err, connect.CodeNotFound, "Participant not found")
	err = fails(t, r.as(admin).UpdateParticipantStatus, &updateReq{HackathonId: h, ParticipantId: "00000000-0000-4000-8000-000000000001", Status: "approved"})
	rpctest.Refused(t, "no such participant", err, connect.CodeNotFound, "Participant not found")
}

// Submitting a project requires checked_in, which makes it an authorisation state
// rather than a note about who turned up. Setting it on somebody still pending
// would hand them the whole event with no review having happened.
func TestCheckingInAnApplicantWhoWasNotAcceptedIsRefusedAndNamesTheRemedy(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("rem-admin", "admin")
	h := r.hackathon("rem")
	for _, status := range []string{"pending", "rejected", "waitlisted"} {
		p := r.participant(h, r.user("rem-"+status), status)
		err := fails(t, r.as(admin).UpdateParticipantStatus, &updateReq{HackathonId: h, ParticipantId: p, Status: "checked_in"})
		rpctest.Refused(t, status, err, connect.CodeAlreadyExists, "This applicant is "+status+". Accept them first — checking somebody in also lets them submit a project.")
		if r.status(p) != status {
			t.Errorf("a refused check-in moved a %s applicant to %s", status, r.status(p))
		}
	}
}

func TestCheckingInSomebodyAlreadyInsideIsOrdinaryAndKeepsTheirArrival(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("again-admin", "admin")
	h := r.hackathon("again")
	p := r.participant(h, r.user("again"), "checked_in")
	earlier := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	r.exec(`UPDATE hackathon_participant SET checked_in_at = $2 WHERE id = $1`, p, earlier)
	r.update(t, admin, h, p, "checked_in")
	if got := one[*time.Time](r, `SELECT checked_in_at FROM hackathon_participant WHERE id = $1`, p); got == nil || !got.Equal(earlier) {
		t.Errorf("the arrival moved from %v to %v", earlier, got)
	}
}

// BUG in the old code: checked_in_at was never written, so the attendees table
// rendered a permanently blank column.
func TestCheckingInRecordsWhenTheParticipantArrived(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("arrive-admin", "admin")
	h := r.hackathon("arrive")
	p := r.participant(h, r.user("arrive"), "approved")
	r.update(t, admin, h, p, "checked_in")
	if got := one[*time.Time](r, `SELECT checked_in_at FROM hackathon_participant WHERE id = $1`, p); got == nil || time.Since(*got) > time.Minute {
		t.Errorf("checked_in_at is %v", got)
	}
}

// Seats are counted from the participant rows, so rejecting one frees the seat by
// changing that row alone; no stored counter on the hackathon is written.
func TestRejectingFreesASeatWithoutWritingACounter(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("free-admin", "admin")
	h := r.hackathon("free", capacity(1))
	seated := r.participant(h, r.user("free-seated"), "approved")
	waiting, _ := r.applicants(h, 1, "free")
	before := one[time.Time](r, `SELECT updated_at FROM hackathon WHERE id = $1`, h)

	r.update(t, admin, h, seated, "rejected")
	if r.status(seated) != "rejected" {
		t.Errorf("status %s", r.status(seated))
	}
	if after := one[time.Time](r, `SELECT updated_at FROM hackathon WHERE id = $1`, h); !after.Equal(before) {
		t.Error("the hackathon row was written")
	}
	// The seat is free now.
	r.update(t, admin, h, waiting[0], "approved")
}

// hold locks the participant row in a transaction of the test's own and returns
// what releases it, so a call is made to wait on the lock between its read and its
// write. The call has read the row by then; whatever the test does under the lock
// is what the write meets when it wakes.
func (r *rig) hold(t *testing.T, participant string) (release func(statement string)) {
	t.Helper()
	tx, err := r.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT 1 FROM hackathon_participant WHERE id = $1 FOR UPDATE`, participant); err != nil {
		t.Fatal(err)
	}
	return func(statement string) {
		t.Helper()
		if statement != "" {
			if _, err := tx.Exec(t.Context(), statement, participant); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// The seated-only WHERE is checked again when the write wakes: somebody waitlisted
// them between the read and the write.
func TestACheckInIsRefusedWhenAConcurrentChangeUnseatedTheParticipant(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("race-admin", "admin")
	h := r.hackathon("race")
	p := r.participant(h, r.user("race"), "approved")
	release := r.hold(t, p)

	done := make(chan error, 1)
	go func() {
		_, err := r.as(admin).UpdateParticipantStatus(context.Background(), connect.NewRequest(&updateReq{HackathonId: h, ParticipantId: p, Status: "checked_in"}))
		done <- err
	}()
	time.Sleep(500 * time.Millisecond)
	release(`UPDATE hackathon_participant SET registration_status = 'waitlisted' WHERE id = $1`)

	rpctest.Refused(t, "unseated", <-done, connect.CodeAlreadyExists, "This applicant's status changed just now. Refresh and check again before letting them in.")
	if r.status(p) != "waitlisted" {
		t.Errorf("status %s", r.status(p))
	}
}

// flowers

// bloomSizes is how many people hold each flower, in flower order, failing on one
// who holds none or a flower that does not exist.
func (r *rig) bloomSizes(t *testing.T, ids []string) []int {
	t.Helper()
	sizes := make([]int, len(domain.Blooms))
	for _, id := range ids {
		key := r.bloom(id)
		if key == nil || domain.BloomByKey(key) == nil {
			t.Fatalf("participant %s holds the flower %v", id, key)
		}
		for i, b := range domain.Blooms {
			if b.Key == *key {
				sizes[i]++
			}
		}
	}
	return sizes
}

func spread(sizes []int) int { return slices.Max(sizes) - slices.Min(sizes) }

func TestAcceptingOneParticipantGivesThemAFlower(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("auto-one-admin", "admin")
	h := r.hackathon("auto-one")
	p, _ := r.applicants(h, 1, "ao")
	if r.bloom(p[0]) != nil {
		t.Fatal("a pending applicant holds a flower")
	}
	r.update(t, admin, h, p[0], "approved")
	r.bloomSizes(t, p)
}

func TestAWaveAndABulkStatusChangeGiveEveryoneAFlowerEvenly(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("auto-bulk-admin", "admin")
	h := r.hackathon("auto-bulk")
	ids, _ := r.applicants(h, 21, "ab")

	wave := call(t, r.as(admin).AcceptWave, &queryv1.HackathonAdminServiceAcceptWaveRequest{HackathonId: h, Size: 13})
	if wave.Accepted != 13 {
		t.Fatalf("accepted %d", wave.Accepted)
	}
	if got := spread(r.bloomSizes(t, wave.ParticipantIds)); got > 1 {
		t.Errorf("the wave is %d apart", got)
	}
	var left []string
	for _, id := range ids {
		if !slices.Contains(wave.ParticipantIds, id) {
			left = append(left, id)
			if r.bloom(id) != nil {
				t.Error("somebody left waiting holds a flower")
			}
		}
	}
	r.batch(t, admin, h, "approved", left...)
	sizes := r.bloomSizes(t, ids)
	total := 0
	for _, n := range sizes {
		total += n
	}
	if total != 21 || spread(sizes) > 1 {
		t.Errorf("flowers %v", sizes)
	}
}

func TestMassAcceptanceWithEmailGivesEveryoneAFlowerEvenly(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("auto-mass-admin", "admin")
	h := r.hackathon("auto-mass")
	ids, _ := r.applicants(h, 19, "am")
	out := call(t, r.as(admin).SendMassAcceptanceEmails, &queryv1.HackathonAdminServiceSendMassAcceptanceEmailsRequest{HackathonId: h, ParticipantIds: ids})
	if out.Approved != 19 {
		t.Fatalf("approved %d", out.Approved)
	}
	if got := spread(r.bloomSizes(t, ids)); got > 1 {
		t.Errorf("flowers are %d apart", got)
	}
}

func TestCheckingInSomebodyAlreadyAcceptedGivesThemAFlower(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("auto-status-admin", "admin")
	h := r.hackathon("auto-status")
	p := r.participant(h, r.user("asc"), "approved")
	r.update(t, admin, h, p, "checked_in")
	r.bloomSizes(t, []string{p})
}

func TestAcceptingAnyoneBackfillsThoseAcceptedEarlierWithoutAFlower(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("backfill-admin", "admin")
	h := r.hackathon("backfill")
	var everyone []string
	for i := range 11 {
		status := "approved"
		if i%3 == 0 {
			status = "checked_in"
		}
		everyone = append(everyone, r.participant(h, r.user("abf"+string(rune('a'+i))), status))
	}
	newcomer, _ := r.applicants(h, 1, "abf-new")
	r.update(t, admin, h, newcomer[0], "approved")
	sizes := r.bloomSizes(t, append(everyone, newcomer...))
	total := 0
	for _, n := range sizes {
		total += n
	}
	if total != 12 || spread(sizes) > 1 {
		t.Errorf("flowers %v", sizes)
	}
}

func TestPendingWaitlistedAndRejectedPeopleNeverGetAFlower(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("never-admin", "admin")
	h := r.hackathon("never")
	pending := r.participant(h, r.user("an-p"), "pending")
	waitlisted := r.participant(h, r.user("an-w"), "waitlisted")
	rejected := r.participant(h, r.user("an-r"), "rejected")
	accepted, _ := r.applicants(h, 3, "an-a")
	mover, _ := r.applicants(h, 1, "an-m")

	r.batch(t, admin, h, "approved", accepted...)
	// Moving somebody to a status that is not accepted assigns nothing either.
	r.update(t, admin, h, mover[0], "waitlisted")

	for _, id := range []string{pending, waitlisted, rejected, mover[0]} {
		if r.bloom(id) != nil {
			t.Errorf("%s holds a flower", id)
		}
	}
	r.bloomSizes(t, accepted)
}

func TestAFlowerSomebodyHoldsIsNeverChanged(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("keep-admin", "admin")
	h := r.hackathon("keep")
	// Piled onto one flower, far from balanced: a rebalance would move them.
	var held []string
	for i := range 6 {
		p := r.participant(h, r.user("ak"+string(rune('a'+i))), "approved")
		r.exec(`UPDATE hackathon_participant SET food_group = 'rose' WHERE id = $1`, p)
		held = append(held, p)
	}
	others, _ := r.applicants(h, 16, "ak-o")
	r.batch(t, admin, h, "approved", others...)
	for _, id := range held {
		if got := r.bloom(id); got == nil || *got != "rose" {
			t.Errorf("a flower was changed to %v", got)
		}
	}
	// Every newcomer has a flower, and they fill the other flowers first.
	sizes := r.bloomSizes(t, others)
	if i := slices.IndexFunc(domain.Blooms, func(b domain.Bloom) bool { return b.Key == "rose" }); sizes[i] != 0 {
		t.Errorf("newcomers took the crowded flower: %v", sizes)
	}
}

// eviction

func TestAStatusChangeEvictsExactlyTheKeysItMoves(t *testing.T) {
	t.Parallel()
	c := cache.New(cache.Options{})
	defer c.Close()
	for _, key := range []string{"hackathon:H", "hackathon:H:participants", "hackathon:H:analytics", "hackathon:registrations:u1", "hackathon:registrations:u2"} {
		c.Set(key, 1, time.Minute)
	}
	// Everything else survives: the venue-wide events list, another edition, another person.
	for _, key := range []string{"hackathons:list", "hackathon:H:events", "hackathon:OTHER", "hackathon:OTHER:participants", "hackathon:registrations:u3"} {
		c.Set(key, 1, time.Minute)
	}
	hackathonadmin.EvictParticipantCaches(c, "H", []string{"u1", "u2", "u1"})
	for _, key := range []string{"hackathon:H", "hackathon:H:participants", "hackathon:H:analytics", "hackathon:registrations:u1", "hackathon:registrations:u2"} {
		if _, ok := cache.Get[int](c, key); ok {
			t.Errorf("%s survived", key)
		}
	}
	for _, key := range []string{"hackathons:list", "hackathon:H:events", "hackathon:OTHER", "hackathon:OTHER:participants", "hackathon:registrations:u3"} {
		if _, ok := cache.Get[int](c, key); !ok {
			t.Errorf("%s was evicted", key)
		}
	}
}

func TestABatchApprovalLeavesTheCheckedInWhereTheyAre(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("keep-admin", "admin")
	h := r.hackathon("keep")
	inside := r.participant(h, r.user("keep-inside"), "checked_in")
	if res := r.batch(t, admin, h, "approved", inside); res.Updated != 0 || res.Skipped != 1 || r.status(inside) != "checked_in" {
		t.Errorf("%+v, now %s", res, r.status(inside))
	}
}
