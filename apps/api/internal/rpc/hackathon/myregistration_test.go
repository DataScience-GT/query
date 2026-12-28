// ports: packages/api/src/.internal-tests/participant-edge.test.ts (Withdrawing a registration, Confirming attendance, Editing a pending application), hot-path-round-trips.db.test.ts (hackathon.myRegistrations), routers.test.ts (myRegistrations), discord-link.db.test.ts (a hacker who withdraws loses the hacker roles)
package hackathon_test

import (
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

// between runs f as a request that reads and then writes, with another request's
// write landing in the gap: stmt, an update of the row f reads, is run in a
// transaction that holds its lock, f reads the old row freely and blocks at its
// own write, and the write commits once f is waiting. Postgres then looks at the
// row again under f's conditions, which is what they are there for.
func (r *rig) between(stmt string, args []any, f func()) {
	r.t.Helper()
	tx, err := r.pool.Begin(r.t.Context())
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := tx.Exec(r.t.Context(), stmt, args...); err != nil {
		r.t.Fatal(err)
	}
	var done sync.WaitGroup
	done.Go(f)
	time.Sleep(500 * time.Millisecond)
	if err := tx.Commit(r.t.Context()); err != nil {
		r.t.Fatal(err)
	}
	done.Wait()
}

// pending is a registered applicant with a resume on file, for the edit cases.
func (r *rig) pending(tag string) (h, u, p string) {
	h, u = r.openEdition(tag), r.user("a")
	p = r.participant(h, u, "pending")
	return h, u, p
}

func TestUpdateMyRegistrationReplacesTheAnswersOfAPendingApplication(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, p := r.pending("edit")
	in := edit(application(h))
	in.Phone, in.Major = "555-0199", "Mathematics"
	if got := call(t, r.as(u).UpdateMyRegistration, in); !got.Success {
		t.Fatalf("got %v", got)
	}
	var phone, major, st string
	if err := r.pool.QueryRow(t.Context(), `SELECT phone, major, registration_status FROM hackathon_participant WHERE id = $1`, p).Scan(&phone, &major, &st); err != nil {
		t.Fatal(err)
	}
	if phone != "555-0199" || major != "Mathematics" || st != "pending" {
		t.Errorf("stored %s %s %s", phone, major, st)
	}
}

// The answers are replaced whole, as the form resubmits every field, so an
// optional one left blank clears what was there.
func TestUpdateMyRegistrationClearsAnOptionalAnswerThatWasLeftBlank(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, p := r.pending("blank")
	r.exec(`UPDATE hackathon_participant SET pronouns = 'she/her', resume_url = 'https://x.test/cv', shirt_size = 'M', ramadan_fasting = 'Yes', needs_hardware = true, first_generation = true WHERE id = $1`, p)
	r.exec(`INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes) VALUES ($1, 'k', 'cv.pdf', 10)`, u)
	in := edit(application(h))
	in.Pronouns, in.ResumeUrl, in.ShirtSize, in.RamadanFasting = nil, new(""), nil, nil
	call(t, r.as(u).UpdateMyRegistration, in)
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND pronouns IS NULL AND resume_url IS NULL AND shirt_size IS NULL AND ramadan_fasting IS NULL AND needs_hardware = false AND first_generation = false`, p); n != 1 {
		t.Errorf("not cleared")
	}
}

func TestUpdateMyRegistrationRefusesAnApplicationWithNoResumeLinkAndNoUpload(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, p := r.pending("noresume")
	in := edit(application(h))
	in.ResumeUrl = new("")
	refused(t, "no resume", r.as(u).UpdateMyRegistration, in, connect.CodeInvalidArgument, "Upload your resume or paste a link to it.")
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND first_name IS NULL`, p); n != 1 {
		t.Errorf("written anyway")
	}
}

