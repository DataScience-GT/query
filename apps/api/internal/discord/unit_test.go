// ports: packages/api/src/services/discord/discord.test.ts
package discord

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

var update = flag.Bool("update", false, "rewrite the go section of testdata/golden.json")

const secret = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"

var base = State{U: "user-1", H: "hack-1", R: new(1), T: "invite"}

func TestStateRoundTrips(t *testing.T) {
	t.Parallel()
	now := time.Now()
	token, err := SignState(base, secret, now)
	if err != nil {
		t.Fatal(err)
	}
	got := VerifyState(token, secret, "user-1", now)
	if got == nil || got.U != base.U || got.H != base.H || got.R == nil || *got.R != 1 || got.T != base.T {
		t.Errorf("got %+v", got)
	}
}

func TestStateRejectsATamperedBodyOrSignature(t *testing.T) {
	t.Parallel()
	now := time.Now()
	token, _ := SignState(base, secret, now)
	body, sig, _ := strings.Cut(token, ".")
	forged := b64.EncodeToString([]byte(`{"u":"user-2","h":"hack-1","r":1,"t":"invite","n":"a","e":` + "9999999999999" + `}`))
	for name, bad := range map[string]string{
		"forged body":    forged + "." + sig,
		"longer sig":     body + "." + sig + "x",
		"garbage":        "garbage",
		"empty":          "",
		"no body":        "." + sig,
		"another secret": token,
	} {
		s := secret
		if name == "another secret" {
			s = strings.Repeat("y", 40)
		}
		if VerifyState(bad, s, "", now) != nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestStateRejectsAnExpiredState(t *testing.T) {
	t.Parallel()
	now := time.UnixMilli(1_000_000)
	token, _ := SignState(base, secret, now)
	if VerifyState(token, secret, "", now.Add(StateTTL-time.Millisecond)) == nil {
		t.Error("a state inside its ten minutes was refused")
	}
	if VerifyState(token, secret, "", now.Add(StateTTL+time.Millisecond)) != nil {
		t.Error("an expired state was accepted")
	}
}

// The signed state stays bound to the user it was made for.
func TestStateRejectsADifferentSignedInUser(t *testing.T) {
	t.Parallel()
	now := time.Now()
	token, _ := SignState(State{U: "judge-1", H: "hack-1", T: "portal"}, secret, now)
	if got := VerifyState(token, secret, "judge-1", now); got == nil || got.U != "judge-1" {
		t.Errorf("got %+v", got)
	}
	if VerifyState(token, secret, "judge-2", now) != nil {
		t.Error("a state for another user was accepted")
	}
}

func TestStateNeedsItsUserAndHackathonAndExpiryToBeTheRightTypes(t *testing.T) {
	t.Parallel()
	now := time.UnixMilli(1_000_000)
	for _, payload := range []string{
		`{"h":"h","e":9999999}`,        // no user
		`{"u":"u","e":9999999}`,        // no hackathon
		`{"u":"u","h":"h"}`,            // no expiry
		`{"u":1,"h":"h","e":9999999}`,  // a user that is not a string
		`{"u":"u","h":"h","e":"soon"}`, // an expiry that is not a number
		`not json`,
	} {
		body := b64.EncodeToString([]byte(payload))
		if VerifyState(body+"."+mac(body, secret), secret, "", now) != nil {
			t.Errorf("%s was accepted", payload)
		}
	}
}

func TestPickBloomEndsAThousandSequentialAssignmentsWithinOneOfEachOther(t *testing.T) {
	t.Parallel()
	counts := map[string]int{}
	for range 1000 {
		counts[PickBloom(counts, func() float64 { return 0.5 })]++
	}
	least, most, total := 1000, 0, 0
	for _, b := range Blooms {
		least, most, total = min(least, counts[b.Key]), max(most, counts[b.Key]), total+counts[b.Key]
	}
	if most-least > 1 || total != 1000 {
		t.Errorf("counts %v", counts)
	}
}

func TestPickBloomBreaksTiesWithTheRandomSource(t *testing.T) {
	t.Parallel()
	if got := PickBloom(map[string]int{}, func() float64 { return 0 }); got != "cherry_blossom" {
		t.Errorf("got %s", got)
	}
	if got := PickBloom(map[string]int{}, func() float64 { return 0.999 }); got != "rose" {
		t.Errorf("got %s", got)
	}
	// Only the flowers with the fewest members are tied.
	counts := map[string]int{}
	for _, b := range Blooms {
		counts[b.Key] = 2
	}
	counts["tulip"], counts["lotus"] = 1, 1
	if got := PickBloom(counts, func() float64 { return 0.999 }); got != "lotus" {
		t.Errorf("got %s", got)
	}
}

func TestBloomsHaveAStableNumberOneToEight(t *testing.T) {
	t.Parallel()
	var numbers []int32
	for _, b := range Blooms {
		numbers = append(numbers, b.Number)
	}
	if !slices.Equal(numbers, []int32{1, 2, 3, 4, 5, 6, 7, 8}) {
		t.Errorf("numbers %v", numbers)
	}
	if b := BloomByKey(new("tulip")); b == nil || b.Number != 3 {
		t.Errorf("tulip is %v", b)
	}
	if BloomByKey(nil) != nil || BloomByKey(new("kale")) != nil {
		t.Error("an unknown key is a flower")
	}
}

type brokenConn struct{ conn }

func (brokenConn) Begin(context.Context) (pgx.Tx, error) { return nil, errors.New("db down") }

func TestAutoAssignBloomsReturnsWhenTheAssignmentFailsSoAnAcceptanceStillSucceeds(t *testing.T) {
	t.Parallel()
	AutoAssignBlooms(t.Context(), brokenConn{}, "hack-1")
}

func TestRamadanFlagIsOneOnlyWhenOptedInAndFastingYes(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		optIn   bool
		fasting *string
		want    int
	}{{true, new("Yes"), 1}, {true, new("No"), 0}, {true, nil, 0}, {false, new("Yes"), 0}} {
		if got := ramadanFlag(c.optIn, c.fasting); got != c.want {
			t.Errorf("%v: got %d", c, got)
		}
	}
}

func TestConfigIsNilUnlessTheThreeRequiredVariablesAreSet(t *testing.T) {
	t.Parallel()
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if ConfigFromEnv(env(nil)) != nil || ConfigFromEnv(env(map[string]string{"DISCORD_CLIENT_ID": "1", "DISCORD_CLIENT_SECRET": "s"})) != nil {
		t.Error("an incomplete config was taken")
	}
	got := ConfigFromEnv(env(map[string]string{"DISCORD_CLIENT_ID": "1", "DISCORD_CLIENT_SECRET": "s", "DISCORD_INVITE_URL": "https://discord.gg/abc"}))
	if got == nil || *got != (Config{"1", "s", "https://discord.gg/abc"}) {
		t.Errorf("got %+v", got)
	}
	// Values are trimmed, and an invite that is not https is no invite.
	got = ConfigFromEnv(env(map[string]string{"DISCORD_CLIENT_ID": " 1 ", "DISCORD_CLIENT_SECRET": "s", "DISCORD_INVITE_URL": " https://discord.gg/abc\n"}))
	if got == nil || got.ClientID != "1" || got.InviteURL != "https://discord.gg/abc" {
		t.Errorf("trimmed: got %+v", got)
	}
	if ConfigFromEnv(env(map[string]string{"DISCORD_CLIENT_ID": "1", "DISCORD_CLIENT_SECRET": "s", "DISCORD_INVITE_URL": "http://discord.gg/abc"})) != nil {
		t.Error("an http invite was taken")
	}
	if TokenSecret(env(map[string]string{"NEXTAUTH_SECRET": "n"})) != "n" || TokenSecret(env(map[string]string{"AUTH_SECRET": "a", "NEXTAUTH_SECRET": "n"})) != "a" {
		t.Error("AUTH_SECRET comes first, then NEXTAUTH_SECRET")
	}
}

func accepted(status string) rolesInput {
	return rolesInput{registration: &status, hackathonStatus: "open"}
}

func TestAHackerIsEligibleOnceAcceptedWithNoAnswerToImComingNeeded(t *testing.T) {
	t.Parallel()
	for status, want := range map[string]bool{"approved": true, "checked_in": true, "pending": false, "waitlisted": false, "rejected": false, "": false} {
		if IsAcceptedHacker(status) != want {
			t.Errorf("IsAcceptedHacker(%q) = %v", status, !want)
		}
	}
	// The role follows the status alone: an accepted hacker holds it, nobody else.
	for status, want := range map[string]bool{"approved": true, "checked_in": true, "pending": false, "waitlisted": false, "rejected": false} {
		if got := rolesFor(accepted(status)).Hacker; got != want {
			t.Errorf("%s: hacker = %v", status, got)
		}
	}
}

func TestEachRoleIsHeldIndependentlyAndInAnyCombination(t *testing.T) {
	t.Parallel()
	none := rolesInput{hackathonStatus: "open"}
	with := func(f func(*rolesInput)) Roles { in := none; f(&in); return rolesFor(in) }
	for name, c := range map[string]struct {
		got, want Roles
	}{
		"nothing":            {rolesFor(none), Roles{}},
		"judge":              {with(func(in *rolesInput) { in.judge = true }), Roles{Judge: true}},
		"staff tier":         {with(func(in *rolesInput) { in.staff = true }), Roles{Volunteer: true}},
		"approved volunteer": {with(func(in *rolesInput) { in.approvedVolunteer = true }), Roles{Volunteer: true}},
		"all three": {with(func(in *rolesInput) { in.registration, in.judge, in.staff = new("approved"), true, true }),
			Roles{Hacker: true, Judge: true, Volunteer: true}},
		"pending hacker who judges": {with(func(in *rolesInput) { in.registration, in.judge = new("pending"), true }), Roles{Judge: true}},
	} {
		if c.got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, c.got, c.want)
		}
	}
}

