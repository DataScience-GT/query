// ports: packages/api/src/.internal-tests/volunteer.db.test.ts (organizer decisions, the roster)
package volunteer_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

func TestApprovingWritesOneAuditRowAndSendsOneEmailHoweverOftenItIsClicked(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "approve"), r.user(t, "approve-admin", "admin"), r.user(t, "approve")
	id := r.apply(t, u, h, venue())

	first, err := r.decide(t, admin, id, "approved")
	if err != nil || first.Status != "approved" || !first.Changed || !first.Success {
		t.Fatalf("first: %v, %v", first, err)
	}
	second, err := r.decide(t, admin, id, "approved")
	if err != nil || second.Status != "approved" || second.Changed {
		t.Fatalf("second: %v, %v", second, err)
	}

	row := r.application(t, u, h)
	if row.status != "approved" || row.reviewedBy == nil || *row.reviewedBy != admin || row.reviewedAt == nil {
		t.Errorf("row %+v", row)
	}
	audit := r.audits(t, "volunteer.approve", id)
	if len(audit) != 1 || audit[0]["hackathonId"] != h || audit[0]["applicantId"] != u || audit[0]["from"] != "pending" {
		t.Errorf("audit %v", audit)
	}
	var by, severity string
	r.scan(t, `SELECT user_id, severity::text FROM audit_logs WHERE action = 'volunteer.approve' AND resource_id = $1`, id)(&by, &severity)
	if by != admin || severity != "info" {
		t.Errorf("audit by %q, severity %q", by, severity)
	}

	sent := r.out.Sent()
	if len(sent) != 1 || sent[0].To != "approve@gatech.edu" || !strings.Contains(sent[0].Paragraphs[0], "Hacklytics VOL approve") || !strings.Contains(strings.Join(sent[0].Paragraphs, " "), "in person") {
		t.Fatalf("sent %+v", sent)
	}
	if want := origin + "/hackathons/hacklytics-vol-approve/volunteer"; sent[0].CTAURL != want {
		t.Errorf("link %q, want %q", sent[0].CTAURL, want)
	}
	if !approved(t, r, u, h) {
		t.Error("not approved")
	}
}

func approved(t *testing.T, r *rig, user, hackathon string) bool {
	t.Helper()
	ok, _ := approvedFor(t, r, user, hackathon)
	return ok
}

func TestTheApprovalEmailSaysHowTheVolunteerOfferedToHelp(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "approve-mode"), r.user(t, "approve-mode-admin", "admin")
	online, mixed := r.user(t, "approve-mode-online"), r.user(t, "approve-mode-both")
	for _, p := range []struct {
		user string
		a    *queryv1.VolunteerServiceAnswers
	}{{online, mentor()}, {mixed, both()}} {
		if _, err := r.decide(t, admin, r.apply(t, p.user, h, p.a), "approved"); err != nil {
			t.Fatal(err)
		}
	}
	sent := r.out.Sent()
	if len(sent) != 2 || sent[0].To != online+"@gatech.edu" || sent[1].To != mixed+"@gatech.edu" {
		t.Fatalf("sent %+v", sent)
	}
	if !strings.Contains(sent[0].Paragraphs[1], "online mentor") || strings.Contains(sent[0].Paragraphs[1], "in person") {
		t.Errorf("online: %q", sent[0].Paragraphs[1])
	}
	if !strings.Contains(sent[1].Paragraphs[1], "both ways") {
		t.Errorf("both: %q", sent[1].Paragraphs[1])
	}
}

func TestApprovingDoesNotGiveTheScannerStaffTier(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "no-tier"), r.user(t, "no-tier-admin", "admin"), r.user(t, "no-tier")
	if _, err := r.decide(t, admin, r.apply(t, u, h, venue()), "approved"); err != nil {
		t.Fatal(err)
	}
	if n := r.count(t, `SELECT count(*) FROM admin WHERE user_id = $1`, u); n != 0 {
		t.Errorf("%d staff rows", n)
	}
}

func TestDecliningWritesOneAuditRowAndSendsOnePoliteEmail(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "decline"), r.user(t, "decline-admin", "super_admin"), r.user(t, "decline")
	id := r.apply(t, u, h, venue())

	for range 2 {
		if _, err := r.decide(t, admin, id, "declined"); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.application(t, u, h).status; got != "declined" || len(r.audits(t, "volunteer.decline", id)) != 1 {
		t.Errorf("status %q, %d audit rows", got, len(r.audits(t, "volunteer.decline", id)))
	}
	sent := r.out.Sent()
	want := mail.VolunteerDeclined("decline@gatech.edu", "Hacklytics VOL decline")
	if len(sent) != 1 || sent[0].Subject != want.Subject || sent[0].To != want.To {
		t.Errorf("sent %+v", sent)
	}
	if approved(t, r, u, h) {
		t.Error("still approved")
	}
}