// The consents were needed to submit and stay as given.
func TestUpdateMyRegistrationLeavesTheConsentsAndTheStatusAlone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, p := r.pending("consents")
	r.exec(`UPDATE hackathon_participant SET agree_to_code_of_conduct = true, mlh_code_of_conduct = true, mlh_data_sharing = true WHERE id = $1`, p)
	call(t, r.as(u).UpdateMyRegistration, edit(application(h)))
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND registration_status = 'pending' AND agree_to_code_of_conduct AND mlh_code_of_conduct AND mlh_data_sharing AND hackathon_id = $2 AND user_id = $3`, p, h, u); n != 1 {
		t.Errorf("changed")
	}
}

func TestUpdateMyRegistrationEvictsOnlyThisPersonsRegistrationList(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, _ := r.pending("evict-edit")
	r.cache.Set("hackathon:registrations:"+u, []string{"cached"}, time.Minute)
	r.cache.Set("hackathon:registrations:other_user", []string{"cached"}, time.Minute)
	call(t, r.as(u).UpdateMyRegistration, edit(application(h)))
	if cached(r, "hackathon:registrations:"+u) || !cached(r, "hackathon:registrations:other_user") {
		t.Errorf("mine kept %v, other's kept %v", cached(r, "hackathon:registrations:"+u), cached(r, "hackathon:registrations:other_user"))
	}
}

func TestUpdateMyRegistrationHoldsTheNewAnswersToTheRulesTheFormHad(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, p := r.pending("rules")
	in := edit(application(h))
	in.WhyAttend = "   "
	_, err := r.as(u).UpdateMyRegistration(t.Context(), connect.NewRequest(in))
	if got := violations(err); len(got) != 1 || got[0] != "Tell us what you hope to learn or gain" {
		t.Errorf("got %v", got)
	}
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND first_name IS NULL`, p); n != 1 {
		t.Errorf("written anyway")
	}
}

// Once an organiser decides, the answers are what they decided on.
func TestUpdateMyRegistrationRefusesOnceTheApplicationIsReviewed(t *testing.T) {
	t.Parallel()
	for _, st := range []string{"approved", "waitlisted", "rejected", "checked_in"} {
		t.Run(st, func(t *testing.T) {
			r := newRig(t)
			h, u, p := r.pending("reviewed")
			r.exec(`UPDATE hackathon_participant SET registration_status = $2 WHERE id = $1`, p, st)
			refused(t, st, r.as(u).UpdateMyRegistration, edit(application(h)), connect.CodePermissionDenied, "Your application has been reviewed, so it can't be edited.")
		})
	}
}

func TestUpdateMyRegistrationRefusesOnceRegistrationHasClosed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, _ := r.pending("closed-edit")
	const message = "Registration has closed, so applications can't be edited."
	r.exec(`UPDATE hackathon SET status = 'in_progress' WHERE id = $1`, h)
	refused(t, "in progress", r.as(u).UpdateMyRegistration, edit(application(h)), connect.CodeInvalidArgument, message)
	r.exec(`UPDATE hackathon SET status = 'open', registration_deadline = now() - interval '1 hour' WHERE id = $1`, h)
	refused(t, "after the deadline", r.as(u).UpdateMyRegistration, edit(application(h)), connect.CodeInvalidArgument, message)
}

// The registration is looked up by the caller's own user id, so somebody else's
// application is simply not found.
func TestUpdateMyRegistrationOnlyEverLooksAtTheCallersOwnRegistration(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, _, p := r.pending("own")
	refused(t, "stranger", r.as(r.user("b")).UpdateMyRegistration, edit(application(h)), connect.CodeNotFound, "You are not registered for this hackathon.")
	refused(t, "unknown edition", r.as(r.user("c")).UpdateMyRegistration, edit(application(unknown)), connect.CodeNotFound, "Hackathon not found")
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND first_name IS NULL`, p); n != 1 {
		t.Errorf("someone else's application was written")
	}
}

// An organiser decided between the read and the write: the WHERE carries the
// status, matches nothing, and the decision stands.
func TestUpdateMyRegistrationRefusesWhenItWasReviewedAfterBeingRead(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, p := r.pending("raced-edit")
	var err error
	r.between(`UPDATE hackathon_participant SET registration_status = 'approved' WHERE id = $1`, []any{p}, func() {
		_, err = r.as(u).UpdateMyRegistration(t.Context(), connect.NewRequest(edit(application(h))))
	})
	rpctest.Refused(t, "raced", err, connect.CodeAlreadyExists, "Your application was reviewed just now, so it can't be edited. Refresh the page.")
	if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND first_name IS NULL AND registration_status = 'approved'`, p); n != 1 {
		t.Errorf("the decision did not stand")
	}
}

