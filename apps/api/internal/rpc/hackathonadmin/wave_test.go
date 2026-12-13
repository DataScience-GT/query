// ports: packages/api/src/.internal-tests/participant-edge.test.ts (Acceptance waves; Bans and existing applications: keeps banned applicants out of an acceptance wave)
package hackathonadmin_test

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

type waveReq = queryv1.HackathonAdminServiceAcceptWaveRequest

func (r *rig) wave(t *testing.T, admin, hackathon string, size int32) *queryv1.HackathonAdminServiceAcceptWaveResponse {
	t.Helper()
	return call(t, r.as(admin).AcceptWave, &waveReq{HackathonId: hackathon, Size: size})
}

func TestAWaveAcceptsTheOldestPendingApplicantsAndStampsThemAsOneWave(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("wave-admin", "admin")
	h := r.hackathon("wave")
	ids, _ := r.applicants(h, 5, "w")

	res := r.wave(t, admin, h, 2)
	if res.Wave != 1 || res.Accepted != 2 || !slices.Equal(res.ParticipantIds, ids[:2]) || res.Message != "Wave 1: 2 accepted. They are not emailed yet." {
		t.Errorf("%+v", res)
	}
	for i, id := range ids {
		want, wave := "pending", (*int)(nil)
		if i < 2 {
			want, wave = "approved", ptr(1)
		}
		if got := r.status(id); got != want {
			t.Errorf("applicant %d is %s, want %s", i, got, want)
		}
		if got := one[*int](r, `SELECT acceptance_wave FROM hackathon_participant WHERE id = $1`, id); (got == nil) != (wave == nil) || got != nil && *got != *wave {
			t.Errorf("applicant %d is in wave %v", i, got)
		}
	}
	if r.audits("hackathon.acceptWave") != 1 || len(r.outbox.Sent()) != 0 {
		t.Error("a wave is audited and mails nobody")
	}
}

func TestTheNextWaveIsNumberedFromTheHighestAlreadyUsed(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("wave-admin", "admin")
	h := r.hackathon("wave")
	r.applicants(h, 3, "w")
	r.exec(`UPDATE hackathon_participant SET acceptance_wave = 2, registration_status = 'approved' WHERE id = (SELECT id FROM hackathon_participant WHERE hackathon_id = $1 ORDER BY registered_at LIMIT 1)`, h)
	if res := r.wave(t, admin, h, 1); res.Wave != 3 {
		t.Errorf("wave %d", res.Wave)
	}
}

// Two organisers taking waves at once get disjoint applicants and their own
// numbers: the edition is locked, and SKIP LOCKED keeps the picks apart.
func TestTwoWavesAtOnceTakeDisjointApplicantsAndTheirOwnNumbers(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("wave-admin", "admin")
	other := r.staff("wave-admin2", "admin")
	h := r.hackathon("wave")
	ids, _ := r.applicants(h, 6, "w")

	var wg sync.WaitGroup
	got := make([]*queryv1.HackathonAdminServiceAcceptWaveResponse, 2)
	for i, who := range []string{admin, other} {
		wg.Go(func() { got[i] = r.wave(t, who, h, 3) })
	}
	wg.Wait()
	all := append(slices.Clone(got[0].ParticipantIds), got[1].ParticipantIds...)
	if len(all) != 6 || len(slices.Compact(slices.Sorted(slices.Values(all)))) != 6 {
		t.Errorf("the waves took %v", all)
	}
	if waves := slices.Sorted(slices.Values([]int32{got[0].Wave, got[1].Wave})); !slices.Equal(waves, []int32{1, 2}) {
		t.Errorf("the waves are numbered %v", waves)
	}
	for _, id := range ids {
		if r.status(id) != "approved" {
			t.Error("somebody was not accepted")
		}
	}
}

func TestAWaveSaysSoPlainlyWhenNothingIsLeftToAcceptAndWritesNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("wave-admin", "admin")
	h := r.hackathon("wave")
	r.participant(h, r.user("done"), "approved")
	res := r.wave(t, admin, h, 50)
	if res.Accepted != 0 || len(res.ParticipantIds) != 0 || res.Message != "No pending applications left to accept." || res.Wave != 1 {
		t.Errorf("%+v", res)
	}
	if r.audits("hackathon.acceptWave") != 0 {
		t.Error("an empty wave was audited")
	}
}

