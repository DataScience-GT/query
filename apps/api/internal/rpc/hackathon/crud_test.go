// ports: packages/api/src/.internal-tests/hackathon-admin-edge.test.ts (Editing a hackathon after it exists, Authoring hackathon copy, the staff tiers on hackathon.delete), hackathon-flow.test.ts (an admin opens an edition), routers.test.ts (create, update and delete), discord-link.db.test.ts (an edition ending)
package hackathon_test

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/DataScience-GT/query/apps/api/internal/discord"
	"github.com/DataScience-GT/query/apps/api/internal/discord/discordtest"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

func at(offset time.Duration) *timestamppb.Timestamp { return timestamppb.New(time.Now().Add(offset)) }

func newEdition(name string) *queryv1.HackathonServiceCreateRequest {
	return &queryv1.HackathonServiceCreateRequest{Name: name, StartDate: at(7 * day), EndDate: at(9 * day)}
}

func TestCreateMakesADraftByDefault(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	got := call(t, r.as(r.staff("admin", "admin")).Create, &queryv1.HackathonServiceCreateRequest{
		Name: "Hacklytics 2027", Description: new("Premier Data Science Hackathon"), StartDate: at(day), EndDate: at(2 * day),
	})
	if got.Name != "Hacklytics 2027" || got.Status != "draft" || !got.IsPublic || got.Id == "" {
		t.Errorf("got %v", got)
	}
}

func TestCreateStoresWhatItWasGivenAndNothingElse(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	in := newEdition("Everything")
	in.Description, in.Location, in.Rules, in.Theme = new("d"), new("Atlanta"), new("Be kind."), new("Bloom")
	in.RegistrationDeadline, in.HackingStartTime = at(6*day), at(8*day)
	in.MaxParticipants = proto.Int32(300)
	in.WebsiteUrl = new("https://example.com/h")
	in.Status = new("announced")
	in.Prizes = &queryv1.HackathonServicePrizes{Items: []*queryv1.HackathonServicePrize{{Place: "1st", Amount: 500}, {Place: "2nd", Amount: 12.5, Description: new("Gift cards")}}}
	in.Tracks = &queryv1.HackathonServiceTextList{Items: []string{"AI", "Health"}}
	in.Challenges = &queryv1.HackathonServiceTextList{}
	got := call(t, r.as(r.staff("admin", "admin")).Create, in)
	if got.GetLocation() != "Atlanta" || got.GetMaxParticipants() != 300 || got.Status != "announced" || got.GetWebsiteUrl() != "https://example.com/h" ||
		len(got.Prizes) != 2 || got.Prizes[1].Amount != 12.5 || got.Prizes[1].GetDescription() != "Gift cards" || len(got.Tracks) != 2 {
		t.Errorf("got %v", got)
	}
	// The prizes are stored as the TypeScript stored them, and a list given empty is an empty array, not NULL.
	if raw := r.id(`SELECT prizes::text FROM hackathon WHERE id = $1`, got.Id); raw != `[{"place":"1st","amount":500},{"place":"2nd","amount":12.5,"description":"Gift cards"}]` {
		t.Errorf("stored %s", raw)
	}
	if n := r.count(`SELECT count(*) FROM hackathon WHERE id = $1 AND challenges = '{}' AND tracks = '{AI,Health}'`, got.Id); n != 1 {
		t.Errorf("the lists were not stored as given")
	}
	bare := call(t, r.as(r.staff("admin2", "admin")).Create, newEdition("Bare"))
	if n := r.count(`SELECT count(*) FROM hackathon WHERE id = $1 AND tracks IS NULL AND challenges IS NULL AND prizes IS NULL AND max_participants IS NULL`, bare.Id); n != 1 {
		t.Errorf("a list left out was not NULL")
	}
}