func TestWithdrawRegistrationRemovesAPendingApplicantWhoHasNothingAttached(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, _ := r.pending("withdraw")
	r.cache.Set("hackathon:registrations:"+u, "mine", time.Minute)
	r.cache.Set("hackathon:"+h+":participants", "roster", time.Minute)
	if got := call(t, r.as(u).WithdrawRegistration, &queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h}); !got.Success {
		t.Errorf("got %v", got)
	}
	if r.count(`SELECT count(*) FROM hackathon_participant`) != 0 {
		t.Error("still registered")
	}
	if cached(r, "hackathon:registrations:"+u) || cached(r, "hackathon:"+h+":participants") {
		t.Error("the caches were kept")
	}
	refused(t, "again", r.as(u).WithdrawRegistration, &queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h}, connect.CodeNotFound, "You are not registered for this hackathon.")
}

// A badge scan or a team join can land between the read and the delete: the
// conditions carried into the DELETE match nothing, and nothing is lost.
func TestWithdrawRegistrationRefusesWhenTheRegistrationChangedAfterItWasRead(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, p := r.pending("raced-withdraw")
	r.exec(`UPDATE hackathon_participant SET registration_status = 'approved' WHERE id = $1`, p)
	var err error
	r.between(`UPDATE hackathon_participant SET registration_status = 'checked_in' WHERE id = $1`, []any{p}, func() {
		_, err = r.as(u).WithdrawRegistration(t.Context(), connect.NewRequest(&queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h}))
	})
	rpctest.Refused(t, "raced", err, connect.CodeAlreadyExists, "Your registration changed just now. Refresh the page and try again.")
	if r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1`, p) != 1 {
		t.Error("deleted anyway")
	}
}

func TestWithdrawRegistrationRefusesOnceThePersonIsPartOfTheEvent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("part-of")
	team := r.id(`INSERT INTO hackathon_team (hackathon_id, name, captain_id) VALUES ($1, 'T', $2) RETURNING id`, h, r.user("captain"))
	for _, c := range []struct {
		what, status string
		teamed       bool
		message      string
	}{
		{"a team member", "approved", true, "Leave your team first, then withdraw."},
		{"somebody already checked in", "checked_in", false, "You have already checked in. Ask an organizer if you need to leave the event."},
		// Withdrawing deletes the row, and registering again makes a fresh pending one
		// that a wave would take. That is a way round a rejection or a waitlist.
		{"a rejected applicant", "rejected", false, "Your application has been decided, so it can't be withdrawn. Email hello@hacklytics.io if you need help."},
		{"a waitlisted applicant", "waitlisted", false, "Your application has been decided, so it can't be withdrawn. Email hello@hacklytics.io if you need help."},
	} {
		u := r.user(c.status + "-w")
		p := r.participant(h, u, c.status)
		if c.teamed {
			r.exec(`UPDATE hackathon_participant SET team_id = $2 WHERE id = $1`, p, team)
		}
		refused(t, c.what, r.as(u).WithdrawRegistration, &queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h}, connect.CodePermissionDenied, c.message)
		if r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1`, p) != 1 {
			t.Errorf("%s: deleted", c.what)
		}
	}
}

func TestWithdrawRegistrationRefusesWhileTheyHaveAProjectOrTheEventIsOver(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u, p := r.pending("project")
	r.exec(`INSERT INTO hackathon_project (hackathon_id, submitted_by_id, name, description) VALUES ($1, $2, 'P', 'A project of mine')`, h, p)
	refused(t, "project", r.as(u).WithdrawRegistration, &queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h}, connect.CodePermissionDenied, "Withdraw your project first, then your registration.")
	r.exec(`DELETE FROM hackathon_project`)
	// A finished event's registrations are its record of who took part.
	for _, st := range []string{"completed", "cancelled"} {
		r.exec(`UPDATE hackathon SET status = $2 WHERE id = $1`, h, st)
		refused(t, st, r.as(u).WithdrawRegistration, &queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h}, connect.CodePermissionDenied, "This hackathon is over, so registrations can't be withdrawn.")
	}
}

