package authjs_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/photos"
	"github.com/DataScience-GT/query/apps/api/internal/photos/photostest"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/authjs"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

type rig struct {
	pool *pgxpool.Pool
	srv  *rpctest.Server
	c    queryv1connect.AuthServiceClient
}

func newRig(t *testing.T) *rig {
	t.Helper()
	return newRigStoring(t, nil)
}

// newRigStoring is a rig with a photo bucket.
func newRigStoring(t *testing.T, store photos.Store) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewAuthServiceHandler(authjs.New(pool, store), opts...)
	})
	return &rig{pool: pool, srv: srv, c: queryv1connect.NewAuthServiceClient(http.DefaultClient, srv.InternalURL)}
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// issue is one request for a code: from where, for whom.
func (r *rig) issue(t *testing.T, ip, email string) queryv1.AuthIssueOutcome {
	t.Helper()
	req := &queryv1.AuthServiceIssueCodeRequest{Identifier: email, Code: "123456"}
	if ip != "" {
		req.ClientIp = &ip
	}
	res, err := r.c.IssueCode(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Outcome
}

func (r *rig) busy(t *testing.T, ip, email string) bool {
	t.Helper()
	return r.issue(t, ip, email) == queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_BUSY
}

func (r *rig) sent(t *testing.T, ip, email string) bool {
	t.Helper()
	return r.issue(t, ip, email) == queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_CODE
}

func (r *rig) withAccount(t *testing.T, local, domain string) string {
	t.Helper()
	email := local + "@" + domain
	r.exec(t, `INSERT INTO "user" (id, email) VALUES ($1, $2)`, "acct-"+local+"-"+domain, email)
	return email
}

func (r *rig) issued(t *testing.T, key string) int {
	t.Helper()
	return r.count(t, `SELECT coalesce(max(codes_issued), 0) FROM auth_code_throttle WHERE identifier = $1`, key)
}

func (r *rig) verify(t *testing.T, email, code string) *queryv1.AuthServiceVerifyCodeResponse {
	t.Helper()
	res, err := r.c.VerifyCode(t.Context(), connect.NewRequest(&queryv1.AuthServiceVerifyCodeRequest{Email: email, Code: code}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// ---- the adapter ----

func TestGetUserByEmailIsCaseBlindAndTheOldestVerifiedWins(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO "user" (id, email, "emailVerified") VALUES ('v', 'John.Doe@gatech.edu', now())`)

	get := func(email string) *queryv1.AuthUser {
		res, err := r.c.GetUserByEmail(t.Context(), connect.NewRequest(&queryv1.AuthServiceGetUserByEmailRequest{Email: email}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.User
	}
	if u := get("john.doe@GATECH.edu"); u == nil || u.Id != "v" || u.EmailVerified == nil {
		t.Errorf("another case: %v", u)
	}
	if u := get("nobody@gatech.edu"); u != nil {
		t.Errorf("an unknown address: %v", u)
	}
}

func TestUsersAccountsAndSessions(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := t.Context()
	name := "Ada"
	created, err := r.c.CreateUser(ctx, connect.NewRequest(&queryv1.AuthServiceCreateUserRequest{Name: &name, Email: "ada@x.test", EmailVerified: timestamppb.Now()}))
	if err != nil || created.Msg.User.Id == "" || created.Msg.User.GetName() != "Ada" {
		t.Fatalf("create: %v, %v", created, err)
	}
	id := created.Msg.User.Id

	// A field that is not sent stays; one that is sent changes.
	img := "https://x.test/a.png"
	updated, err := r.c.UpdateUser(ctx, connect.NewRequest(&queryv1.AuthServiceUpdateUserRequest{Id: id, Image: &img}))
	if err != nil || updated.Msg.User.GetName() != "Ada" || updated.Msg.User.GetImage() != img {
		t.Errorf("update: %v, %v", updated, err)
	}

	if _, err := r.c.LinkAccount(ctx, connect.NewRequest(&queryv1.AuthServiceLinkAccountRequest{
		UserId: id, Type: "oidc", Provider: "google", ProviderAccountId: "g-1",
	})); err != nil {
		t.Fatal(err)
	}
	byAccount := func() *queryv1.AuthUser {
		res, err := r.c.GetUserByAccount(ctx, connect.NewRequest(&queryv1.AuthServiceGetUserByAccountRequest{Provider: "google", ProviderAccountId: "g-1"}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.User
	}
	if u := byAccount(); u == nil || u.Id != id {
		t.Errorf("by account: %v", u)
	}
	if _, err := r.c.UnlinkAccount(ctx, connect.NewRequest(&queryv1.AuthServiceUnlinkAccountRequest{Provider: "google", ProviderAccountId: "g-1"})); err != nil {
		t.Fatal(err)
	}
	if u := byAccount(); u != nil {
		t.Errorf("after unlink: %v", u)
	}

	// A session is returned expired or not: Auth.js judges it.
	past := timestamppb.New(time.Now().Add(-time.Hour))
	if _, err := r.c.CreateSession(ctx, connect.NewRequest(&queryv1.AuthServiceCreateSessionRequest{
		Session: &queryv1.AuthSession{SessionToken: "tok", UserId: id, Expires: past},
	})); err != nil {
		t.Fatal(err)
	}
	got, err := r.c.GetSessionAndUser(ctx, connect.NewRequest(&queryv1.AuthServiceGetSessionAndUserRequest{SessionToken: "tok"}))
	if err != nil || got.Msg.Session == nil || got.Msg.User.GetId() != id {
		t.Fatalf("get session: %v, %v", got, err)
	}
	later := timestamppb.New(time.Now().Add(time.Hour))
	up, err := r.c.UpdateSession(ctx, connect.NewRequest(&queryv1.AuthServiceUpdateSessionRequest{SessionToken: "tok", Expires: later}))
	if err != nil || up.Msg.Session == nil || !up.Msg.Session.Expires.AsTime().After(time.Now()) {
		t.Errorf("update session: %v, %v", up, err)
	}
	missing, err := r.c.UpdateSession(ctx, connect.NewRequest(&queryv1.AuthServiceUpdateSessionRequest{SessionToken: "nope", Expires: later}))
	if err != nil || missing.Msg.Session != nil {
		t.Errorf("update of a missing session: %v, %v", missing, err)
	}
	if _, err := r.c.DeleteSession(ctx, connect.NewRequest(&queryv1.AuthServiceDeleteSessionRequest{SessionToken: "tok"})); err != nil {
		t.Fatal(err)
	}
	got, err = r.c.GetSessionAndUser(ctx, connect.NewRequest(&queryv1.AuthServiceGetSessionAndUserRequest{SessionToken: "tok"}))
	if err != nil || got.Msg.Session != nil || got.Msg.User != nil {
		t.Errorf("after delete: %v, %v", got, err)
	}
}

// A sign-in link works once, however the requests race.
func TestAVerificationTokenIsUsedOnce(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	ctx := t.Context()
	if _, err := r.c.CreateVerificationToken(ctx, connect.NewRequest(&queryv1.AuthServiceCreateVerificationTokenRequest{
		Token: &queryv1.AuthVerificationToken{Identifier: "a@x.test", Token: "hash", Expires: timestamppb.New(time.Now().Add(time.Hour))},
	})); err != nil {
		t.Fatal(err)
	}
	var wins, mu = 0, sync.Mutex{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			res, err := r.c.UseVerificationToken(ctx, connect.NewRequest(&queryv1.AuthServiceUseVerificationTokenRequest{Identifier: "a@x.test", Token: "hash"}))
			if err == nil && res.Msg.Token != nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if wins != 1 {
		t.Errorf("%d calls got the token, want 1", wins)
	}
}

// ---- who may call it ----

func TestItIsNotReachableUnderRPC(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if got := r.post(t, r.srv.URL, queryv1connect.AuthServiceGetSessionAndUserProcedure, `{"sessionToken":"x"}`); got != http.StatusNotFound {
		t.Errorf("under /rpc: %d, want 404", got)
	}
}

// ---- the caps on codes ----

func TestOneNetworkIsStoppedAtItsHourlyCapWhileAnotherStillGetsACode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i := range 40 {
		// A host in the same /24 each time, and a domain of its own each time.
		if !r.sent(t, fmt.Sprintf("203.0.113.%d", i+1), fmt.Sprintf("u%d@net%d.test", i, i)) {
			t.Fatalf("request %d was refused", i)
		}
	}
	if spent := r.issued(t, "*global*"); spent != 40 {
		t.Fatalf("deployment slots spent: %d", spent)
	}
	if !r.busy(t, "203.0.113.200", "late@net-late.test") {
		t.Error("the 41st on the /24 was not refused")
	}
	// Refused before it took anything else.
	if spent := r.issued(t, "*global*"); spent != 40 {
		t.Errorf("a refused request spent a slot: %d", spent)
	}
	if !r.sent(t, "198.51.100.5", "other@net-other.test") {
		t.Error("another network was refused")
	}
}

func TestOneDomainIsStoppedAtItsCapWhateverTheNetworks(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i := range 20 {
		if !r.sent(t, fmt.Sprintf("100.64.%d.1", i), fmt.Sprintf("bot%d@catchall.test", i)) {
			t.Fatalf("request %d was refused", i)
		}
	}
	if !r.busy(t, "100.64.200.1", "bot-late@catchall.test") {
		t.Error("the 21st on the domain was not refused")
	}
	if !r.sent(t, "100.64.201.1", "real@other.test") {
		t.Error("another domain was refused")
	}
}

func TestABigSchoolsDomainTakesManyMoreCodes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i := range 120 {
		if r.busy(t, fmt.Sprintf("100.65.%d.1", i), fmt.Sprintf("s%d@gatech.edu", i)) {
			t.Fatalf("request %d was refused", i)
		}
	}
	if !r.busy(t, "100.65.250.1", "sx@gatech.edu") {
		t.Error("the 121st was not refused")
	}
}

func TestTheDeploymentWideCapHoldsForPeopleWithAnAccountToo(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO auth_code_throttle (identifier, issue_window_start, codes_issued) VALUES ('*global*', now(), 300)`)
	if !r.busy(t, "198.51.100.77", "late@global.test") {
		t.Error("a new address was sent a code past the cap")
	}
	if !r.busy(t, "198.51.100.78", r.withAccount(t, "spent", "school.test")) {
		t.Error("a person with an account was sent a code past the cap")
	}
}

func TestMadeUpAddressesCannotSpendTheDaysShareOfPeopleWithAnAccount(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO auth_code_throttle (identifier, issue_window_start, codes_issued) VALUES ('*daily-new*', now(), 200)`)
	if !r.busy(t, "100.70.1.1", "made-up@daily.test") {
		t.Error("a made-up address was sent a code past its share of the day")
	}
	if !r.sent(t, "100.70.2.1", r.withAccount(t, "member", "school.test")) {
		t.Error("a person with an account was refused while only made-up addresses spent the day")
	}
	if n := r.issued(t, "*daily*"); n != 1 {
		t.Errorf("the day counted %d, want 1: the refused request must spend nothing", n)
	}
}

func TestADaysMail(t *testing.T) {
	t.Parallel()
	setDaily := func(r *rig, t *testing.T, issued int, hoursAgo int) {
		r.exec(t, `INSERT INTO auth_code_throttle (identifier, issue_window_start, codes_issued) VALUES ('*daily*', now() - $1 * interval '1 hour', $2)
			ON CONFLICT (identifier) DO UPDATE SET issue_window_start = now() - $1 * interval '1 hour', codes_issued = $2`, hoursAgo, issued)
	}

	t.Run("counts every code that goes out", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		for i := range 3 {
			r.issue(t, fmt.Sprintf("100.69.%d.1", i), fmt.Sprintf("day%d@daily.test", i))
		}
		if n := r.issued(t, "*daily*"); n != 3 {
			t.Errorf("counted %d", n)
		}
	})
	t.Run("stops all sign-in email at the cap, for people with an account too", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		real := r.withAccount(t, "daily", "school.test")
		setDaily(r, t, 399, 0)
		if !r.sent(t, "100.69.10.1", "last@daily.test") {
			t.Error("the last of the day was refused")
		}
		if !r.busy(t, "100.69.11.1", "after@daily.test") || !r.busy(t, "100.69.12.1", real) {
			t.Error("mail went out past the day's cap")
		}
		if n := r.issued(t, "*daily*"); n != 400 {
			t.Errorf("counted %d", n)
		}
	})
	t.Run("starts over when the UTC day turns", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		setDaily(r, t, 400, 25)
		if !r.sent(t, "100.69.20.1", "new-day@daily.test") {
			t.Error("refused on a new day")
		}
		if n := r.issued(t, "*daily*"); n != 1 {
			t.Errorf("counted %d", n)
		}
	})
	t.Run("spends nothing from the day on a request another cap refused", func(t *testing.T) {
		t.Parallel()
		r := newRig(t)
		for i := range 20 {
			r.issue(t, fmt.Sprintf("100.69.%d.1", 30+i), fmt.Sprintf("y%d@refused.test", i))
		}
		spent := r.issued(t, "*daily*")
		r.issue(t, "100.69.99.1", "over@refused.test")
		if n := r.issued(t, "*daily*"); n != spent {
			t.Errorf("a refused request spent the day: %d -> %d", spent, n)
		}
	})
}

func TestTheSameAddressAskingAgainWithinTheMinuteSendsNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if !r.sent(t, "198.51.100.30", "twice@repeat.test") {
		t.Fatal("the first was not sent")
	}
	// The first code is still in the inbox, and nothing is wrong.
	if got := r.issue(t, "198.51.100.30", "twice@repeat.test"); got != queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_RECENT {
		t.Errorf("the repeat: %v", got)
	}
	if n := r.count(t, `SELECT count(*) FROM "verificationToken" WHERE identifier = 'twice@repeat.test'`); n != 1 {
		t.Errorf("%d code rows", n)
	}
}

func TestFakeAddressesFillingADomainDoNotMakePeopleWithAnAccountWait(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	real := r.withAccount(t, "real", "big.edu")
	for i := range 120 {
		if r.busy(t, fmt.Sprintf("100.66.%d.1", i), fmt.Sprintf("fake%d@big.edu", i)) {
			t.Fatalf("fake %d was refused", i)
		}
	}
	if !r.busy(t, "100.66.200.1", "new@big.edu") {
		t.Error("someone new on the full domain was not held back")
	}
	if !r.sent(t, "100.66.201.1", real) {
		t.Error("someone with an account was held back")
	}
}

func TestEveryoneWithAnAccountCanSignInFromOneSharedNetworkAndNewAddressesStillHitTheirCap(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i := range 50 {
		if !r.sent(t, fmt.Sprintf("192.0.2.%d", i+1), r.withAccount(t, fmt.Sprintf("venue%d", i), "school.test")) {
			t.Fatalf("venue guest %d was refused", i)
		}
	}
	// They did not use the network's hour: strangers on it get all 40.
	for i := range 40 {
		if !r.sent(t, fmt.Sprintf("192.0.2.%d", i+100), fmt.Sprintf("new%d@stranger%d.test", i, i)) {
			t.Fatalf("stranger %d was refused", i)
		}
	}
	if !r.busy(t, "192.0.2.250", "late@stranger-late.test") {
		t.Error("the 41st unknown address was not refused")
	}
	if !r.sent(t, "192.0.2.251", r.withAccount(t, "venue-last", "school.test")) {
		t.Error("one more person with an account was refused")
	}
}

func TestOneNetworkCannotTakeTheWholeDeploymentsHourWithAccounts(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	emails := make([]string, 152)
	for i := range emails {
		emails[i] = r.withAccount(t, fmt.Sprintf("known%d", i), "catchall.test")
	}
	for i := range 150 {
		if !r.sent(t, fmt.Sprintf("198.18.0.%d", i%250+1), emails[i]) {
			t.Fatalf("request %d was refused", i)
		}
	}
	if !r.busy(t, "198.18.0.251", emails[150]) {
		t.Error("the 151st from that /24 was not refused")
	}
	if !r.sent(t, "198.18.1.1", emails[151]) {
		t.Error("another network was refused")
	}
	if n := r.issued(t, "*global*"); n != 151 {
		t.Errorf("deployment slots spent: %d", n)
	}
}

func TestPartOfTheDeploymentsHourIsKeptForPeopleWithAnAccount(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	real := r.withAccount(t, "headroom", "school.test")
	for i := range 200 {
		if r.busy(t, fmt.Sprintf("100.67.%d.1", i), fmt.Sprintf("n%d@fresh%d.test", i, i)) {
			t.Fatalf("new address %d was refused", i)
		}
	}
	if !r.busy(t, "100.67.250.1", "late@fresh-late.test") {
		t.Error("a new address past 200 was sent a code")
	}
	if !r.sent(t, "100.67.251.1", real) {
		t.Error("a person with an account was refused")
	}
	if n := r.issued(t, "*global*"); n != 201 {
		t.Errorf("deployment slots spent: %d", n)
	}
}

func TestARefusedNewAddressSpendsNothingFromEitherBudget(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i := range 20 {
		r.issue(t, fmt.Sprintf("100.68.%d.1", i), fmt.Sprintf("x%d@refused.test", i))
	}
	spent, spentNew := r.issued(t, "*global*"), r.issued(t, "*global-new*")
	if !r.busy(t, "100.68.200.1", "over@refused.test") {
		t.Fatal("the 21st on the domain was not refused")
	}
	if r.issued(t, "*global*") != spent || r.issued(t, "*global-new*") != spentNew {
		t.Error("a refused request spent a slot")
	}
}

// Each network has its own cap for an address.
func TestAnAddressIsCappedPerNetworkAndOverall(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i, email := range []string{r.withAccount(t, "owner", "school.test"), "nobody@school.test"} {
		ask := func(network int) bool {
			// Drop the live code, or a repeat inside the minute sends nothing.
			r.exec(t, `DELETE FROM "verificationToken"`)
			return r.sent(t, fmt.Sprintf("100.%d.%d.1", 80+i, network), email)
		}
		for network := range 4 {
			for n := range 5 {
				if !ask(network) {
					t.Fatalf("%s: request %d from network %d was refused", email, n+1, network)
				}
			}
			if ask(network) {
				t.Errorf("%s: a sixth from network %d was sent", email, network)
			}
		}
		if ask(9) {
			t.Errorf("%s: a 21st in the hour was sent", email)
		}
		// The day's caps, after the hour's have started over.
		r.exec(t, `UPDATE auth_code_throttle SET issue_window_start = now() - interval '2 hours' WHERE identifier NOT LIKE 'day%'`)
		r.exec(t, `UPDATE auth_code_throttle SET codes_issued = 15 WHERE identifier = $1`, fmt.Sprintf("day-from:100.%d.0.0/24 %s", 80+i, email))
		if ask(0) {
			t.Errorf("%s: a 16th of the day from one network was sent", email)
		}
		r.exec(t, `UPDATE auth_code_throttle SET codes_issued = 60 WHERE identifier = $1`, "day:"+email)
		if ask(9) {
			t.Errorf("%s: a 61st of the day was sent", email)
		}
	}
}

func TestOneNetworkHasADailyShareOfNewAddresses(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO auth_code_throttle (identifier, issue_window_start, codes_issued) VALUES ('ip-day:100.90.1.0/24', now(), 100)`)
	for _, c := range []struct {
		name, ip, email string
		sent            bool
	}{
		{"a new address from the spent network", "100.90.1.1", "new@day.test", false},
		{"an account from the spent network", "100.90.1.2", r.withAccount(t, "member", "school.test"), true},
		{"a new address from another network", "100.90.2.1", "other@day.test", true},
	} {
		if got := r.sent(t, c.ip, c.email); got != c.sent {
			t.Errorf("%s: sent = %v, want %v", c.name, got, c.sent)
		}
	}
}

// ---- a locked address ----

// lock gives the address 20 wrong guesses, as the code route charges them.
func (r *rig) lock(t *testing.T, email string) {
	t.Helper()
	for range 4 {
		r.exec(t, `DELETE FROM "verificationToken" WHERE identifier = $1`, email)
		r.exec(t, `INSERT INTO "verificationToken" (identifier, token, expires) VALUES ($1, 'custom:246810', now() + interval '10 minutes')`, email)
		for range 5 {
			if got := r.verify(t, email, "000000").Status; got != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_WRONG_CODE {
				t.Fatalf("a wrong guess: %v", got)
			}
		}
	}
}

func (r *rig) minutesLeft(t *testing.T, email string) *float64 {
	t.Helper()
	var m *float64
	err := r.pool.QueryRow(t.Context(), `SELECT extract(epoch FROM (locked_until - now())) / 60 FROM auth_code_throttle WHERE identifier = $1`, email).Scan(&m)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAnAddressLockedOutOfCodesIsSentTheLinkAndNoCode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	email := "victim@example.test"
	r.exec(t, `INSERT INTO "user" (id, email, "emailVerified") VALUES ('owner', $1, now())`, email)
	r.lock(t, email)
	r.exec(t, `DELETE FROM "verificationToken" WHERE identifier = $1`, email)

	if got := r.issue(t, "", email); got != queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_LINK {
		t.Fatalf("outcome %v, want LINK", got)
	}
	// Nothing for a guesser to aim at.
	if n := r.count(t, `SELECT count(*) FROM "verificationToken" WHERE identifier = $1 AND token LIKE 'custom:%'`, email); n != 0 {
		t.Errorf("%d code rows", n)
	}
	// The link counts against the day's mail as well as the hour's.
	if n := r.issued(t, "*daily*"); n != 1 {
		t.Errorf("day counted %d", n)
	}
}

func TestALinkCountsAgainstTheSameHourlyCapsAsACode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	email := "capped@example.test"
	r.lock(t, email)
	got := 0
	for range 6 {
		if o := r.issue(t, "", email); o == queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_LINK {
			got++
		}
	}
	if got != 5 {
		t.Errorf("%d links went out, want 5 an hour", got)
	}
}

func TestAnAddressThatIsNotLockedIsSentACode(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	if got := r.issue(t, "", "fine@example.test"); got != queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_CODE {
		t.Errorf("outcome %v", got)
	}
	if n := r.count(t, `SELECT count(*) FROM "verificationToken" WHERE identifier = 'fine@example.test' AND token = 'custom:123456'`); n != 1 {
		t.Errorf("%d code rows", n)
	}
}

func TestADiscardedCodeCanBeAskedForAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.issue(t, "", "mail@example.test")
	if _, err := r.c.DiscardCode(t.Context(), connect.NewRequest(&queryv1.AuthServiceDiscardCodeRequest{Identifier: "mail@example.test", Code: "123456"})); err != nil {
		t.Fatal(err)
	}
	if !r.sent(t, "", "mail@example.test") {
		t.Error("the retry sent nothing")
	}
}