// Never past capacity: a wave fills what is left and no more.
func TestAWaveNeverGoesPastCapacity(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("wave-admin", "admin")
	h := r.hackathon("wave", capacity(3))
	r.participant(h, r.user("seated"), "approved")
	r.applicants(h, 4, "w")
	if res := r.wave(t, admin, h, 10); res.Accepted != 2 {
		t.Errorf("accepted %d of the 2 seats left", res.Accepted)
	}
	res := r.wave(t, admin, h, 10)
	if res.Accepted != 0 || res.Message != "Every seat is taken. Raise the capacity to accept more." {
		t.Errorf("%+v", res)
	}
}

// A ban rejects existing applications, but one made before that shipped, or by
// other means, must not be accepted.
func TestAWaveKeepsBannedApplicantsOut(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("wave-admin", "admin")
	h := r.hackathon("wave")
	ids, users := r.applicants(h, 3, "w")
	r.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ($1, 'test')`, strings.TrimPrefix(users[0], "ha-")+"@example.test")
	// The ban matches the address in any case.
	r.exec(`UPDATE "user" SET email = upper(email) WHERE id = $1`, users[0])

	res := r.wave(t, admin, h, 3)
	if res.Accepted != 2 || slices.Contains(res.ParticipantIds, ids[0]) {
		t.Errorf("%+v", res)
	}
	if r.status(ids[0]) != "pending" {
		t.Error("a banned applicant was accepted")
	}
}

func TestAWaveIsRefusedLargerThanOneMailableBatchAndForAnUnknownHackathon(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("wave-admin", "admin")
	h := r.hackathon("wave")
	for _, size := range []int32{0, 501, -1} {
		if err := fails(t, r.as(admin).AcceptWave, &waveReq{HackathonId: h, Size: size}); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("size %d: %v", size, err)
		}
	}
	err := fails(t, r.as(admin).AcceptWave, &waveReq{HackathonId: "00000000-0000-4000-8000-000000000001", Size: 1})
	rpctest.Refused(t, "no such hackathon", err, connect.CodeNotFound, "Hackathon not found")
	if res := r.wave(t, admin, h, 500); res.Accepted != 0 {
		t.Errorf("500: %+v", res)
	}
}

func TestAWaveIsForAdminsOnly(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	h := r.hackathon("wave")
	member := r.user("member")
	err := fails(t, r.as(member).AcceptWave, &waveReq{HackathonId: h, Size: 10})
	rpctest.Refused(t, "a member", err, connect.CodePermissionDenied, "Admin access required")
	err = fails(t, r.as("").AcceptWave, &waveReq{HackathonId: h, Size: 10})
	rpctest.Refused(t, "anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
}

func TestWaveStatusReportsWhatTheNextWaveWouldTakeAndWhatThePreviousOnesDid(t *testing.T) {
	t.Parallel()
	r := newRig(t, nil)
	admin := r.staff("wave-admin", "admin")
	h := r.hackathon("wave")
	status := func() *queryv1.HackathonAdminServiceWaveStatusResponse {
		return call(t, r.as(admin).WaveStatus, &queryv1.HackathonAdminServiceWaveStatusRequest{HackathonId: h})
	}
	if s := status(); s.Pending != 0 || s.Accepted != 0 || len(s.Waves) != 0 || s.NextWave != 1 {
		t.Errorf("empty: %+v", s)
	}
	ids, _ := r.applicants(h, 5, "ws")
	r.wave(t, admin, h, 2)
	r.wave(t, admin, h, 1)
	r.mass(t, admin, h, false, ids[0])
	r.participant(h, r.user("checked"), "checked_in")

	s := status()
	if s.Pending != 2 || s.Accepted != 4 || s.NextWave != 3 || len(s.Waves) != 2 {
		t.Fatalf("%+v", s)
	}
	if w := s.Waves[0]; w.Wave != 1 || w.Accepted != 2 || w.Emailed != 1 {
		t.Errorf("wave 1 %+v", w)
	}
	if w := s.Waves[1]; w.Wave != 2 || w.Accepted != 1 || w.Emailed != 0 {
		t.Errorf("wave 2 %+v", w)
	}
}
