// ports: packages/api/src/.internal-tests/application-drafts.db.test.ts (saving and reading, who may save; the reminder cases belong to the reminder cron)
package hackathon_test

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

func save(t *testing.T, r *rig, u, h string, data *queryv1.HackathonServiceDraftData) *queryv1.HackathonServiceSaveMyDraftResponse {
	t.Helper()
	return call(t, r.as(u).SaveMyDraft, &queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h, Data: data})
}

func draftOf(t *testing.T, r *rig, u, h string) *queryv1.HackathonServiceDraft {
	t.Helper()
	return call(t, r.as(u).GetMyDraft, &queryv1.HackathonServiceGetMyDraftRequest{HackathonId: h}).Value
}

func TestADraftIsOneRowPerPersonAndEditionAndReadsBack(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("upsert"), r.user("a")
	if draftOf(t, r, u, h) != nil {
		t.Fatal("a draft before any save")
	}

	save(t, r, u, h, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada"), WhyAttend: proto.String("To build."), Dietary: []string{"Vegan"}, NeedsHardware: proto.Bool(true)})
	first := draftOf(t, r, u, h)
	if !proto.Equal(first.Data, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada"), WhyAttend: proto.String("To build."), Dietary: []string{"Vegan"}, NeedsHardware: proto.Bool(true)}) {
		t.Errorf("got %v", first.Data)
	}

	time.Sleep(15 * time.Millisecond)
	save(t, r, u, h, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada"), LastName: proto.String("Lovelace")})
	second := draftOf(t, r, u, h)
	// Replaced whole, not merged: the earlier answers are gone.
	if !proto.Equal(second.Data, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada"), LastName: proto.String("Lovelace")}) {
		t.Errorf("got %v", second.Data)
	}
	if !second.UpdatedAt.AsTime().After(first.UpdatedAt.AsTime()) {
		t.Errorf("updated %v then %v", first.UpdatedAt, second.UpdatedAt)
	}
	if n := r.count(`SELECT count(*) FROM hackathon_application_draft WHERE hackathon_id = $1`, h); n != 1 {
		t.Errorf("%d rows", n)
	}
}

// What is stored is what the TypeScript stored, so a draft saved by either side
// opens on the other, and the form's own key names are the keys.
func TestADraftIsStoredUnderTheFormsOwnKeysAndReadsBackWhatTheTypeScriptStored(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("keys"), r.user("a")
	save(t, r, u, h, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada"), IsGtStudent: proto.String("true"), Dietary: []string{"Vegan"}, NeedsHardware: proto.Bool(true), Excitement: proto.String("8")})
	if got := r.id(`SELECT data::text FROM hackathon_application_draft WHERE hackathon_id = $1`, h); got != `{"dietary": ["Vegan"], "firstName": "Ada", "excitement": "8", "isGtStudent": "true", "needsHardware": true}` {
		t.Errorf("stored %s", got)
	}

	// A draft the TypeScript wrote, with a key this schema never held.
	other := r.user("b")
	r.exec(`INSERT INTO hackathon_application_draft (user_id, hackathon_id, data) VALUES ($1, $2, $3)`, other, h,
		`{"firstName":"Grace","whyAttend":"To build.","dietary":["Vegan"],"needsHardware":true,"resumeFile":"x"}`)
	got := draftOf(t, r, other, h)
	if got.Data.GetFirstName() != "Grace" || got.Data.GetWhyAttend() != "To build." || len(got.Data.Dietary) != 1 || !got.Data.GetNeedsHardware() {
		t.Errorf("got %v", got.Data)
	}
}

func TestADraftIsKeptToTheirOwner(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h := r.openEdition("private")
	save(t, r, r.user("priv-a"), h, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada")})
	if draftOf(t, r, r.user("priv-b"), h) != nil {
		t.Error("another person's draft was read")
	}
}

// The citizenship and fasting answers, the three consents, the resume file and the
// answers the form keeps off shared laptops are never kept, and a payload that
// carries them has them dropped rather than stored.
func TestADraftDropsUnknownKeysAndTheSensitiveAnswersItNeverHolds(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("strip"), r.user("a")
	r.post("SaveMyDraft", u, `{"hackathonId":"`+h+`","data":{"firstName":"Ada","usCitizen":"Yes","ramadanFasting":"Yes","phone":"555-0100","age":"20","gender":"Woman","race":"x",
		"emergencyContact":"Mum","agreeToCodeOfConduct":true,"mlhCodeOfConduct":true,"mlhDataSharing":true,"resumeFile":"data:application/pdf;base64,AAAA","invented":"x","__proto__":{"polluted":true}}}`)
	if got := r.id(`SELECT data::text FROM hackathon_application_draft WHERE hackathon_id = $1`, h); got != `{"firstName": "Ada"}` {
		t.Errorf("stored %s", got)
	}
}

func TestADraftOverTheSizeCapIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("size"), r.user("a")
	// Every field inside its own length limit, in a character that costs three
	// bytes, so the total is what trips.
	wide := func(n int) *string { return proto.String(strings.Repeat("日", n)) }
	_, err := r.as(u).SaveMyDraft(t.Context(), connect.NewRequest(&queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h, Data: &queryv1.HackathonServiceDraftData{
		WhyAttend: wide(2000), TechJourney: wide(2000), HelpfulFeedback: wide(2000), DreamBuild: wide(2000), AnythingElse: wide(2000),
		School: wide(300), Major: wide(300), ResumeUrl: wide(500), LinkedinUrl: wide(500), GithubUrl: wide(500),
	}}))
	if got := violations(err); len(got) != 1 || got[0] != "That draft is too large to save." {
		t.Errorf("got %v, %v", err, got)
	}
	if r.count(`SELECT count(*) FROM hackathon_application_draft`) != 0 {
		t.Error("written anyway")
	}
}

func TestADraftFieldOverItsOwnLimitIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("limit"), r.user("a")
	_, err := r.as(u).SaveMyDraft(t.Context(), connect.NewRequest(&queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h,
		Data: &queryv1.HackathonServiceDraftData{WhyAttend: proto.String(strings.Repeat("x", 2001))}}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v", err)
	}
}

// Submitted, so there is nothing left to finish.
func TestADraftIsRefusedOnceThePersonHasApplied(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("applied"), r.user("a")
	save(t, r, u, h, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada")})
	call(t, r.as(u).Register, application(h))
	if draftOf(t, r, u, h) != nil {
		t.Error("the draft outlived the registration")
	}
	refused(t, "save", r.as(u).SaveMyDraft, &queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h, Data: &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada")}},
		connect.CodeInvalidArgument, "You are already registered for this hackathon")
	if r.count(`SELECT count(*) FROM hackathon_application_draft`) != 0 {
		t.Error("saved anyway")
	}
}

func TestADraftIsRefusedWhenRegistrationIsNotOpen(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.user("a")
	past := r.edition("past", "open", 7*day)
	r.exec(`UPDATE hackathon SET registration_deadline = now() - interval '1 day' WHERE id = $1`, past)
	for _, h := range []string{r.edition("closed", "closed", 7*day), past, r.edition("announced", "announced", 7*day)} {
		refused(t, h, r.as(u).SaveMyDraft, &queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h, Data: &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada")}},
			connect.CodeInvalidArgument, "Registration is not open for this hackathon")
	}
	refused(t, "unknown", r.as(u).SaveMyDraft, &queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: unknown, Data: &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada")}},
		connect.CodeNotFound, "Hackathon not found")
}

// The ban is by address, whatever its case.
func TestADraftIsRefusedToABannedAddressWhateverItsCase(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("banned"), r.user("BanNed")
	r.ban("hc-banned@gatech.edu")
	refused(t, "save", r.as(u).SaveMyDraft, &queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h, Data: &queryv1.HackathonServiceDraftData{}},
		connect.CodePermissionDenied, "You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io.")
}

// The form saves a moment after each pause in typing, so a long sitting is dozens
// of saves. Per person, since the row is keyed that way and an address is shared
// by a whole campus.
func TestSavesAreLimitedPerPerson(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("rate"), r.user("a")
	ok := 0
	var last error
	for i := range 125 {
		_, err := r.as(u).SaveMyDraft(t.Context(), connect.NewRequest(&queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: h, Data: &queryv1.HackathonServiceDraftData{FirstName: proto.String("A" + string(rune('a'+i%26)))}}))
		if err == nil {
			ok++
		} else {
			last = err
		}
	}
	if ok != 120 || last == nil || connect.CodeOf(last) != connect.CodeResourceExhausted || !strings.Contains(last.Error(), "Too many saves in a short time. Your answers are still kept on this device.") {
		t.Errorf("%d saved, last error %v", ok, last)
	}
	// Another person has a bucket of their own.
	save(t, r, r.user("b"), h, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Grace")})
}

// A reminder is not earned twice: an edit after the reminder keeps its stamp.
func TestSavingKeepsTheReminderStampOfTheDraft(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	h, u := r.openEdition("stamp"), r.user("a")
	save(t, r, u, h, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada")})
	r.exec(`UPDATE hackathon_application_draft SET reminder_sent_at = now() - interval '2 days' WHERE user_id = $1`, u)
	stamped := r.id(`SELECT reminder_sent_at::text FROM hackathon_application_draft WHERE user_id = $1`, u)
	save(t, r, u, h, &queryv1.HackathonServiceDraftData{FirstName: proto.String("Ada"), LastName: proto.String("L")})
	if got := r.id(`SELECT reminder_sent_at::text FROM hackathon_application_draft WHERE user_id = $1`, u); got != stamped {
		t.Errorf("the stamp moved from %s to %s", stamped, got)
	}
}