func TestCreateRefusesDatesThatDoNotAddUp(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.as(r.staff("admin", "admin"))
	for _, c := range []struct {
		what    string
		mod     func(*queryv1.HackathonServiceCreateRequest)
		message string
	}{
		{"an end before the start", func(in *queryv1.HackathonServiceCreateRequest) { in.EndDate = at(6 * day) }, "End date must be after start date"},
		{"a deadline after the start", func(in *queryv1.HackathonServiceCreateRequest) { in.RegistrationDeadline = at(8 * day) }, "Registration deadline must be before or equal to the event start date"},
		{"a hacking start outside the event", func(in *queryv1.HackathonServiceCreateRequest) { in.HackingStartTime = at(10 * day) }, "Hacking start time must be within the event window (between start date and end date)"},
	} {
		in := newEdition("Dates")
		c.mod(in)
		_, err := admin.Create(t.Context(), connect.NewRequest(in))
		if got := violations(err); len(got) != 1 || got[0] != c.message {
			t.Errorf("%s: %v, %v", c.what, err, got)
		}
	}
	if n := r.count(`SELECT count(*) FROM hackathon`); n != 0 {
		t.Errorf("%d editions were written", n)
	}
}

func TestCreateSaysPlainlyWhenTheNameIsTaken(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.as(r.staff("admin", "admin"))
	call(t, admin.Create, newEdition("Twice"))
	refused(t, "duplicate", admin.Create, newEdition("Twice"), connect.CodeAlreadyExists,
		`A hackathon named "Twice" already exists. Names are used in admin links, so they have to be distinct.`)
}

func TestCreateChecksTheLengthsAndTheWebsite(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.as(r.staff("admin", "admin"))
	for what, mod := range map[string]func(*queryv1.HackathonServiceCreateRequest){
		"no name":          func(in *queryv1.HackathonServiceCreateRequest) { in.Name = "" },
		"a name over 200":  func(in *queryv1.HackathonServiceCreateRequest) { in.Name = strings.Repeat("n", 201) },
		"a cap of zero":    func(in *queryv1.HackathonServiceCreateRequest) { in.MaxParticipants = proto.Int32(0) },
		"a cap over 10000": func(in *queryv1.HackathonServiceCreateRequest) { in.MaxParticipants = proto.Int32(10001) },
		"twenty-one prizes": func(in *queryv1.HackathonServiceCreateRequest) {
			in.Prizes = &queryv1.HackathonServicePrizes{Items: make([]*queryv1.HackathonServicePrize, 21)}
			for i := range in.Prizes.Items {
				in.Prizes.Items[i] = &queryv1.HackathonServicePrize{Place: "p"}
			}
		},
		"a negative prize": func(in *queryv1.HackathonServiceCreateRequest) {
			in.Prizes = &queryv1.HackathonServicePrizes{Items: []*queryv1.HackathonServicePrize{{Place: "1st", Amount: -1}}}
		},
		"fifty-one tracks": func(in *queryv1.HackathonServiceCreateRequest) {
			in.Tracks = &queryv1.HackathonServiceTextList{Items: make([]string, 51)}
		},
		"a status of closed": func(in *queryv1.HackathonServiceCreateRequest) { in.Status = new("closed") },
		"a website that is not a URL": func(in *queryv1.HackathonServiceCreateRequest) {
			in.WebsiteUrl = new("not a url")
		},
	} {
		in := newEdition("Checked")
		mod(in)
		if _, err := admin.Create(t.Context(), connect.NewRequest(in)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", what, err)
		}
	}
	for link, want := range map[string]string{"not a url": "Invalid URL", "data:text/html,x": "Must start with http:// or https://", "ftp://example.com/h": "Must start with http:// or https://"} {
		in := newEdition("Checked")
		in.WebsiteUrl = new(link)
		if got := violationsOf(admin.Create(t.Context(), connect.NewRequest(in))); len(got) != 1 || got[0] != want {
			t.Errorf("website %q: %v", link, got)
		}
	}
	h := r.edition("site", "open", day)
	_, err := admin.Update(t.Context(), connect.NewRequest(&queryv1.HackathonServiceUpdateRequest{Id: h, WebsiteUrl: new("data:text/html,x")}))
	if got := violations(err); len(got) != 1 || got[0] != "Must start with http:// or https://" {
		t.Errorf("website on update: %v", got)
	}
}

