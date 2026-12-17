// ports: packages/api/src/.internal-tests/routers.test.ts (Member registration) and participant-edge.test.ts (8. Membership writes, the update that clears a field); no TS test of me or the cache
package member_test

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func (r *rig) register(t *testing.T, id string, mutate func(*queryv1.MemberServiceRegisterRequest)) (*queryv1.MemberServiceMember, error) {
	t.Helper()
	req := &queryv1.MemberServiceRegisterRequest{FirstName: "Ada", LastName: "Lovelace"}
	if mutate != nil {
		mutate(req)
	}
	res, err := r.as(id).Register(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg.Member, nil
}

func (r *rig) update(t *testing.T, id string, req *queryv1.MemberServiceUpdateRequest) (*queryv1.MemberServiceMember, error) {
	t.Helper()
	res, err := r.as(id).Update(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg.Member, nil
}

func (r *rig) me(t *testing.T, id string) *queryv1.MemberServiceMember {
	t.Helper()
	res, err := r.as(id).Me(t.Context(), connect.NewRequest(&queryv1.MemberServiceMeRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Member
}

//go:fix inline
func str(s string) *string { return new(s) }

//go:fix inline
func year(y int32) *int32 { return new(y) }

// Registering writes a profile and no membership: it has no term, is not active,
// and nothing was joined, so no history row either. A profile that came with a term
// handed any signed-in caller a paid membership for nothing.
func TestRegisteringGrantsNoMembershipTerm(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "u")
	got, err := r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) {
		m.PhoneNumber = new("+14045550123")
		m.School, m.Major, m.GraduationYear = new("Georgia Tech"), new("CS"), new(int32(2027))
		m.Skills = []string{"go"}
		m.LinkedinUrl = new("https://linkedin.com/in/ada")
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.MemberType != "new" || got.IsActive || got.MembershipEndDate != nil || got.UserId != "u" {
		t.Errorf("member = %+v", got)
	}
	if got.FirstName != "Ada" || got.School == nil || *got.School != "Georgia Tech" || *got.GraduationYear != 2027 || got.Skills[0] != "go" {
		t.Errorf("fields = %+v", got)
	}
	if n := r.count(t, `SELECT count(*) FROM membership_history`); n != 0 {
		t.Errorf("%d history rows for a profile", n)
	}
	var active bool
	var end *time.Time
	r.scan(t, `SELECT is_active, membership_end_date FROM member WHERE user_id = 'u'`)(&active, &end)
	if active || end != nil {
		t.Errorf("stored active=%v end=%v", active, end)
	}
}

// What a form leaves out is NULL, but a list is empty and not NULL, as `|| []` made it.
func TestRegisteringStoresEmptyListsAndNullFields(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "u")
	if _, err := r.register(t, "u", nil); err != nil {
		t.Fatal(err)
	}
	var skills, interests []string
	var school, phone, linkedin *string
	r.scan(t, `SELECT skills, interests, school, phone_number, linkedin_url FROM member WHERE user_id = 'u'`)(&skills, &interests, &school, &phone, &linkedin)
	if skills == nil || interests == nil || school != nil || phone != nil || linkedin != nil {
		t.Errorf("skills %v interests %v school %v phone %v linkedin %v", skills, interests, school, phone, linkedin)
	}
	// A blank is none, as null was.
	r.exec(t, `DELETE FROM member`)
	if _, err := r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) { m.School, m.PhoneNumber = new(""), new("") }); err != nil {
		t.Fatal(err)
	}
	r.scan(t, `SELECT school, phone_number FROM member WHERE user_id = 'u'`)(&school, &phone)
	if school != nil || phone != nil {
		t.Errorf("blank school %v phone %v", school, phone)
	}
}

func TestRegisteringTwiceIsRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "u")
	if _, err := r.register(t, "u", nil); err != nil {
		t.Fatal(err)
	}
	_, err := r.register(t, "u", nil)
	rpctest.Refused(t, "second", err, connect.CodeInvalidArgument, "You already have a member profile")
	if n := r.count(t, `SELECT count(*) FROM member`); n != 1 {
		t.Errorf("%d rows", n)
	}
}