func TestADecisionCanBeReversedAndEachRealChangeIsMailed(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "reverse"), r.user(t, "reverse-admin", "admin"), r.user(t, "reverse")
	id := r.apply(t, u, h, venue())

	for _, d := range []string{"declined", "approved"} {
		if _, err := r.decide(t, admin, id, d); err != nil {
			t.Fatal(err)
		}
	}
	sent := r.out.Sent()
	if got := r.application(t, u, h).status; got != "approved" || len(sent) != 2 ||
		sent[0].Subject != mail.VolunteerDeclined(u+"@gatech.edu", "Hacklytics VOL reverse").Subject || !strings.HasPrefix(sent[1].Subject, "You're confirmed") {
		t.Errorf("status %q, sent %+v", got, sent)
	}
	if len(r.audits(t, "volunteer.approve", id)) != 1 || len(r.audits(t, "volunteer.decline", id)) != 1 {
		t.Error("one audit row each was expected")
	}
}

func TestTheDecisionStandsWhenTheEmailFails(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "mail-fails"), r.user(t, "mail-fails-admin", "admin"), r.user(t, "mail-fails")
	id := r.apply(t, u, h, venue())
	r.out.Fail = func(mail.Email) error { return errors.New("550 mailbox full") }

	got, err := r.decide(t, admin, id, "approved")
	if err != nil || got.Status != "approved" {
		t.Fatalf("decide: %v, %v", got, err)
	}
	if status := r.application(t, u, h).status; status != "approved" {
		t.Errorf("status %q", status)
	}
}

func TestOnlyFullStaffReachTheRosterAndDecisions(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition(t, "refuse")
	u, bug, scanner, stranger := r.user(t, "refuse"), r.user(t, "refuse-bug", "bug_tester"), r.user(t, "refuse-scanner", "volunteer"), r.user(t, "refuse-stranger")
	id := r.apply(t, u, h, venue())

	for _, who := range []string{bug, scanner, stranger} {
		_, err := r.decide(t, who, id, "approved")
		rpctest.Refused(t, who+" decide", err, connect.CodePermissionDenied, refusalFor(who, bug))
		// A bug tester passes the gate of a read and is turned away by the handler.
		_, err = r.as(who).List(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceListRequest{HackathonId: h}))
		rpctest.Refused(t, who+" list", err, connect.CodePermissionDenied, "Admin access required")
		_, err = r.as(who).ExportApplications(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceExportApplicationsRequest{HackathonId: h}))
		rpctest.Refused(t, who+" export", err, connect.CodePermissionDenied, "Admin access required")
	}
	if got := r.application(t, u, h).status; got != "pending" || len(r.out.Sent()) != 0 || len(r.audits(t, "volunteer.approve", id)) != 0 {
		t.Errorf("status %q, mails %d", got, len(r.out.Sent()))
	}
}

// refusalFor is what a write says to who: a bug tester has read-only access.
func refusalFor(who, bug string) string {
	if who == bug {
		return "Bug testers have read-only access. Ask an admin to make this change."
	}
	return "Admin access required"
}

func TestDecidingAnApplicationThatIsNotThereIsNotFound(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.user(t, "missing-admin", "admin")
	_, err := r.decide(t, admin, "00000000-0000-4000-8000-000000000000", "approved")
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Application not found")
}

// Two organizers deciding at once cannot both win: the later one finds the
// status it read is gone and is told to reload.
func TestADecisionOverAnApplicationThatChangedUnderItIsAConflict(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	race := true
	r := newRigOn(t, pool, beforeExec{Pool: pool, hook: func(ctx context.Context, tx pgx.Tx, sql string) {
		if race && strings.Contains(sql, "UPDATE hackathon_volunteer_application") {
			race = false
			if _, err := pool.Exec(ctx, `UPDATE hackathon_volunteer_application SET status = 'declined'`); err != nil {
				t.Error(err)
			}
		}
	}})
	h, admin, u := r.edition(t, "conflict"), r.user(t, "conflict-admin", "admin"), r.user(t, "conflict")
	id := r.apply(t, u, h, venue())

	_, err := r.decide(t, admin, id, "approved")
	rpctest.Refused(t, "decide", err, connect.CodeAlreadyExists, "This application changed while you were looking at it. Reload and try again.")
	if got := r.application(t, u, h).status; got != "declined" || len(r.audits(t, "volunteer.approve", id)) != 0 || len(r.out.Sent()) != 0 {
		t.Errorf("status %q", got)
	}
}