func TestABannedPersonLosesTheHackerRoleAndKeepsJudgeAndVolunteer(t *testing.T) {
	t.Parallel()
	got := rolesFor(rolesInput{registration: new("approved"), banned: true, judge: true, staff: true, hackathonStatus: "open"})
	if got != (Roles{Judge: true, Volunteer: true}) {
		t.Errorf("got %+v", got)
	}
}

func TestTheVolunteerStaffTierHoldsARoleOnlyWhileTheEditionIsOpenOrLive(t *testing.T) {
	t.Parallel()
	for status, want := range map[string]bool{"open": true, "closed": true, "in_progress": true, "draft": false, "announced": false, "completed": false, "cancelled": false} {
		if got := rolesFor(rolesInput{staff: true, hackathonStatus: status}).Volunteer; got != want {
			t.Errorf("%s: %v", status, got)
		}
	}
}

func TestAnApprovedVolunteerHoldsARoleFromTheAnnouncementUntilTheEditionIsOver(t *testing.T) {
	t.Parallel()
	for status, want := range map[string]bool{"announced": true, "open": true, "closed": true, "in_progress": true, "draft": false, "completed": false, "cancelled": false} {
		if got := rolesFor(rolesInput{approvedVolunteer: true, hackathonStatus: status}).Volunteer; got != want {
			t.Errorf("%s: %v", status, got)
		}
	}
}