// ---- guessing at a code ----

func TestWrongGuessesLockTheAddressForFifteenMinutesThenTwiceAsLong(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	email := "lock@example.test"
	const right = "246810"
	issue := func() {
		r.exec(t, `DELETE FROM "verificationToken" WHERE identifier = $1`, email)
		r.exec(t, `INSERT INTO "verificationToken" (identifier, token, expires) VALUES ($1, $2, now() + interval '10 minutes')`, email, "custom:"+right)
	}
	endLock := func() {
		r.exec(t, `UPDATE auth_code_throttle SET locked_until = now() - interval '1 second' WHERE identifier = $1`, email)
	}

	r.lock(t, email)
	issue()
	if got := r.verify(t, email, right).Status; got != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_PAUSED {
		t.Fatalf("the right code while locked: %v", got)
	}
	if m := r.minutesLeft(t, email); m == nil || *m < 14.5 || *m > 15 {
		t.Errorf("first lock: %v minutes", m)
	}

	endLock()
	issue()
	res := r.verify(t, email, right)
	if res.Status != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_OK || res.SessionToken == "" {
		t.Fatalf("after the lock ran out: %v", res)
	}
	// A sign-in forgets the lock and the failures.
	if n := r.count(t, `SELECT count(*) FROM auth_code_throttle WHERE identifier = $1 AND failures = 0 AND lockouts = 0 AND locked_until IS NULL`, email); n != 1 {
		t.Error("the sign-in did not clear the lock")
	}
	// The session is stored for the user it made, with the email account linked.
	if n := r.count(t, `SELECT count(*) FROM session s JOIN "user" u ON u.id = s."userId" JOIN account a ON a."userId" = u.id
		WHERE s."sessionToken" = $1 AND u.email = $2 AND a.provider = 'nodemailer' AND u."emailVerified" IS NOT NULL`, res.SessionToken, email); n != 1 {
		t.Errorf("session rows: %d", n)
	}

	// Nobody signed in between, so the next lock lasts twice as long.
	r.lock(t, email)
	if m := r.minutesLeft(t, email); m == nil || int(*m+0.5) != 15 {
		t.Fatalf("lock after a sign-in: %v", m)
	}
	endLock()
	r.lock(t, email)
	if m := r.minutesLeft(t, email); m == nil || int(*m+0.5) != 30 {
		t.Errorf("second lock in a row: %v minutes, want 30", m)
	}
}