func (r *rig) list(t *testing.T, admin string, m *queryv1.VolunteerServiceListRequest) *queryv1.VolunteerServiceListResponse {
	t.Helper()
	res, err := r.as(admin).List(t.Context(), connect.NewRequest(m))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// names are the people of a roster, by the last word of their email.
func names(res *queryv1.VolunteerServiceListResponse) []string {
	var out []string
	for _, a := range res.Applications {
		out = append(out, strings.TrimSuffix(a.User.Email[strings.LastIndex(a.User.Email, "-")+1:], "@gatech.edu"))
	}
	slices.Sort(out)
	return out
}

func TestTheRosterFiltersByStatusRoleAndBlockAndCountsCoverageOverEveryone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "roster"), r.user(t, "roster-admin", "admin")
	ada, bo, cy, di := r.user(t, "roster-ada"), r.user(t, "roster-bo"), r.user(t, "roster-cy"), r.user(t, "roster-di")
	adaID := r.apply(t, ada, h, venue(func(a *queryv1.VolunteerServiceAnswers) {
		a.Roles, a.Availability = []string{"check_in"}, []string{"fri_setup", "sat_morning"}
	}))
	r.apply(t, bo, h, venue(func(a *queryv1.VolunteerServiceAnswers) {
		a.Roles, a.Availability = []string{"check_in", "photography"}, []string{"sat_morning"}
	}))
	cyID := r.apply(t, cy, h, venue(func(a *queryv1.VolunteerServiceAnswers) {
		a.Roles, a.Availability = []string{"meals"}, []string{"sun_closing"}
	}))
	r.apply(t, di, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Roles, a.Availability = nil, []string{"sat_morning"} }))
	for id, d := range map[string]string{adaID: "approved", cyID: "declined"} {
		if _, err := r.decide(t, admin, id, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.withdraw(t, di, h); err != nil {
		t.Fatal(err)
	}

	all := r.list(t, admin, &queryv1.VolunteerServiceListRequest{HackathonId: h})
	if len(all.Applications) != 4 {
		t.Fatalf("%d applications", len(all.Applications))
	}
	// The person comes with it, so the table can name them.
	for _, a := range all.Applications {
		if a.UserId == ada && a.User.Email != "roster-ada@gatech.edu" {
			t.Errorf("ada's user %+v", a.User)
		}
	}
	for name, c := range map[string]struct {
		filter *queryv1.VolunteerServiceListRequest
		want   []string
	}{
		"approved":                     {&queryv1.VolunteerServiceListRequest{HackathonId: h, Status: ptr("approved")}, []string{"ada"}},
		"check_in":                     {&queryv1.VolunteerServiceListRequest{HackathonId: h, Role: ptr("check_in")}, []string{"ada", "bo"}},
		"sat_morning":                  {&queryv1.VolunteerServiceListRequest{HackathonId: h, Block: ptr("sat_morning")}, []string{"ada", "bo", "di"}},
		"sat_morning check_in pending": {&queryv1.VolunteerServiceListRequest{HackathonId: h, Block: ptr("sat_morning"), Role: ptr("check_in"), Status: ptr("pending")}, []string{"bo"}},
	} {
		if got := names(r.list(t, admin, c.filter)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}

	// Coverage ignores the filters, and counts only people who could still come:
	// Cy was declined and Di withdrew.
	cov := r.list(t, admin, &queryv1.VolunteerServiceListRequest{HackathonId: h, Status: ptr("declined")}).Coverage
	if s := cov.ByStatus; s.Pending != 1 || s.Approved != 1 || s.Declined != 1 || s.Withdrawn != 1 {
		t.Errorf("by status %+v", s)
	}
	for _, c := range []struct {
		got               *queryv1.VolunteerServiceCount
		approved, pending int32
		what              string
	}{
		{cov.Blocks["sat_morning"], 1, 1, "sat_morning"}, {cov.Blocks["fri_setup"], 1, 0, "fri_setup"}, {cov.Blocks["sun_closing"], 0, 0, "sun_closing"},
		{cov.Roles["check_in"], 1, 1, "check_in"}, {cov.Roles["photography"], 0, 1, "photography"}, {cov.Roles["meals"], 0, 0, "meals"},
	} {
		if c.got.GetApproved() != c.approved || c.got.GetPending() != c.pending {
			t.Errorf("%s: %+v, want %d approved and %d pending", c.what, c.got, c.approved, c.pending)
		}
	}
}

func TestTheRosterFiltersByTypeAndCountsCoverageForTheVenueAndForMentoringApart(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "rm"), r.user(t, "rm-admin", "admin")
	venueOnly, mentorA, mentorB, mixed, gone := r.user(t, "rm-venue"), r.user(t, "rm-mentor"), r.user(t, "rm-mentor2"), r.user(t, "rm-both"), r.user(t, "rm-gone")
	r.apply(t, venueOnly, h, venue(func(a *queryv1.VolunteerServiceAnswers) {
		a.Roles, a.Availability = []string{"check_in"}, []string{"sat_morning"}
	}))
	mentorID := r.apply(t, mentorA, h, mentor(func(a *queryv1.VolunteerServiceAnswers) {
		a.Topics, a.TopicOther, a.OnlineAvailability = []string{"python", "other"}, "Rust", []string{"o_sat_evening"}
	}))
	r.apply(t, mentorB, h, mentor(func(a *queryv1.VolunteerServiceAnswers) {
		a.Topics, a.OnlineAvailability = []string{"python", "data_viz"}, []string{"o_fri_evening", "o_sat_evening"}
	}))
	bothID := r.apply(t, mixed, h, both(func(a *queryv1.VolunteerServiceAnswers) {
		a.Roles, a.Availability, a.Topics, a.OnlineAvailability = []string{"check_in", "help_desk"}, []string{"sat_morning"}, []string{"python"}, []string{"o_sat_evening"}
	}))
	r.apply(t, gone, h, mentor())
	if err := r.withdraw(t, gone, h); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{mentorID, bothID} {
		if _, err := r.decide(t, admin, id, "approved"); err != nil {
			t.Fatal(err)
		}
	}

	who := func(f *queryv1.VolunteerServiceListRequest) []string {
		f.HackathonId = h
		got := names(r.list(t, admin, f))
		for i := range got {
			got[i] = strings.TrimPrefix(got[i], "rm-")
		}
		return got
	}
	for name, c := range map[string]struct {
		filter *queryv1.VolunteerServiceListRequest
		want   []string
	}{
		// By how they want to help: the column.
		"in person": {&queryv1.VolunteerServiceListRequest{Mode: ptr("in_person")}, []string{"venue"}},
		"online":    {&queryv1.VolunteerServiceListRequest{Mode: ptr("online")}, []string{"gone", "mentor", "mentor2"}},
		"both":      {&queryv1.VolunteerServiceListRequest{Mode: ptr("both")}, []string{"both"}},
		// A role or block is a venue answer: a mentor is never in them, and someone who chose both is.
		"role":  {&queryv1.VolunteerServiceListRequest{Role: ptr("check_in")}, []string{"both", "venue"}},
		"block": {&queryv1.VolunteerServiceListRequest{Block: ptr("sat_morning")}, []string{"both", "venue"}},
		// A topic or online hour is a mentoring answer, and the both-person is in it.
		"python":         {&queryv1.VolunteerServiceListRequest{Topic: ptr("python")}, []string{"both", "gone", "mentor", "mentor2"}},
		"data_viz":       {&queryv1.VolunteerServiceListRequest{Topic: ptr("data_viz")}, []string{"mentor2"}},
		"o_sat_evening":  {&queryv1.VolunteerServiceListRequest{OnlineBlock: ptr("o_sat_evening")}, []string{"both", "gone", "mentor", "mentor2"}},
		"online pending": {&queryv1.VolunteerServiceListRequest{Mode: ptr("online"), Status: ptr("pending")}, []string{"mentor2"}},
	} {
		if got := who(c.filter); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}

	cov := r.list(t, admin, &queryv1.VolunteerServiceListRequest{HackathonId: h}).Coverage
	for _, c := range []struct {
		got               *queryv1.VolunteerServiceCount
		approved, pending int32
		what              string
	}{
		// Chosen ways of helping, among those who could still come.
		{cov.ByMode["in_person"], 0, 1, "in_person"}, {cov.ByMode["online"], 1, 1, "online"}, {cov.ByMode["both"], 1, 0, "both"},
		// The venue half: venue and both.
		{cov.Blocks["sat_morning"], 1, 1, "sat_morning"}, {cov.Roles["check_in"], 1, 1, "check_in"}, {cov.Roles["help_desk"], 1, 0, "help_desk"},
		// The mentoring half: mentors and both, never the venue-only volunteer, and never the one who withdrew.
		{cov.OnlineBlocks["o_sat_evening"], 2, 1, "o_sat_evening"}, {cov.OnlineBlocks["o_fri_evening"], 0, 1, "o_fri_evening"},
		{cov.Topics["python"], 2, 1, "python"}, {cov.Topics["other"], 1, 0, "other"}, {cov.Topics["data_viz"], 0, 1, "data_viz"}, {cov.Topics["pitching"], 0, 0, "pitching"},
	} {
		if c.got.GetApproved() != c.approved || c.got.GetPending() != c.pending {
			t.Errorf("%s: %+v, want %d approved and %d pending", c.what, c.got, c.approved, c.pending)
		}
	}
}

func TestOneEditionsVolunteersStayOutOfAnothersRoster(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	a, b, admin, u := r.edition(t, "scope-a"), r.edition(t, "scope-b"), r.user(t, "scope-admin", "admin"), r.user(t, "scope")
	r.apply(t, u, a, venue())

	if n := len(r.list(t, admin, &queryv1.VolunteerServiceListRequest{HackathonId: a}).Applications); n != 1 {
		t.Errorf("edition a: %d", n)
	}
	if n := len(r.list(t, admin, &queryv1.VolunteerServiceListRequest{HackathonId: b}).Applications); n != 0 {
		t.Errorf("edition b: %d", n)
	}
}

func TestTheExportCarriesTheTypeOfEachRow(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin, u := r.edition(t, "export-modes"), r.user(t, "export-modes-admin", "admin"), r.user(t, "export-modes-mentor")
	r.apply(t, u, h, mentor())

	export := func(mode string) []*queryv1.VolunteerServiceApplication {
		res, err := r.as(admin).ExportApplications(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceExportApplicationsRequest{HackathonId: h, Mode: ptr(mode)}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Items
	}
	if rows := export("online"); len(rows) != 1 || rows[0].Mode != "online" || rows[0].Status != "pending" {
		t.Errorf("online: %+v", rows)
	}
	if rows := export("both"); len(rows) != 0 {
		t.Errorf("both: %+v", rows)
	}
}

func TestTheExportIsTheFilteredRowsAndRecordsWhoTookThem(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "export"), r.user(t, "export-admin", "admin")
	ada, bo := r.user(t, "export-ada"), r.user(t, "export-bo")
	r.apply(t, ada, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Roles = []string{"meals"} }))
	r.apply(t, bo, h, venue(func(a *queryv1.VolunteerServiceAnswers) { a.Roles = []string{"photography"} }))

	res, err := r.as(admin).ExportApplications(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceExportApplicationsRequest{HackathonId: h, Role: ptr("photography")}))
	if err != nil || len(res.Msg.Items) != 1 || res.Msg.Items[0].Answers.Phone != "(404) 555-0142" {
		t.Fatalf("export: %v, %v", res, err)
	}
	audit := r.audits(t, "volunteer.export", h)
	var by, severity string
	r.scan(t, `SELECT user_id, severity::text FROM audit_logs WHERE action = 'volunteer.export' AND resource_id = $1`, h)(&by, &severity)
	if len(audit) != 1 || by != admin || severity != "warn" || audit[0]["rowCount"] != float64(1) || audit[0]["role"] != "photography" || audit[0]["status"] != nil {
		t.Errorf("audit %v by %q severity %q", audit, by, severity)
	}

	// An export of nothing is still a read of the roster, and is recorded.
	if _, err := r.as(admin).ExportApplications(t.Context(), connect.NewRequest(&queryv1.VolunteerServiceExportApplicationsRequest{HackathonId: h, Role: ptr("judging")})); err != nil {
		t.Fatal(err)
	}
	if n := len(r.audits(t, "volunteer.export", h)); n != 2 {
		t.Errorf("%d audit rows", n)
	}
}

func TestTheRosterRefusesAFilterTheFormDoesNotOffer(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, admin := r.edition(t, "filter"), r.user(t, "filter-admin", "admin")
	for _, f := range []*queryv1.VolunteerServiceListRequest{
		{HackathonId: h, Status: ptr("maybe")}, {HackathonId: h, Mode: ptr("")}, {HackathonId: h, Role: ptr("bouncer")},
		{HackathonId: h, Block: ptr("sun_brunch")}, {HackathonId: h, Topic: ptr("cobol")}, {HackathonId: h, OnlineBlock: ptr("o_never")}, {HackathonId: "nope"},
	} {
		_, err := r.as(admin).List(t.Context(), connect.NewRequest(f))
		if code(err) != connect.CodeInvalidArgument {
			t.Errorf("%v: %v", f, err)
		}
	}
}