func TestWithdrawRegistrationTakesTheHackerRolesBackAndOwesTheSyncWhenDiscordIsDown(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("discord")
	u := r.user("linked")
	r.participant(h, u, "approved")
	r.link(u, h, "d-linked")
	if r.roles("d-linked").Accepted != 1 {
		t.Fatalf("not linked: %v", r.roles("d-linked"))
	}
	call(t, r.as(u).WithdrawRegistration, &queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h})
	if got := r.roles("d-linked"); got != (domain.Metadata{}) {
		t.Errorf("still holds %v", got)
	}

	// With Discord down the change itself leaves the debt.
	h2 := r.openEdition("discord-down")
	u2 := r.user("linked-down")
	r.participant(h2, u2, "approved")
	r.link(u2, h2, "d-linked-down")
	r.world.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	call(t, r.as(u2).WithdrawRegistration, &queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: h2})
	if n := r.count(`SELECT count(*) FROM discord_link WHERE user_id = $1 AND roles_sig IS NULL`, u2); n != 1 {
		t.Errorf("the link is not marked pending")
	}
}

func TestConfirmAttendanceStampsAnAcceptedHackersRegistration(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("confirm")
	for _, st := range []string{"approved", "checked_in"} {
		u := r.user("confirm-" + st)
		p := r.participant(h, u, st)
		got := call(t, r.as(u).ConfirmAttendance, &queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h})
		if n := r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND attendance_confirmed_at = $2`, p, got.ConfirmedAt.AsTime()); n != 1 {
			t.Errorf("%s: the stamp %v is not what is stored", st, got.ConfirmedAt)
		}
	}
}

func TestConfirmAttendanceKeepsTheFirstAnswerAndWritesNothingTheSecondTime(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("again")
	u := r.user("a")
	p := r.participant(h, u, "approved")
	first := call(t, r.as(u).ConfirmAttendance, &queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h})
	r.exec(`UPDATE hackathon_participant SET attendance_confirmed_at = now() - interval '1 day' WHERE id = $1`, p)
	stored := r.id(`SELECT updated_at::text FROM hackathon_participant WHERE id = $1`, p)
	time.Sleep(10 * time.Millisecond)
	second := call(t, r.as(u).ConfirmAttendance, &queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h})
	if second.ConfirmedAt.AsTime().Equal(first.ConfirmedAt.AsTime()) || r.id(`SELECT updated_at::text FROM hackathon_participant WHERE id = $1`, p) != stored {
		t.Errorf("the second answer replaced the first, or wrote: %v then %v", first.ConfirmedAt, second.ConfirmedAt)
	}
	if time.Since(second.ConfirmedAt.AsTime()) < 23*time.Hour {
		t.Errorf("answered %v, not the stored stamp", second.ConfirmedAt)
	}
}

func TestConfirmAttendanceEvictsOnlyThisPersonsRegistrationList(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("evict-confirm")
	u := r.user("a")
	r.participant(h, u, "approved")
	r.cache.Set("hackathon:registrations:"+u, []string{"cached"}, time.Minute)
	r.cache.Set("hackathon:registrations:other_user", []string{"cached"}, time.Minute)
	r.cache.Set("hackathon:"+h+":participants", []string{"cached"}, time.Minute)
	call(t, r.as(u).ConfirmAttendance, &queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h})
	if cached(r, "hackathon:registrations:"+u) || !cached(r, "hackathon:registrations:other_user") || !cached(r, "hackathon:"+h+":participants") {
		t.Error("evicted too much or too little")
	}
}

func TestConfirmAttendanceRefusesWhoIsNotAccepted(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("not-accepted")
	for _, st := range []string{"pending", "waitlisted", "rejected"} {
		u := r.user(st)
		p := r.participant(h, u, st)
		refused(t, st, r.as(u).ConfirmAttendance, &queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h}, connect.CodePermissionDenied, "Only accepted hackers can confirm they are coming.")
		if r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND attendance_confirmed_at IS NULL`, p) != 1 {
			t.Errorf("%s: stamped", st)
		}
	}
	refused(t, "never registered", r.as(r.user("nobody")).ConfirmAttendance, &queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h}, connect.CodeNotFound, "You are not registered for this hackathon.")
}