func TestSigningInAnotherWayLiftsTheLockWhateverTheCase(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	email := "oauth@example.test"
	r.lock(t, email)
	if r.minutesLeft(t, email) == nil {
		t.Fatal("not locked")
	}
	if _, err := r.c.ClearFailures(t.Context(), connect.NewRequest(&queryv1.AuthServiceClearFailuresRequest{Email: " OAuth@Example.TEST "})); err != nil {
		t.Fatal(err)
	}
	if r.minutesLeft(t, email) != nil {
		t.Error("still locked")
	}
}

func TestAWrongCodeIsChargedToTheLiveCodeAndTheAddress(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	email := "member@gatech.edu"
	live := func(attempts int) {
		r.exec(t, `DELETE FROM "verificationToken" WHERE identifier = $1`, email)
		r.exec(t, `INSERT INTO "verificationToken" (identifier, token, expires, attempts) VALUES ($1, 'custom:123456', now() + interval '1 minute', $2)`, email, attempts)
	}
	rows := func() (attempts, failures int) {
		attempts = r.count(t, `SELECT coalesce(max(attempts), -1) FROM "verificationToken" WHERE identifier = $1`, email)
		failures = r.count(t, `SELECT coalesce(max(failures), 0) FROM auth_code_throttle WHERE identifier = $1`, email)
		return
	}

	live(0)
	if got := r.verify(t, "Member@GaTech.edu", "000000").Status; got != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_WRONG_CODE {
		t.Fatalf("status %v", got)
	}
	if a, f := rows(); a != 1 || f != 1 {
		t.Errorf("attempts %d failures %d, want 1 and 1", a, f)
	}

	// The fifth wrong guess burns the code.
	live(4)
	r.verify(t, email, "000000")
	if a, _ := rows(); a != -1 {
		t.Errorf("the code survived its fifth wrong guess: %d", a)
	}

	// Out of attempts: even the right code is refused, and the row is dropped.
	live(5)
	if got := r.verify(t, email, "123456").Status; got != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_WRONG_CODE {
		t.Errorf("right code out of attempts: %v", got)
	}
	if a, _ := rows(); a != -1 {
		t.Errorf("the spent code survived: %d", a)
	}
}