func TestCreateEvictsTheEditionLists(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.as(r.staff("admin", "admin"))
	r.edition("old", "open", day)
	if n := len(call(t, r.as("").List, &queryv1.HackathonServiceListRequest{}).Items); n != 1 {
		t.Fatalf("%d before", n)
	}
	call(t, admin.Create, &queryv1.HackathonServiceCreateRequest{Name: "New", StartDate: at(day), EndDate: at(2 * day), Status: new("open")})
	if n := len(call(t, r.as("").List, &queryv1.HackathonServiceListRequest{}).Items); n != 2 {
		t.Errorf("%d after: the list was not evicted", n)
	}
}

// Prose is not markup. An angle bracket in a description survives as written,
// and executable markup is refused before the handler runs.
func TestCreateStoresProseExactlyAsWrittenAndRefusesExecutableMarkup(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.as(r.staff("admin", "admin"))
	for _, description := range []string{
		"Two days of data science hacking on campus.",
		"Select a track from the list below to get started.",
		"Picks the class where loss<threshold, then retrains.",
		"Uses C++ templates like vector<int> and map<string,int>.",
		"Scoring is a<b for the tiebreak.",
	} {
		in := newEdition("Copy " + description[:12])
		in.Description = new(description)
		got := call(t, admin.Create, in)
		if got.GetDescription() != description {
			t.Errorf("stored %q as %q", description, got.GetDescription())
		}
	}
	in := newEdition("Markup")
	in.Description = new("<script>alert(1)</script>Nice event")
	_, err := admin.Create(t.Context(), connect.NewRequest(in))
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(strings.ToLower(err.Error()), "not allowed") {
		t.Errorf("got %v", err)
	}
	if n := r.count(`SELECT count(*) FROM hackathon WHERE name = 'Markup'`); n != 0 {
		t.Errorf("written anyway")
	}
}

func TestUpdateChangesTheFieldsItNamesAndNoOthers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("upd", "draft", 3*day)
	r.exec(`UPDATE hackathon SET theme = 'Keep me', description = 'Old' WHERE id = $1`, h)
	got := call(t, r.as(r.staff("admin", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Name: new("Updated Hackathon Name"), Status: new("open")})
	if got.Name != "Updated Hackathon Name" || got.Status != "open" || got.GetTheme() != "Keep me" || got.GetDescription() != "Old" {
		t.Errorf("got %v", got)
	}
}

func TestUpdateRefusesAPartialUpdateThatWouldEndTheEditionBeforeItStarts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("dates", "open", 7*day)
	admin := r.as(r.staff("admin", "admin"))
	// The end stays two days after the start, so a start further out is impossible.
	refused(t, "start", admin.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, StartDate: at(10 * day)},
		connect.CodeInvalidArgument, "End date must be after start date")
	refused(t, "hacking", admin.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, HackingStartTime: at(30 * day)},
		connect.CodeInvalidArgument, "Hacking start time must be within the event window (between start date and end date)")
	refused(t, "unknown", admin.Update, &queryv1.HackathonServiceUpdateRequest{Id: unknown, Name: new("x")},
		connect.CodeNotFound, "Hackathon not found")
}