// Names are letters from every script, marks, white space, apostrophes and hyphens.
// The pattern was once ASCII only, and turned away José, Nguyễn and O’Brien.
func TestNamesTakeLettersFromEveryScript(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i, name := range []string{"José", "Nguyễn", "O’Brien", "Mary-Jane", "D'Arcy", "李", "Anne Marie", "நிர்மலா"} {
		id := "ok" + string(rune('a'+i))
		r.users(t, id)
		if _, err := r.register(t, id, func(m *queryv1.MemberServiceRegisterRequest) { m.FirstName = name }); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	r.users(t, "bad")
	for _, name := range []string{"R2D2", "Ada!", "a_b", "<b>", "x.y", "a\u200bb"} {
		_, err := r.register(t, "bad", func(m *queryv1.MemberServiceRegisterRequest) { m.LastName = name })
		invalid(t, name, err, "Invalid name format")
	}
	_, err := r.register(t, "bad", func(m *queryv1.MemberServiceRegisterRequest) { m.FirstName = "" })
	invalid(t, "empty", err, "Too small: expected string to have >=1 characters")
	invalid(t, "empty", err, "Invalid name format")
	_, err = r.register(t, "bad", func(m *queryv1.MemberServiceRegisterRequest) { m.FirstName = strings.Repeat("a", 101) })
	invalid(t, "long", err, "Too big: expected string to have <=100 characters")
	// Length is counted as JavaScript counts it, so an astral letter is two.
	_, err = r.register(t, "bad", func(m *queryv1.MemberServiceRegisterRequest) { m.FirstName = strings.Repeat("\U00020BB7", 51) })
	invalid(t, "astral", err, "Too big: expected string to have <=100 characters")
	if n := r.count(t, `SELECT count(*) FROM member WHERE user_id = 'bad'`); n != 0 {
		t.Errorf("%d rows for the refused", n)
	}
}

func TestRegisteringChecksThePhoneAndTheLinks(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "u")
	for _, phone := range []string{"0123456", "+0123", "1", "+1 404 555 0123", "12345678901234567", "abc"} {
		_, err := r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) { m.PhoneNumber = &phone })
		invalid(t, phone, err, "Invalid phone number")
	}
	_, err := r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) {
		m.LinkedinUrl, m.GithubUrl, m.PortfolioUrl = new("not a url"), new("github.com/ada"), new(" ")
	})
	for _, field := range []string{"linkedin_url", "github_url", "portfolio_url"} {
		invalid(t, field, err, "Invalid URL")
	}
	_, err = r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) {
		m.PortfolioUrl = new("https://example.com/" + strings.Repeat("a", 500))
	})
	invalid(t, "long", err, "Too big: expected string to have <=500 characters")

	// Only a web link is kept: the page renders it for everyone. It is kept trimmed
	// and without its tabs and newlines.
	_, err = r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) {
		m.PhoneNumber, m.GithubUrl = new("+14045550123"), new("mailto:ada@gatech.edu")
	})
	invalid(t, "mailto", err, "Invalid URL")
	// The markup guard answers a scheme with a tab in it before the form does.
	_, err = r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) {
		m.PhoneNumber, m.PortfolioUrl = new("+14045550123"), new("java\tscript:alert(1)")
	})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("java<tab>script: got %v", err)
	}
	got, err := r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) {
		m.PhoneNumber, m.LinkedinUrl, m.GithubUrl = new("+14045550123"), new("  https://linkedin.com/in/ada\n"), new("http://github.com/ada")
		m.PortfolioUrl = new("https://exa\tmple.com")
	})
	if err != nil {
		t.Fatal(err)
	}
	if *got.LinkedinUrl != "https://linkedin.com/in/ada" || *got.GithubUrl != "http://github.com/ada" || *got.PortfolioUrl != "https://example.com" {
		t.Errorf("links = %q %q %q", *got.LinkedinUrl, *got.GithubUrl, *got.PortfolioUrl)
	}
}