func TestNoLiveCodeIsNotChargedToTheAddress(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for range 25 {
		if got := r.verify(t, "empty@gatech.edu", "123456").Status; got != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_NO_LIVE_CODE {
			t.Fatalf("status %v", got)
		}
	}
	// Charging these would let anyone lock a chosen address out of sign-in.
	if n := r.count(t, `SELECT count(*) FROM auth_code_throttle WHERE identifier = 'empty@gatech.edu'`); n != 0 {
		t.Error("an address with no code was charged")
	}
}

func TestAnExpiredCodeIsUsedUpAndSignsNobodyIn(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO "verificationToken" (identifier, token, expires) VALUES ('old@gatech.edu', 'custom:123456', now() - interval '1 minute')`)
	if got := r.verify(t, "old@gatech.edu", "123456").Status; got != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_EXPIRED {
		t.Errorf("status %v", got)
	}
	if n := r.count(t, `SELECT count(*) FROM "verificationToken"`) + r.count(t, `SELECT count(*) FROM session`) + r.count(t, `SELECT count(*) FROM "user"`); n != 0 {
		t.Errorf("%d rows left or made", n)
	}
}

// An OAuth sign-up kept its case; the code for the lowercased address finds it
// instead of making a second account.
func TestAGuessedRightCodeFindsTheExistingUser(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.exec(t, `INSERT INTO "user" (id, email, name) VALUES ('ada', 'Ada@Example.test', 'Ada Lovelace')`)
	r.exec(t, `INSERT INTO "verificationToken" (identifier, token, expires) VALUES ('ada@example.test', 'custom:123456', now() + interval '1 minute')`)

	res := r.verify(t, "ADA@example.test", "123456")
	if res.Status != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_OK {
		t.Fatalf("status %v", res.Status)
	}
	if n := r.count(t, `SELECT count(*) FROM "user"`); n != 1 {
		t.Errorf("%d users, want the one that exists", n)
	}
}

// ---- the sign-in routes' limits ----

func TestTheSignInRoutesAreLimitedByClient(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	check := func(kind queryv1.AuthRateKind, ip, email string) bool {
		res, err := r.c.CheckRate(t.Context(), connect.NewRequest(&queryv1.AuthServiceCheckRateRequest{Kind: kind, ClientIp: ip, Email: email}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Allowed
	}
	for i := range 300 {
		if !check(queryv1.AuthRateKind_AUTH_RATE_KIND_SIGNIN_EMAIL, "203.0.113.1", "") {
			t.Fatalf("request %d was limited", i)
		}
	}
	if check(queryv1.AuthRateKind_AUTH_RATE_KIND_SIGNIN_EMAIL, "203.0.113.1", "") {
		t.Error("the 301st was allowed")
	}
	if !check(queryv1.AuthRateKind_AUTH_RATE_KIND_SIGNIN_EMAIL, "203.0.113.2", "") {
		t.Error("another client was limited")
	}

	// Guesses at one address are bounded whatever clients they come from.
	for i := range 5 {
		if !check(queryv1.AuthRateKind_AUTH_RATE_KIND_VERIFY_EMAIL, fmt.Sprintf("198.51.100.%d", i), "Guessed@x.test") {
			t.Fatalf("guess %d was limited", i)
		}
	}
	if check(queryv1.AuthRateKind_AUTH_RATE_KIND_VERIFY_EMAIL, "198.51.100.9", "guessed@X.test") {
		t.Error("the 6th guess at one address was allowed")
	}
}

func (r *rig) verifyRate(t *testing.T, ip, email string) bool {
	t.Helper()
	res, err := r.c.CheckRate(t.Context(), connect.NewRequest(&queryv1.AuthServiceCheckRateRequest{Kind: queryv1.AuthRateKind_AUTH_RATE_KIND_VERIFY_EMAIL, ClientIp: ip, Email: email}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Allowed
}

func TestAClientAlreadyRefusedCannotKeepAnotherAddressesGuessBucketEmpty(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i := 0; r.verifyRate(t, "203.0.113.50", fmt.Sprintf("own%d@x.test", i)); i++ {
		if i > 1000 {
			t.Fatal("the client was never limited")
		}
	}
	for range 10 {
		if r.verifyRate(t, "203.0.113.50", "owner@x.test") {
			t.Fatal("an emptied client was allowed")
		}
	}
	if !r.verifyRate(t, "198.51.100.5", "owner@x.test") {
		t.Error("the owner was refused by a bucket the attacker drained from a refused client")
	}
}

func TestAnEmptiedGuessBucketLocksTheAddressSoItsOwnerIsSentTheLink(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	victim := "owner@x.test"
	r.exec(t, `INSERT INTO "verificationToken" (identifier, token, expires) VALUES ($1, 'custom:246810', now() + interval '10 minutes')`, victim)
	for i := range 30 {
		r.verifyRate(t, fmt.Sprintf("192.0.2.%d", i+1), victim)
	}
	if m := r.minutesLeft(t, victim); m == nil || *m <= 0 {
		t.Fatalf("not locked: %v", m)
	}
	if got := r.issue(t, "198.51.100.5", victim); got != queryv1.AuthIssueOutcome_AUTH_ISSUE_OUTCOME_LINK {
		t.Errorf("the owner was sent %v, want the link", got)
	}
}

func TestGuessBucketRefusalsForAnAddressWithNoLiveCodeAreNotCharged(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for i := range 40 {
		r.verifyRate(t, fmt.Sprintf("192.0.2.%d", i+1), "nobody@x.test")
	}
	if n := r.count(t, `SELECT count(*) FROM auth_code_throttle`); n != 0 {
		t.Errorf("%d throttle rows made for an address with no code", n)
	}
}

// An empty or overlong code or address is a wrong code, not an error, and costs no row.
func TestEmptyAndOverlongInputIsAWrongCodeNotAnError(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	long := strings.Repeat("a", 400)
	for name, in := range map[string][2]string{
		"empty address":    {"", "123456"},
		"empty code":       {"a@x.test", ""},
		"overlong address": {long + "@x.test", "123456"},
		"overlong code":    {"a@x.test", strings.Repeat("1", 65)},
	} {
		if got := r.verify(t, in[0], in[1]).Status; got != queryv1.AuthVerifyStatus_AUTH_VERIFY_STATUS_NO_LIVE_CODE {
			t.Errorf("%s: status %v", name, got)
		}
		res, err := r.c.CheckRate(t.Context(), connect.NewRequest(&queryv1.AuthServiceCheckRateRequest{
			Kind: queryv1.AuthRateKind_AUTH_RATE_KIND_VERIFY_EMAIL, ClientIp: long, Email: in[0],
		}))
		if err != nil || !res.Msg.Allowed {
			t.Errorf("%s: CheckRate %v, %v", name, res, err)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM auth_code_throttle`); n != 0 {
		t.Errorf("%d throttle rows made", n)
	}
}