// Organisers reopen registration mid-event to admit walk-ins, so an admin must
// be able to push the deadline past the start date. create refuses it; update
// deliberately does not, and this pins that.
func TestUpdateLetsAnAdminReopenRegistrationAfterTheEventHasStarted(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("walkins", "open", 7*day)
	got := call(t, r.as(r.staff("admin", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{Id: h, RegistrationDeadline: at(8 * day)})
	if got.RegistrationDeadline == nil {
		t.Errorf("got %v", got)
	}
}

// Absent leaves a field alone, and the clear switch empties it. Without the
// distinction a track list that was once set could never be emptied.
func TestUpdateClearsWhatItIsToldToAndLeavesWhatItIsNot(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("clear", "open", 7*day)
	r.exec(`UPDATE hackathon SET tracks = '{AI}', challenges = '{X}', rules = 'Be kind', theme = 'Bloom', website_url = 'https://a.test',
		registration_deadline = now(), max_participants = 50, hacking_start_time = start_date + interval '1 hour',
		prizes = '[{"place":"1st","amount":1}]' WHERE id = $1`, h)
	got := call(t, r.as(r.staff("admin", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{
		Id: h, ClearTracks: true, ClearRules: true, ClearRegistrationDeadline: true, ClearMaxParticipants: true,
		ClearHackingStartTime: true, ClearPrizes: true, ClearWebsiteUrl: true,
	})
	if got.Tracks != nil || got.Rules != nil || got.RegistrationDeadline != nil || got.MaxParticipants != nil || got.HackingStartTime != nil || got.Prizes != nil || got.WebsiteUrl != nil {
		t.Errorf("not cleared: %v", got)
	}
	// Left alone: never named.
	if got.GetTheme() != "Bloom" || len(got.Challenges) != 1 {
		t.Errorf("changed: %v", got)
	}
	if n := r.count(`SELECT count(*) FROM hackathon WHERE id = $1 AND tracks IS NULL AND prizes IS NULL`, h); n != 1 {
		t.Errorf("stored as an empty list, not NULL")
	}
}

func TestUpdateStoresTheTracksItWasGivenAndAnEmptyListAsEmpty(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("tracks", "open", 7*day)
	admin := r.as(r.staff("admin", "admin"))
	got := call(t, admin.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Tracks: &queryv1.HackathonServiceTextList{Items: []string{"AI", "Healthcare"}}})
	if len(got.Tracks) != 2 || got.Tracks[1] != "Healthcare" {
		t.Errorf("got %v", got.Tracks)
	}
	call(t, admin.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Tracks: &queryv1.HackathonServiceTextList{}})
	if n := r.count(`SELECT count(*) FROM hackathon WHERE id = $1 AND tracks = '{}'`, h); n != 1 {
		t.Errorf("an empty list was not stored as one")
	}
}

func TestUpdateRefusesToSetAndClearOneField(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("both", "open", 7*day)
	_, err := r.as(r.staff("admin", "admin")).Update(t.Context(), connect.NewRequest(&queryv1.HackathonServiceUpdateRequest{Id: h, Rules: new("x"), ClearRules: true}))
	if got := violations(err); len(got) != 1 || got[0] != "A field cannot be set and cleared in one update" {
		t.Errorf("%v, %v", err, got)
	}
}

func TestUpdateSaysPlainlyWhenTheNameIsTaken(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.edition("first", "open", day)
	h := r.edition("second", "open", day)
	refused(t, "taken", r.as(r.staff("admin", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Name: new("HC first")},
		connect.CodeAlreadyExists, `Another hackathon is already named "HC first". Names are used in admin links, so they have to be distinct.`)
}

func TestUpdateEvictsTheEditionAndTheLists(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("evict", "open", day)
	call(t, r.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: h})
	call(t, r.as("").List, &queryv1.HackathonServiceListRequest{})
	call(t, r.as(r.staff("admin", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Location: new("Atlanta")})
	if got := call(t, r.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: h}); got.GetLocation() != "Atlanta" {
		t.Errorf("the edition was not evicted: %v", got.Location)
	}
	if got := call(t, r.as("").List, &queryv1.HackathonServiceListRequest{}).Items; got[0].GetLocation() != "Atlanta" {
		t.Errorf("the list was not evicted: %v", got[0].Location)
	}
}

// editionPeople are a hacker, a judge and an approved volunteer of one edition,
// each linked to a Discord account of their own.
func (r *rig) editionPeople(h, tag string) map[string]string {
	hacker, judge, volunteer := r.user(tag+"-h"), r.user(tag+"-j"), r.user(tag+"-v")
	r.participant(h, hacker, "approved")
	r.exec(`INSERT INTO judge (user_id, hackathon_id, is_active) VALUES ($1, $2, true)`, judge, h)
	r.exec(`INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ($1, $2, 'approved', 'in_person', '{}')`, volunteer, h)
	people := map[string]string{hacker: "d-" + tag + "-h", judge: "d-" + tag + "-j", volunteer: "d-" + tag + "-v"}
	for u, account := range people {
		r.link(u, h, account)
	}
	if r.roles("d-"+tag+"-h").Accepted != 1 || r.roles("d-"+tag+"-j").Judge != 1 || r.roles("d-"+tag+"-v").Volunteer != 1 {
		r.t.Fatalf("not linked: %v %v %v", r.roles("d-"+tag+"-h"), r.roles("d-"+tag+"-j"), r.roles("d-"+tag+"-v"))
	}
	return people
}

func TestAnEditionEndingTakesEveryRoleForItBackAtOnce(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"completed", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			r := newRig(t)
			h := r.edition("end", "open", day)
			people := r.editionPeople(h, "end")
			call(t, r.as(r.staff("organizer", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Status: new(status)})
			for _, account := range people {
				if got := r.roles(account); got != (domain.Metadata{}) {
					t.Errorf("%s still holds %v", account, got)
				}
			}
		})
	}
}