// The schema's own limits: the graduation year, the lists, and the lengths.
func TestRegisteringKeepsToTheLimitsOfTheForm(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "u")
	for name, mutate := range map[string]func(*queryv1.MemberServiceRegisterRequest){
		"year low":     func(m *queryv1.MemberServiceRegisterRequest) { m.GraduationYear = new(int32(2023)) },
		"year high":    func(m *queryv1.MemberServiceRegisterRequest) { m.GraduationYear = new(int32(2036)) },
		"school":       func(m *queryv1.MemberServiceRegisterRequest) { m.School = new(strings.Repeat("s", 201)) },
		"major":        func(m *queryv1.MemberServiceRegisterRequest) { m.Major = new(strings.Repeat("m", 201)) },
		"skills":       func(m *queryv1.MemberServiceRegisterRequest) { m.Skills = make([]string, 21) },
		"skill length": func(m *queryv1.MemberServiceRegisterRequest) { m.Interests = []string{strings.Repeat("i", 51)} },
	} {
		_, err := r.register(t, "u", mutate)
		rejected(t, name, err)
	}
	if _, err := r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) {
		m.GraduationYear, m.Skills = new(int32(2024)), make([]string, 20)
	}); err != nil {
		t.Errorf("at the limits: %v", err)
	}
}

// me keeps "no member row" too, so a user who has not registered does not query on
// every portal page, and registering evicts it.
func TestMeKeepsNoRowAndRegisteringEvictsIt(t *testing.T) {
	t.Parallel()
	r := newCachedRig(t)
	r.users(t, "u")
	if got := r.me(t, "u"); got != nil {
		t.Fatalf("before registering: %v", got)
	}
	r.member(t, "u", true, in(30*day))
	if got := r.me(t, "u"); got != nil {
		t.Errorf("a minute-old answer was not kept: %v", got)
	}
	r.exec(t, `DELETE FROM member`)
	r.cache.Set(portalctx.Key("u"), "stale", time.Minute)
	r.cache.Set("member:me:other", "kept", time.Minute)

	if _, err := r.register(t, "u", nil); err != nil {
		t.Fatal(err)
	}
	if got := r.me(t, "u"); got == nil || got.FirstName != "Ada" || got.PassCode == "" {
		t.Errorf("after registering: %v", got)
	}
	if _, ok := cache.Get[string](r.cache, portalctx.Key("u")); ok {
		t.Error("the portal context outlived the registration")
	}
	if _, ok := cache.Get[string](r.cache, "member:me:other"); ok {
		t.Error("member:* was not evicted: that is what an unmapped mutation did")
	}
}