func (r *rig) emailLimited(t *testing.T) bool {
	t.Helper()
	res, err := r.c.GetEmailLimit(t.Context(), connect.NewRequest(&queryv1.AuthServiceGetEmailLimitRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Limited
}

func (r *rig) markEmailLimited(t *testing.T, daily bool) {
	t.Helper()
	if _, err := r.c.MarkEmailLimited(t.Context(), connect.NewRequest(&queryv1.AuthServiceMarkEmailLimitedRequest{Daily: daily})); err != nil {
		t.Fatal(err)
	}
}

// pausedFor says whether the pause ends within the last minute of minutes from now.
func (r *rig) pausedFor(t *testing.T, minutes int) bool {
	t.Helper()
	return r.count(t, `SELECT count(*) FROM auth_code_throttle WHERE identifier = '*mail-limited*'
		AND locked_until BETWEEN now() + ($1::int - 1) * interval '1 minute' AND now() + $1::int * interval '1 minute'`, minutes) == 1
}

func TestTheEmailLimitLastsAsLongAsTheRefusalCallsFor(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	const expire = `UPDATE auth_code_throttle SET locked_until = now() - interval '1 second' WHERE identifier = '*mail-limited*'`
	if r.emailLimited(t) {
		t.Fatal("limited before any refusal")
	}
	r.markEmailLimited(t, false)
	if !r.emailLimited(t) || !r.pausedFor(t, 5) {
		t.Fatal("a passing refusal did not pause for 5 minutes")
	}
	r.markEmailLimited(t, true)
	if !r.pausedFor(t, 60) {
		t.Fatal("the daily quota did not pause for an hour")
	}
	r.markEmailLimited(t, false)
	if !r.pausedFor(t, 60) {
		t.Fatal("a passing refusal cut the hour short")
	}
	r.exec(t, expire)
	if r.emailLimited(t) {
		t.Fatal("still limited after the pause")
	}
	r.markEmailLimited(t, false)
	if !r.emailLimited(t) || !r.pausedFor(t, 5) {
		t.Error("a later refusal did not pause again")
	}
}

func TestTheEmailLimitIsOnWhileTheDaysCodesAreSpent(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	set := func(key string, daysAgo, issued int) {
		t.Helper()
		r.exec(t, `DELETE FROM auth_code_throttle`)
		r.exec(t, `INSERT INTO auth_code_throttle (identifier, issue_window_start, codes_issued)
			VALUES ($1, now() - $2 * interval '1 day', $3)`, key, daysAgo, issued)
	}
	for name, c := range map[string]struct {
		key             string
		daysAgo, issued int
		want            bool
	}{
		"spent today":                   {"*daily*", 0, 400, true},
		"one left today":                {"*daily*", 0, 399, false},
		"spent yesterday":               {"*daily*", 1, 400, false},
		"new addresses' share is spent": {"*daily-new*", 0, 200, false},
	} {
		set(c.key, c.daysAgo, c.issued)
		if got := r.emailLimited(t); got != c.want {
			t.Errorf("%s: limited %v, want %v", name, got, c.want)
		}
		if n := r.issued(t, c.key); n != c.issued {
			t.Errorf("%s: reading left %d issued, want %d", name, n, c.issued)
		}
	}
}

func TestOrdinaryCallersCannotReachTheEmailLimit(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for _, procedure := range []string{
		queryv1connect.AuthServiceMarkEmailLimitedProcedure,
		queryv1connect.AuthServiceGetEmailLimitProcedure,
	} {
		if got := r.post(t, r.srv.URL, procedure, `{}`); got == http.StatusOK {
			t.Errorf("%s: answered outside /internal", procedure)
		}
	}
	if r.emailLimited(t) {
		t.Error("the refused call set the limit")
	}
}

func TestInvalidRequestsAreRefused(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for name, body := range map[string]string{
		"a code that is not six digits": `{"identifier":"a@x.test","code":"12ab56"}`,
	} {
		if got := r.post(t, r.srv.InternalURL, queryv1connect.AuthServiceIssueCodeProcedure, body); got == http.StatusOK {
			t.Errorf("%s: accepted", name)
		}
	}
}

func (r *rig) post(t *testing.T, base, procedure, body string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+procedure, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

func TestUpdateUserDropsTheUploadedPhotoItReplaces(t *testing.T) {
	t.Parallel()
	store := &photostest.Store{}
	r := newRigStoring(t, store)
	link, err := photos.Save(t.Context(), store, "u1", []byte("\x89PNG\r\n\x1a\n png"))
	if err != nil {
		t.Fatal(err)
	}
	r.exec(t, `INSERT INTO "user" (id, email, image) VALUES ('u1', 'u1@example.test', $1)`, link)
	update := func(req *queryv1.AuthServiceUpdateUserRequest) {
		t.Helper()
		if _, err := r.c.UpdateUser(t.Context(), connect.NewRequest(req)); err != nil {
			t.Fatal(err)
		}
	}

	// Neither a change of something else nor the same image back loses it.
	update(&queryv1.AuthServiceUpdateUserRequest{Id: "u1", Name: new("Ada")})
	update(&queryv1.AuthServiceUpdateUserRequest{Id: "u1", Image: &link})
	if len(store.Keys()) != 1 {
		t.Fatalf("objects: %v", store.Keys())
	}
	update(&queryv1.AuthServiceUpdateUserRequest{Id: "u1", Image: new("https://lh3.googleusercontent.com/a/x")})
	if keys := store.Keys(); len(keys) != 0 {
		t.Errorf("objects left: %v", keys)
	}
}