func TestReopeningAnEditionThatWasEndedByMistakeGivesTheRolesBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("undo", "open", day)
	people := r.editionPeople(h, "undo")
	organizer := r.as(r.staff("organizer", "admin"))
	call(t, organizer.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Status: new("completed")})
	for _, account := range people {
		if got := r.roles(account); got != (domain.Metadata{}) {
			t.Fatalf("%s still holds %v", account, got)
		}
	}
	call(t, organizer.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Status: new("open")})
	if r.roles("d-undo-h").Accepted != 1 || r.roles("d-undo-j").Judge != 1 || r.roles("d-undo-v").Volunteer != 1 {
		t.Errorf("not given back: %v %v %v", r.roles("d-undo-h"), r.roles("d-undo-j"), r.roles("d-undo-v"))
	}
}

// The volunteer staff tier holds the role at an edition that is open, not one that
// is only announced, so any status change that crosses that line moves the role.
func TestRegistrationOpeningAndClosingMovesTheVolunteerStaffTierRole(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("opening", "open", day)
	v := r.staff("opening-v", "volunteer")
	r.link(v, h, "d-opening-v")
	if got := r.roles("d-opening-v"); got.Volunteer != 1 {
		t.Fatalf("not linked as a volunteer: %v", got)
	}
	organizer := r.as(r.staff("organizer", "admin"))
	call(t, organizer.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Status: new("announced")})
	if got := r.roles("d-opening-v"); got.Volunteer != 0 {
		t.Errorf("still a volunteer at an edition only announced: %v", got)
	}
	call(t, organizer.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Status: new("open")})
	if got := r.roles("d-opening-v"); got.Volunteer != 1 {
		t.Errorf("no volunteer role once registration opened again: %v", got)
	}
}