// A field left out stays, a field named changes, and an emptied one clears. The
// cleared fields are what a member who blanked their LinkedIn sent: a save that skipped
// the column reported success and changed nothing.
func TestUpdateChangesWhatItNamesAndClearsWhatItEmpties(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "u")
	if _, err := r.register(t, "u", func(m *queryv1.MemberServiceRegisterRequest) {
		m.PhoneNumber, m.School, m.Major, m.GraduationYear = new("+14045550123"), new("Georgia Tech"), new("CS"), new(int32(2027))
		m.Skills, m.Interests = []string{"go", "sql"}, []string{"music"}
		m.LinkedinUrl, m.GithubUrl, m.PortfolioUrl = new("https://linkedin.com/in/ada"), new("https://github.com/ada"), new("https://ada.dev")
	}); err != nil {
		t.Fatal(err)
	}

	got, err := r.update(t, "u", &queryv1.MemberServiceUpdateRequest{FirstName: new("Grace"), Major: new("Math")})
	if err != nil {
		t.Fatal(err)
	}
	if got.FirstName != "Grace" || got.LastName != "Lovelace" || *got.Major != "Math" || *got.School != "Georgia Tech" ||
		*got.PhoneNumber != "+14045550123" || *got.GraduationYear != 2027 || len(got.Skills) != 2 || len(got.Interests) != 1 ||
		*got.LinkedinUrl != "https://linkedin.com/in/ada" {
		t.Errorf("after naming two: %+v", got)
	}

	got, err = r.update(t, "u", &queryv1.MemberServiceUpdateRequest{
		School: new(""), PhoneNumber: new(""), LinkedinUrl: new(""), ClearGraduationYear: true,
		Skills: &queryv1.MemberServiceTextList{}, GithubUrl: new(" https://github.com/grace "),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.School != nil || got.PhoneNumber != nil || got.LinkedinUrl != nil || got.GraduationYear != nil || len(got.Skills) != 0 {
		t.Errorf("after clearing: %+v", got)
	}
	if *got.Major != "Math" || *got.GithubUrl != "https://github.com/grace" || *got.PortfolioUrl != "https://ada.dev" || len(got.Interests) != 1 {
		t.Errorf("after clearing, the rest: %+v", got)
	}
	var skills []string
	r.scan(t, `SELECT skills FROM member WHERE user_id = 'u'`)(&skills)
	if skills == nil {
		t.Error("an emptied list was stored as NULL")
	}
	if !got.UpdatedAt.AsTime().After(got.CreatedAt.AsTime()) {
		t.Errorf("updated_at %v not after created_at %v", got.UpdatedAt.AsTime(), got.CreatedAt.AsTime())
	}
}

func TestUpdateRefusesWhatRegisterDoes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "u", "nobody")
	if _, err := r.register(t, "u", nil); err != nil {
		t.Fatal(err)
	}
	_, err := r.update(t, "u", &queryv1.MemberServiceUpdateRequest{FirstName: new("R2D2"), PhoneNumber: new("+0"), LinkedinUrl: new("nope")})
	invalid(t, "name", err, "Invalid name format")
	invalid(t, "phone", err, "Invalid phone number")
	invalid(t, "url", err, "Invalid URL")
	_, err = r.update(t, "u", &queryv1.MemberServiceUpdateRequest{GraduationYear: new(int32(2030)), ClearGraduationYear: true})
	invalid(t, "both", err, "Name a graduation year or clear it, not both")
	_, err = r.update(t, "u", &queryv1.MemberServiceUpdateRequest{GraduationYear: new(int32(1999))})
	rejected(t, "year", err)
	_, err = r.update(t, "u", &queryv1.MemberServiceUpdateRequest{Skills: &queryv1.MemberServiceTextList{Items: make([]string, 21)}})
	rejected(t, "skills", err)

	_, err = r.update(t, "nobody", &queryv1.MemberServiceUpdateRequest{School: new("MIT")})
	rpctest.Refused(t, "no profile", err, connect.CodeNotFound, "Member not found")
}

// me is kept a minute and the form re-reads straight after saving, so the update
// has to evict it, and the portal context, the directory and the profile cache.
func TestUpdateEvictsWhatReportsTheMember(t *testing.T) {
	t.Parallel()
	r := newCachedRig(t)
	r.users(t, "u", "other")
	if _, err := r.register(t, "u", nil); err != nil {
		t.Fatal(err)
	}
	if got := r.me(t, "u"); got.GetSchool() != "" {
		t.Fatalf("school before: %v", got.School)
	}
	for _, key := range []string{portalctx.Key("u"), "members:list:all:50:0", "user:u:profile"} {
		r.cache.Set(key, "stale", time.Minute)
	}
	r.cache.Set("member:me:other", "stale", time.Minute)
	r.cache.Set("hackathon:current-id", "kept", time.Minute)

	if _, err := r.update(t, "u", &queryv1.MemberServiceUpdateRequest{School: new("MIT")}); err != nil {
		t.Fatal(err)
	}
	if got := r.me(t, "u"); got.GetSchool() != "MIT" {
		t.Errorf("me after the update: %v", got.GetSchool())
	}
	for _, key := range []string{portalctx.Key("u"), "members:list:all:50:0", "user:u:profile", "member:me:other"} {
		if _, ok := cache.Get[string](r.cache, key); ok {
			t.Errorf("%s was kept", key)
		}
	}
	if _, ok := cache.Get[string](r.cache, "hackathon:current-id"); !ok {
		t.Error("the update evicted another namespace")
	}
}