func TestNobodyHoldsARoleInAnEditionThatIsOver(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"completed", "cancelled"} {
		in := rolesInput{registration: new("approved"), judge: true, staff: true, approvedVolunteer: true, hackathonStatus: status}
		if got := rolesFor(in); got != (Roles{}) {
			t.Errorf("%s: %+v", status, got)
		}
	}
}

func TestAnyReportsWhetherAnyoneHoldsARole(t *testing.T) {
	t.Parallel()
	if (Roles{}).Any() || !(Roles{Volunteer: true}).Any() {
		t.Error("Any is wrong")
	}
}

func TestMetadataAlwaysHasAllFiveFieldsWithTheHackersThreeAtZeroForAnyoneElse(t *testing.T) {
	t.Parallel()
	flower := &HackerPayload{Bloom: 4, Ramadan: 1}
	for name, c := range map[string]struct {
		roles  Roles
		hacker *HackerPayload
		want   Metadata
	}{
		"hacker":                                 {Roles{Hacker: true}, flower, Metadata{Accepted: 1, FoodGroup: 4, Ramadan: 1}},
		"judge":                                  {Roles{Judge: true}, nil, Metadata{Judge: 1}},
		"volunteer":                              {Roles{Volunteer: true}, nil, Metadata{Volunteer: 1}},
		"a flower is never sent to a non-hacker": {Roles{Judge: true}, flower, Metadata{Judge: 1}},
		"nobody":                                 {Roles{}, nil, ZeroMetadata},
		"all three":                              {Roles{true, true, true}, flower, Metadata{1, 4, 1, 1, 1}},
	} {
		if got := MetadataFor(c.roles, c.hacker); got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}

// The five fields sent are the five registered in Discord, which is the most it allows.
func TestRegisteredLinkedRolesMetadataIsExactlyWhatTheLinkSends(t *testing.T) {
	t.Parallel()
	script, err := os.ReadFile("../../../../tooling/scripts/src/discord-register-metadata.ts")
	if err != nil {
		t.Fatal(err)
	}
	var registered []string
	for _, m := range regexp.MustCompile(`key: "(\w+)"`).FindAllStringSubmatch(string(script), -1) {
		registered = append(registered, m[1])
	}
	raw, _ := json.Marshal(MetadataFor(Roles{true, true, true}, &HackerPayload{1, 1}))
	var sent map[string]int
	_ = json.Unmarshal(raw, &sent)
	var keys []string
	for k := range sent {
		keys = append(keys, k)
	}
	slices.Sort(registered)
	slices.Sort(keys)
	if !slices.Equal(registered, keys) || len(registered) > 5 {
		t.Errorf("registered %v, sent %v", registered, keys)
	}
}

func TestSignatureChangesWithEveryFieldAndEndsInTheVolunteerFlag(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{ZeroMetadata.Signature(): true}
	for _, m := range []Metadata{{Accepted: 1}, {FoodGroup: 3}, {Ramadan: 1}, {Judge: 1}, {Volunteer: 1}} {
		seen[m.Signature()] = true
	}
	if len(seen) != 6 {
		t.Errorf("%d distinct signatures of 6", len(seen))
	}
	if !strings.HasSuffix(Metadata{Volunteer: 1}.Signature(), "v1") || strings.HasSuffix(Metadata{Judge: 1}.Signature(), "v1") {
		t.Error("the signature does not end in the volunteer flag")
	}
	if got := (Metadata{1, 4, 1, 0, 1}).Signature(); got != "a1f4r1j0v1" {
		t.Errorf("got %s", got)
	}
}

func TestStoredTokensRoundTripAndNeverShowTheTokenInTheSealedValue(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("k", 40)
	sealed, err := SealToken("a-discord-access-token", key, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^v1\.[\w-]+\.[\w-]+\.[\w-]+$`).MatchString(sealed) || strings.Contains(sealed, "a-discord-access-token") {
		t.Errorf("sealed %q", sealed)
	}
	if got, ok := OpenToken(&sealed, key, "user-1"); !ok || got != "a-discord-access-token" {
		t.Errorf("opened %q %v", got, ok)
	}
}

func TestStoredTokensAreSealedDifferentlyEachTime(t *testing.T) {
	t.Parallel()
	a, _ := SealToken("same", secret, "user-1")
	b, _ := SealToken("same", secret, "user-1")
	if a == b {
		t.Error("two seals of one token are equal")
	}
}

func TestStoredTokensDoNotOpenForAnotherPersonAnotherSecretOrAMalformedValue(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("k", 40)
	sealed, _ := SealToken("tok", key, "user-1")
	if _, ok := OpenToken(&sealed, key, "user-2"); ok {
		t.Error("opened for another person")
	}
	if _, ok := OpenToken(&sealed, strings.Repeat("j", 40), "user-1"); ok {
		t.Error("opened under another secret")
	}
	for _, bad := range []string{"", "garbage", "v2.a.b.c", sealed + ".extra", "v1.a.b"} {
		if _, ok := OpenToken(&bad, key, "user-1"); ok {
			t.Errorf("opened %q", bad)
		}
	}
	if _, ok := OpenToken(nil, key, "user-1"); ok {
		t.Error("opened nothing")
	}
}

func TestStoredTokensFailWhenAnyPartIsChangedOrTheTagIsCutShort(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("k", 40)
	sealed, _ := SealToken("tok-to-protect", key, "user-1")
	parts := strings.Split(sealed, ".")
	flip := func(part string) string {
		raw, _ := b64.DecodeString(part)
		raw[0] ^= 1
		return b64.EncodeToString(raw)
	}
	join := func(p ...string) string { return strings.Join(p, ".") }
	short, _ := b64.DecodeString(parts[3])
	for name, bad := range map[string]string{
		"ciphertext": join(parts[0], parts[1], flip(parts[2]), parts[3]),
		"iv":         join(parts[0], flip(parts[1]), parts[2], parts[3]),
		"tag":        join(parts[0], parts[1], parts[2], flip(parts[3])),
		"short tag":  join(parts[0], parts[1], parts[2], b64.EncodeToString(short[:8])),
	} {
		if _, ok := OpenToken(&bad, key, "user-1"); ok {
			t.Errorf("opened with a changed %s", name)
		}
	}
}

// golden.json holds what the TypeScript made ("ts") and what this code makes ("go",
// by -update): the two must read each other for the stored tokens and the links in
// flight to survive. "ts" was generated from packages/api/src/services/discord/
// token-crypto.ts and state.ts at commit 8b6a4dca, by testdata/vectors.mts gen, and
// the TypeScript opened "go" with vectors.mts verify; both live in that commit only.
type goldenToken struct {
	Secret string `json:"secret"`
	UserID string `json:"userId"`
	Plain  string `json:"plain"`
	Sealed string `json:"sealed"`
}

type goldenState struct {
	Secret string `json:"secret"`
	Now    int64  `json:"now"`
	Input  State  `json:"input"`
	Token  string `json:"token"`
}

func TestGoldenVectorsFromTheTypeScript(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		TS struct {
			Tokens []struct {
				Secret string `json:"secret"`
				UserID string `json:"userId"`
				Plain  string `json:"plain"`
				Sealed string `json:"sealed"`
			} `json:"tokens"`
			States       []goldenState `json:"states"`
			AuthorizeURL string        `json:"authorizeUrl"`
		} `json:"ts"`
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.TS.Tokens) < 3 || len(g.TS.States) < 3 {
		t.Fatalf("golden.json has %d tokens and %d states, want 3 of each or more", len(g.TS.Tokens), len(g.TS.States))
	}
	for _, v := range g.TS.Tokens {
		if got, ok := OpenToken(&v.Sealed, v.Secret, v.UserID); !ok || got != v.Plain {
			t.Errorf("a token the TypeScript sealed for %s opens as %q, %v", v.UserID, got, ok)
		}
		if _, ok := OpenToken(&v.Sealed, v.Secret, "someone-else"); ok {
			t.Errorf("it opened for another person")
		}
	}
	for _, v := range g.TS.States {
		now := time.UnixMilli(v.Now)
		got := VerifyState(v.Token, v.Secret, v.Input.U, now)
		if got == nil || got.U != v.Input.U || got.H != v.Input.H || got.T != v.Input.T || (got.R == nil) != (v.Input.R == nil) || (got.R != nil && *got.R != *v.Input.R) {
			t.Errorf("a state the TypeScript signed for %s verifies as %+v", v.Input.U, got)
		}
		if VerifyState(v.Token, v.Secret, "someone-else", now) != nil || VerifyState(v.Token, v.Secret, "", now.Add(StateTTL+time.Millisecond)) != nil {
			t.Errorf("it verified for another person, or after it expired")
		}
	}

	// The authorize URL is the one the TypeScript built, parameter for parameter.
	d := New(nil, Options{Config: &Config{ClientID: "1234567890", ClientSecret: "s", InviteURL: "https://discord.gg/x"}, Origin: "https://datasciencegt.org"})
	state := g.TS.States[0].Token
	q := func(k, v string) string { return k + "=" + url.QueryEscape(v) }
	got := "https://discord.com/oauth2/authorize?" + q("response_type", "code") + "&" + q("client_id", d.opts.Config.ClientID) + "&" +
		q("scope", "identify role_connections.write guilds.join") + "&" + q("prompt", "consent") + "&" + q("redirect_uri", d.RedirectURI()) + "&" + q("state", state)
	if got != g.TS.AuthorizeURL {
		t.Errorf("authorize URL\n got %s\nwant %s", got, g.TS.AuthorizeURL)
	}
}

// -update writes what Go makes: sealed tokens and states with a fixed nonce, which
// the TypeScript opened once, at the commit named above.
func TestGoldenVectorsForTheTypeScriptToRead(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatal(err)
	}
	var whole map[string]json.RawMessage
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	const goldenSecret = "golden-secret-0123456789-0123456789-0123456789"
	const now = 1_800_000_000_000
	var tokens []goldenToken
	for _, c := range [][2]string{{"user-1", "a-discord-access-token"}, {"user_01H8Z", "refresh.token/with+symbols="}, {"ünïcode-user", "tok-\U0001F338-bloom"}} {
		sealed, err := SealToken(c[1], goldenSecret, c[0])
		if err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, goldenToken{goldenSecret, c[0], c[1], sealed})
	}
	var states []goldenState
	for i, in := range []State{
		{U: "user-1", H: "8c0e5f7a-0000-4000-8000-000000000001", R: new(1), T: "invite"},
		{U: "user-1", H: "8c0e5f7a-0000-4000-8000-000000000001", R: new(0), T: "portal"},
		{U: "ünïcode-user", H: "8c0e5f7a-0000-4000-8000-000000000002", T: "portal"},
	} {
		// A fixed nonce, so the token is the same every run.
		token, err := signWith(in, []byte{byte(i), 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, goldenSecret, time.UnixMilli(now))
		if err != nil {
			t.Fatal(err)
		}
		states = append(states, goldenState{goldenSecret, now, in, token})
	}
	if *update {
		out, _ := json.Marshal(map[string]any{"tokens": tokens, "states": states})
		whole["go"] = out
		raw, _ := json.MarshalIndent(whole, "", "  ")
		if err := os.WriteFile("testdata/golden.json", append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	var stored struct {
		States []goldenState `json:"states"`
	}
	if err := json.Unmarshal(whole["go"], &stored); err != nil {
		t.Fatal(err)
	}
	// What Go signs is what was committed, so a change to the format is a diff.
	if len(stored.States) != len(states) {
		t.Fatalf("golden.json has %d go states, want %d: run with -update", len(stored.States), len(states))
	}
	for i := range states {
		if stored.States[i].Token != states[i].Token {
			t.Errorf("state %d changed: run with -update if it is meant to\n got %s\nwant %s", i, states[i].Token, stored.States[i].Token)
		}
	}
}

// Only a change that crosses what a status decides marks anyone: an edition that
// ends or reopens, opens or closes registration to the volunteer staff tier, or
// starts or stops taking applications.
func TestStatusMovesRolesOnlyAcrossWhatAStatusDecides(t *testing.T) {
	for _, c := range []struct {
		from, to string
		want     bool
	}{
		{"open", "completed", true},
		{"cancelled", "open", true},
		{"announced", "open", true},
		{"open", "announced", true},
		{"draft", "announced", true},
		{"open", "closed", false},
		{"closed", "in_progress", false},
		{"completed", "cancelled", false},
		{"open", "open", false},
	} {
		if got := StatusMovesRoles(c.from, c.to); got != c.want {
			t.Errorf("%s to %s: %v, want %v", c.from, c.to, got, c.want)
		}
	}
}