// Opening or closing registration moves only volunteer roles, so the hackers and
// judges of the edition are not marked as owing a sync.
func TestARegistrationChangeMarksOnlyTheVolunteers(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("vol-only", "open", day)
	people := r.editionPeople(h, "vol-only")
	r.world.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	call(t, r.as(r.staff("organizer", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Status: new("announced")})
	for u, account := range people {
		pending := r.count(`SELECT count(*) FROM discord_link WHERE user_id = $1 AND roles_sig IS NULL`, u) == 1
		if want := account == "d-vol-only-v"; pending != want {
			t.Errorf("%s pending %v, want %v", account, pending, want)
		}
	}
}

// Everyone linked who held a role is marked pending in the same change, so a
// request that cannot reach Discord still leaves the debt, and the daily job pays it.
func TestAnEditionEndingMarksEveryoneLinkedPendingInTheSameChangeAndTwoSweepsZeroThem(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("sweep", "open", day)
	people := r.editionPeople(h, "sweep")
	// A judge of another edition is not part of it.
	other := r.edition("other", "open", day)
	bystander := r.user("bystander")
	r.exec(`INSERT INTO judge (user_id, hackathon_id, is_active) VALUES ($1, $2, true)`, bystander, other)
	r.link(bystander, other, "d-bystander")

	// With Discord down nothing can be published inline, so what the change itself
	// marked is all that shows.
	r.world.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	call(t, r.as(r.staff("organizer", "admin")).Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Status: new("completed")})
	r.world.Set(func(w *discordtest.World) { w.PutStatus = 0 })
	for u := range people {
		if n := r.count(`SELECT count(*) FROM discord_link WHERE user_id = $1 AND roles_sig IS NULL`, u); n != 1 {
			t.Errorf("%s is not marked pending", u)
		}
	}
	if n := r.count(`SELECT count(*) FROM discord_link WHERE user_id = $1 AND roles_sig IS NOT NULL`, bystander); n != 1 {
		t.Errorf("the bystander was marked")
	}

	if checked, synced := r.d.SweepExpired(t.Context(), domain.SweepOptions{Limit: 2}); checked != 2 || synced != 2 {
		t.Errorf("first sweep: %d, %d", checked, synced)
	}
	if checked, synced := r.d.SweepExpired(t.Context(), domain.SweepOptions{Limit: 2}); checked != 1 || synced != 1 {
		t.Errorf("second sweep: %d, %d", checked, synced)
	}
	for _, account := range people {
		if got := r.roles(account); got != (domain.Metadata{}) {
			t.Errorf("%s still holds %v", account, got)
		}
	}
	if got := r.roles("d-bystander"); got.Judge != 1 {
		t.Errorf("the bystander lost judge: %v", got)
	}
	if checked, synced := r.d.SweepExpired(t.Context(), domain.SweepOptions{}); checked != 0 || synced != 0 {
		t.Errorf("third sweep: %d, %d", checked, synced)
	}
}

func TestDeleteRemovesTheEditionAndWhatHangsOffIt(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("gone", "open", day)
	r.participant(h, r.user("p"), "approved")
	super := r.staff("super", "super_admin")
	call(t, r.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: h})
	got := call(t, r.as(super).Delete, &queryv1.HackathonServiceDeleteRequest{HackathonId: h, ConfirmName: "  HC gone "})
	if !got.Success || r.count(`SELECT count(*) FROM hackathon WHERE id = $1`, h) != 0 || r.count(`SELECT count(*) FROM hackathon_participant WHERE hackathon_id = $1`, h) != 0 {
		t.Errorf("%v: still there", got)
	}
	// Written for the record, with the name, because the row no longer exists.
	if n := r.count(`SELECT count(*) FROM audit_logs WHERE action = 'hackathon.delete' AND severity = 'critical' AND resource_id = $1 AND user_id = $2 AND metadata ->> 'name' = 'HC gone'`, h, super); n != 1 {
		t.Errorf("%d audit rows", n)
	}
	refused(t, "gone from the cache", r.as("").GetById, &queryv1.HackathonServiceGetByIdRequest{Id: h}, connect.CodeNotFound, "Hackathon not found")
}

// Every child table cascades off this row, so reporting success for an id that
// matched nothing hides a delete that never happened.
// Deleting an edition takes its Discord roles with it, even when Discord cannot
// be reached: the delete marks everyone who held one pending, and the sweep pays.
func TestDeletingAnEditionRevokesItsDiscordRoles(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("gonerole", "open", day)
	people := r.editionPeople(h, "gonerole")
	r.world.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	call(t, r.as(r.staff("super", "super_admin")).Delete, &queryv1.HackathonServiceDeleteRequest{HackathonId: h, ConfirmName: "HC gonerole"})
	r.world.Set(func(w *discordtest.World) { w.PutStatus = 0 })
	for u := range people {
		if n := r.count(`SELECT count(*) FROM discord_link WHERE user_id = $1 AND roles_sig IS NULL`, u); n != 1 {
			t.Errorf("%s is not marked pending", u)
		}
	}
	r.d.SweepExpired(t.Context(), domain.SweepOptions{})
	for _, account := range people {
		if got := r.roles(account); got != (domain.Metadata{}) {
			t.Errorf("%s still holds %v", account, got)
		}
	}
}