func TestConfirmAttendanceRefusesOnceTheEventIsOver(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("over-confirm")
	u := r.user("a")
	p := r.participant(h, u, "approved")
	for _, st := range []string{"completed", "cancelled"} {
		r.exec(`UPDATE hackathon SET status = $2 WHERE id = $1`, h, st)
		refused(t, st, r.as(u).ConfirmAttendance, &queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h}, connect.CodePermissionDenied, "This hackathon is over, so there is nothing to confirm.")
	}
	if r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND attendance_confirmed_at IS NULL`, p) != 1 {
		t.Error("stamped anyway")
	}
}

// Rejected between the read and the write: the WHERE matches nothing, and the
// stamp must not be reported as taken.
func TestConfirmAttendanceRefusesWhenTheRegistrationChangedAfterItWasRead(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("raced-confirm")
	u := r.user("a")
	p := r.participant(h, u, "approved")
	var err error
	r.between(`UPDATE hackathon_participant SET registration_status = 'rejected' WHERE id = $1`, []any{p}, func() {
		_, err = r.as(u).ConfirmAttendance(t.Context(), connect.NewRequest(&queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: h}))
	})
	rpctest.Refused(t, "raced", err, connect.CodeAlreadyExists, "Your registration changed just now. Refresh the page and try again.")
	if r.count(`SELECT count(*) FROM hackathon_participant WHERE id = $1 AND attendance_confirmed_at IS NULL`, p) != 1 {
		t.Error("stamped anyway")
	}
}

// The list and the team's size come in one read.
func TestMyRegistrationsReadsTheListAndTheTeamCountsInOneRoundTrip(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("mine")
	captain, mate, solo, loner := r.user("captain"), r.user("mate"), r.user("solo"), r.user("loner")
	team := r.id(`INSERT INTO hackathon_team (hackathon_id, name, captain_id, max_members) VALUES ($1, 'T', $2, 4) RETURNING id`, h, captain)
	for _, u := range []string{captain, mate} {
		r.exec(`UPDATE hackathon_participant SET team_id = $1 WHERE id = $2`, team, r.participant(h, u, "approved"))
	}
	r.participant(h, solo, "approved")

	got := call(t, r.counted(captain).MyRegistrations, &queryv1.HackathonServiceMyRegistrationsRequest{}).Items
	if n := r.trips(); n != 1 {
		t.Errorf("%d round trips", n)
	}
	if len(got) != 1 || got[0].Team.GetId() != team || got[0].Team.CurrentMembers != 2 || got[0].Team.MaxMembers != 4 || got[0].Team.CaptainId != captain || got[0].Hackathon.Id != h {
		t.Errorf("got %v", got)
	}
	// A solo registration has no team, and no registration is an empty list.
	if got := call(t, r.as(solo).MyRegistrations, &queryv1.HackathonServiceMyRegistrationsRequest{}).Items; len(got) != 1 || got[0].Team != nil || got[0].TeamId != nil {
		t.Errorf("solo: %v", got)
	}
	if got := call(t, r.as(loner).MyRegistrations, &queryv1.HackathonServiceMyRegistrationsRequest{}).Items; len(got) != 0 {
		t.Errorf("loner: %v", got)
	}
}

func TestMyRegistrationsListsTheNewestFirstAndOnlyTheCallers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.user("a")
	first, second := r.openEdition("first"), r.openEdition("second")
	r.exec(`INSERT INTO hackathon_participant (hackathon_id, user_id, registered_at) VALUES ($1, $2, now() - interval '2 days'), ($3, $2, now())`, first, u, second)
	r.participant(second, r.user("b"), "approved")
	got := call(t, r.as(u).MyRegistrations, &queryv1.HackathonServiceMyRegistrationsRequest{}).Items
	if len(got) != 2 || got[0].HackathonId != second || got[1].HackathonId != first {
		t.Errorf("got %v", got)
	}
}

// What the portal reads of a registration is the edition and the team, never the
// application: the phone, the essays and the emergency contact are the viewer's own
// data, but no screen draws them from here.
func TestMyRegistrationsCarriesNoneOfTheApplicationAnswers(t *testing.T) {
	t.Parallel()
	shown := map[string]bool{}
	for _, m := range []*queryv1.HackathonServiceRegistration{{}} {
		fields := m.ProtoReflect().Descriptor().Fields()
		for i := range fields.Len() {
			shown[string(fields.Get(i).Name())] = true
		}
	}
	for _, private := range []string{"phone", "why_attend", "emergency_contact", "race", "resume_url"} {
		if shown[private] {
			t.Errorf("%s is shipped", private)
		}
	}
	hackathon := (&queryv1.HackathonServiceRegistrationHackathon{}).ProtoReflect().Descriptor().Fields()
	if hackathon.ByName("rules") != nil || hackathon.ByName("prizes") != nil {
		t.Error("the edition's rules or prizes are shipped")
	}
}

func cached(r *rig, key string) bool {
	_, ok := cacheGet(r, key)
	return ok
}