func TestDeleteRefusesAnEditionThatDoesNotExist(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	refused(t, "delete", r.as(r.staff("super", "super_admin")).Delete, &queryv1.HackathonServiceDeleteRequest{HackathonId: unknown, ConfirmName: "Hacklytics 2027"}, connect.CodeNotFound, "Hackathon not found")
}

// Eleven tables cascade off this row. A click-through confirm is one stray
// Enter key; the name has to be typed and has to match.
func TestDeleteRefusesWhenTheTypedNameDoesNotMatch(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("Hacklytics 2027", "open", day)
	refused(t, "delete", r.as(r.staff("super", "super_admin")).Delete, &queryv1.HackathonServiceDeleteRequest{HackathonId: h, ConfirmName: "hacklytics 2026"},
		connect.CodeInvalidArgument, `Type the hackathon's exact name to confirm. Expected "HC Hacklytics 2027".`)
	if r.count(`SELECT count(*) FROM hackathon WHERE id = $1`, h) != 1 {
		t.Error("deleted anyway")
	}
}

// The audit trail must never be the reason an organiser's action fails.
func TestDeleteStillDeletesWhenTheAuditWriteFails(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("audit", "open", day)
	r.exec(`DROP TABLE audit_logs`)
	got := call(t, r.as(r.staff("super", "super_admin")).Delete, &queryv1.HackathonServiceDeleteRequest{HackathonId: h, ConfirmName: "HC audit"})
	if !got.Success || r.count(`SELECT count(*) FROM hackathon WHERE id = $1`, h) != 0 {
		t.Errorf("%v", got)
	}
}

func TestDeleteIsRefusedToEveryoneBelowASuperAdmin(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("guarded", "open", day)
	req := &queryv1.HackathonServiceDeleteRequest{HackathonId: h, ConfirmName: "HC guarded"}
	refused(t, "admin", r.as(r.staff("admin", "admin")).Delete, req, connect.CodePermissionDenied, "Super admin access required")
	refused(t, "moderator", r.as(r.staff("moderator", "moderator")).Delete, req, connect.CodePermissionDenied, "Super admin access required")
	// A volunteer holds an admin row too, and passes no full-staff gate.
	refused(t, "volunteer", r.as(r.staff("volunteer", "volunteer")).Delete, req, connect.CodePermissionDenied, "Admin access required")
	refused(t, "bug tester", r.as(r.staff("tester", "bug_tester")).Delete, req, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
	refused(t, "signed in", r.as(r.user("plain")).Delete, req, connect.CodePermissionDenied, "Admin access required")
	if r.count(`SELECT count(*) FROM hackathon WHERE id = $1`, h) != 1 {
		t.Error("deleted anyway")
	}
}

func TestABugTesterReadsTheStaffListingsButChangesNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.edition("qa", "draft", day)
	tester := r.as(r.staff("tester", "bug_tester"))
	call(t, tester.ListAll, &queryv1.HackathonServiceListAllRequest{})
	call(t, tester.InterestCount, &queryv1.HackathonServiceInterestCountRequest{HackathonId: h})
	refused(t, "update", tester.Update, &queryv1.HackathonServiceUpdateRequest{Id: h, Name: new("x")}, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
	refused(t, "create", tester.Create, newEdition("QA"), connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
}

// violationsOf is the violations of a call's error, for a call that returned both.
func violationsOf[T any](_ T, err error) []string { return violations(err) }
