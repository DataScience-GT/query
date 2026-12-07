// ports: packages/api/src/.internal-tests/discord-link.db.test.ts (myDiscord and unlinkDiscord as the portal reaches them), sites/mainweb/app/(portal)/api/discord/{connect,callback}/route.ts (the checks the two routes made)
package discord_test

import (
	"context"
	"flag"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	domain "github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/discord/discordtest"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

const secret = "tttttttttttttttttttttttttttttttttttttttt"

type env struct {
	t     *testing.T
	pool  *pgxpool.Pool
	srv   *rpctest.Server
	world *discordtest.World
	d     *domain.Discord
}

func start(t *testing.T, mod ...func(*domain.Options)) *env {
	t.Helper()
	pool, _ := testdb.New(t)
	world := discordtest.New(t)
	o := domain.Options{
		Config: &domain.Config{ClientID: "client-1", ClientSecret: "secret-1", InviteURL: "https://discord.gg/test"},
		Secret: secret, API: world.URL(), Origin: "https://datasciencegt.org",
	}
	for _, m := range mod {
		m(&o)
	}
	d := domain.New(pool, o)
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewDiscordServiceHandler(discord.New(pool, d), opts...)
	})
	return &env{t: t, pool: pool, srv: srv, world: world, d: d}
}

// as is a client that calls as the user, or anonymously when it is empty.
func (e *env) as(user string, opts ...connect.ClientOption) queryv1connect.DiscordServiceClient {
	if user != "" {
		opts = append(opts, rpctest.As(user))
	}
	return queryv1connect.NewDiscordServiceClient(http.DefaultClient, e.srv.URL, opts...)
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
}

func (e *env) id(sql string, args ...any) string {
	e.t.Helper()
	var id string
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&id); err != nil {
		e.t.Fatalf("%s: %v", sql, err)
	}
	return id
}

func (e *env) user(tag string) string { return rpctest.User(e.t, e.pool, "dl-"+tag) }

func (e *env) hackathon(tag, status string, start time.Time) string {
	return e.id(`INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, $2, $3, $4) RETURNING id`, "DL "+tag, start, start.Add(48*time.Hour), status)
}

var soon = time.Date(2027, 2, 26, 14, 0, 0, 0, time.UTC)

func (e *env) participant(h, u, status string) string {
	return e.id(`INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, ramadan_fasting) VALUES ($1, $2, $3, 'Yes') RETURNING id`, h, u, status)
}

func (e *env) judge(h, u string) {
	e.exec(`INSERT INTO judge (user_id, hackathon_id, is_active) VALUES ($1, $2, true)`, u, h)
}

// link makes the user link as an account through the service, as the routes do.
func (e *env) link(user, h, account string) *queryv1.DiscordServiceCompleteLinkResponse {
	e.t.Helper()
	state := e.start(user, &queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Then: "portal"}).Msg.GetState()
	res, err := e.as(user).CompleteLink(e.t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{State: state, Code: "code-" + account}))
	if err != nil {
		e.t.Fatal(err)
	}
	return res.Msg
}

func (e *env) start(user string, req *queryv1.DiscordServiceStartLinkRequest) *connect.Response[queryv1.DiscordServiceStartLinkResponse] {
	e.t.Helper()
	res, err := e.as(user).StartLink(e.t.Context(), connect.NewRequest(req))
	if err != nil {
		e.t.Fatal(err)
	}
	return res
}

func (e *env) mine(user string, hackathon *string) *queryv1.DiscordServiceMyDiscordResponse {
	e.t.Helper()
	res, err := e.as(user).MyDiscord(e.t.Context(), connect.NewRequest(&queryv1.DiscordServiceMyDiscordRequest{HackathonId: hackathon}))
	if err != nil {
		e.t.Fatal(err)
	}
	return res.Msg
}

func code(err error) connect.Code {
	if err == nil {
		return 0
	}
	return connect.CodeOf(err)
}

func TestEveryMethodRefusesAnAnonymousCaller(t *testing.T) {
	e := start(t)
	c := e.as("")
	ctx := t.Context()
	_, err1 := c.MyDiscord(ctx, connect.NewRequest(&queryv1.DiscordServiceMyDiscordRequest{}))
	_, err2 := c.UnlinkDiscord(ctx, connect.NewRequest(&queryv1.DiscordServiceUnlinkDiscordRequest{HackathonId: "00000000-0000-4000-8000-000000000000"}))
	_, err3 := c.StartLink(ctx, connect.NewRequest(&queryv1.DiscordServiceStartLinkRequest{Then: "portal"}))
	_, err4 := c.CompleteLink(ctx, connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{}))
	for i, err := range []error{err1, err2, err3, err4} {
		rpctest.Refused(t, []string{"MyDiscord", "UnlinkDiscord", "StartLink", "CompleteLink"}[i], err, connect.CodeUnauthenticated, "Not authenticated")
	}
}

func TestMyDiscordSaysNothingAppliesToSomeoneWhoHoldsNoRole(t *testing.T) {
	e := start(t)
	u := e.user("nobody")
	got := e.mine(u, nil)
	if got.Hackathon != nil || !got.Enabled || got.Eligible || got.Linked || got.Username != nil || got.FoodGroup != nil || got.Fasting || got.RamadanOptIn || got.Roles == nil || got.Roles.Hacker || got.Roles.Judge || got.Roles.Volunteer {
		t.Errorf("got %v", got)
	}
}

func TestMyDiscordShowsTheBloomLazilyHidesItFromTheUnacceptedAndUnlinkClearsTheLink(t *testing.T) {
	e := start(t)
	e.world.Set(func(w *discordtest.World) { w.Username = "ada" })
	h := e.hackathon("my", "open", soon)
	u := e.user("my")
	p := e.participant(h, u, "approved")
	stranger := e.user("my-stranger")

	before := e.mine(u, &h)
	if !before.Eligible || before.FoodGroup.GetName() == "" || !before.Fasting || before.Hackathon.GetId() != h || before.Hackathon.GetName() != "DL my" {
		t.Fatalf("got %v", before)
	}
	// The group exists whether or not they ever link: it is their meal wave.
	if key := e.id(`SELECT food_group FROM hackathon_participant WHERE id = $1`, p); key != before.FoodGroup.Key {
		t.Errorf("stored %s, shown %s", key, before.FoodGroup.Key)
	}
	if b := domain.BloomByKey(&before.FoodGroup.Key); b == nil || int32(b.Number) != before.FoodGroup.Number || b.Name != before.FoodGroup.Name {
		t.Errorf("bloom %v", before.FoodGroup)
	}
	if got := e.mine(stranger, &h); got.Eligible || got.FoodGroup != nil || got.Linked {
		t.Errorf("stranger: %v", got)
	}

	if res := e.link(u, h, "d-my"); !res.Ok {
		t.Fatalf("%v", res)
	}
	linked := e.mine(u, &h)
	if !linked.Linked || linked.GetUsername() != "ada" || linked.RamadanOptIn {
		t.Errorf("linked: %v", linked)
	}

	if _, err := e.as(u).UnlinkDiscord(t.Context(), connect.NewRequest(&queryv1.DiscordServiceUnlinkDiscordRequest{HackathonId: h})); err != nil {
		t.Fatal(err)
	}
	var user, name, bloom *string
	if err := e.pool.QueryRow(t.Context(), `SELECT discord_user_id, discord_username, food_group FROM hackathon_participant WHERE id = $1`, p).Scan(&user, &name, &bloom); err != nil {
		t.Fatal(err)
	}
	if user != nil || name != nil || bloom == nil || *bloom != before.FoodGroup.Key {
		t.Errorf("after unlink: %v %v %v", user, name, bloom)
	}
	if after := e.mine(u, &h); after.Linked {
		t.Error("still linked")
	}
}

func TestMyDiscordForAJudgeWithNoRegistrationHasNoBloomAndFollowsTheLink(t *testing.T) {
	e := start(t)
	h := e.hackathon("judge", "open", soon)
	u := e.user("judge")
	e.judge(h, u)
	got := e.mine(u, &h)
	if !got.Eligible || !got.Roles.Judge || got.Roles.Hacker || got.Linked || got.FoodGroup != nil || got.Fasting {
		t.Errorf("before: %v", got)
	}
	if res := e.link(u, h, "d-judge"); !res.Ok || res.GetHome() != "judge" {
		t.Fatalf("%v", res)
	}
	got = e.mine(u, &h)
	if !got.Linked || got.GetUsername() != "d-judge" || got.FoodGroup != nil || got.Fasting {
		t.Errorf("after: %v", got)
	}
	if _, err := e.as(u).UnlinkDiscord(t.Context(), connect.NewRequest(&queryv1.DiscordServiceUnlinkDiscordRequest{HackathonId: h})); err != nil {
		t.Fatal(err)
	}
	if e.mine(u, &h).Linked {
		t.Error("still linked")
	}
}

func TestMyDiscordWithNoEditionFindsTheNewestLiveOneForAVolunteer(t *testing.T) {
	e := start(t)
	u := e.user("vol-default")
	rpctest.Admin(t, e.pool, u, "volunteer")
	e.hackathon("vd-old", "completed", time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC))
	live := e.hackathon("vd-live", "open", time.Date(2033, 2, 1, 0, 0, 0, 0, time.UTC))
	e.hackathon("vd-next", "announced", time.Date(2034, 2, 1, 0, 0, 0, 0, time.UTC))
	got := e.mine(u, nil)
	if got.Hackathon.GetId() != live || !got.Roles.Volunteer {
		t.Errorf("got %v", got)
	}
}

func TestMyDiscordForABannedHackerIsNotEligible(t *testing.T) {
	e := start(t)
	h := e.hackathon("banned", "open", soon)
	u := e.user("banned")
	e.participant(h, u, "approved")
	e.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ($1, 'test')`, "dl-banned@gatech.edu")
	got := e.mine(u, &h)
	if got.Eligible || got.Roles.Hacker {
		t.Errorf("got %v", got)
	}
}

func TestMyDiscordNeverCarriesATokenOrAnythingAboutOne(t *testing.T) {
	e := start(t)
	h := e.hackathon("tok", "open", soon)
	u := e.user("tok")
	e.judge(h, u)
	e.link(u, h, "d-tok")
	var stored string
	if err := e.pool.QueryRow(t.Context(), `SELECT access_token_enc || ' ' || refresh_token_enc FROM discord_link WHERE user_id = $1`, u).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	out, _ := protojson.Marshal(e.mine(u, &h))
	for _, s := range append(e.world.Issued(), strings.Fields(stored)...) {
		if strings.Contains(string(out), s) {
			t.Errorf("the response holds %s", s)
		}
	}
	if strings.Contains(strings.ToLower(string(out)), "token") {
		t.Errorf("response %s", out)
	}
}

func TestMyDiscordIsNotEnabledWithoutDiscordSettings(t *testing.T) {
	e := start(t, func(o *domain.Options) { o.Config = nil })
	if got := e.mine(e.user("off"), nil); got.Enabled {
		t.Errorf("got %v", got)
	}
}

func TestMyDiscordRefusesAnIdThatIsNotAUUID(t *testing.T) {
	e := start(t)
	u := e.user("bad-id")
	bad := "not-a-uuid"
	_, err := e.as(u).MyDiscord(t.Context(), connect.NewRequest(&queryv1.DiscordServiceMyDiscordRequest{HackathonId: &bad}))
	if code(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v", err)
	}
	_, err = e.as(u).UnlinkDiscord(t.Context(), connect.NewRequest(&queryv1.DiscordServiceUnlinkDiscordRequest{HackathonId: "x"}))
	if code(err) != connect.CodeInvalidArgument {
		t.Errorf("got %v", err)
	}
}

func TestUnlinkKeepsTheLinkAndSaysSoWhenDiscordCannotBeReached(t *testing.T) {
	e := start(t)
	h := e.hackathon("unlink-fail", "open", soon)
	u := e.user("unlink-fail")
	e.judge(h, u)
	e.link(u, h, "d-uf")
	e.world.Set(func(w *discordtest.World) { w.PutStatus = 500 })
	req := &queryv1.DiscordServiceUnlinkDiscordRequest{HackathonId: h}
	_, err := e.as(u).UnlinkDiscord(t.Context(), connect.NewRequest(req))
	rpctest.Refused(t, "unlink", err, connect.CodeInternal, "Discord did not answer, so your roles were not cleared. Try again in a moment.")
	if !e.mine(u, &h).Linked {
		t.Error("the link was deleted")
	}

	e.world.Set(func(w *discordtest.World) { w.PutStatus = 0 })
	res, err := e.as(u).UnlinkDiscord(t.Context(), connect.NewRequest(req))
	if err != nil || !res.Msg.Ok || e.mine(u, &h).Linked {
		t.Errorf("%v, %v", res, err)
	}
	// With no link there is nothing to clear, and unlinking still works.
	if res, err := e.as(u).UnlinkDiscord(t.Context(), connect.NewRequest(req)); err != nil || !res.Msg.Ok {
		t.Errorf("%v, %v", res, err)
	}
}

func TestStartLinkAnswersWithTheAuthorizeURLAndAStateBoundToTheCaller(t *testing.T) {
	e := start(t)
	h := e.hackathon("start", "open", soon)
	u := e.user("start")
	e.participant(h, u, "approved")
	res := e.start(u, &queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Ramadan: proto.Bool(true), Then: "invite"}).Msg
	if res.Reason != nil || res.Url == nil || res.State == nil {
		t.Fatalf("got %v", res)
	}
	parsed, err := url.Parse(res.GetUrl())
	if err != nil || parsed.Host != "discord.com" || parsed.Path != "/oauth2/authorize" {
		t.Fatalf("url %s: %v", res.GetUrl(), err)
	}
	q := parsed.Query()
	if q.Get("response_type") != "code" || q.Get("client_id") != "client-1" || q.Get("scope") != "identify role_connections.write" || q.Get("prompt") != "consent" ||
		q.Get("redirect_uri") != "https://datasciencegt.org/api/discord/callback" || q.Get("state") != res.GetState() {
		t.Errorf("query %v", q)
	}
	state := domain.VerifyState(res.GetState(), secret, u, time.Now())
	if state == nil || state.U != u || state.H != h || state.T != "invite" || state.R == nil || *state.R != 1 {
		t.Errorf("state %+v", state)
	}
	if domain.VerifyState(res.GetState(), secret, "someone-else", time.Now()) != nil {
		t.Error("the state verifies for another person")
	}
	// No choice made keeps the stored one, which the state says with no value.
	res = e.start(u, &queryv1.DiscordServiceStartLinkRequest{Then: "portal"}).Msg
	if state := domain.VerifyState(res.GetState(), secret, u, time.Now()); state == nil || state.R != nil || state.T != "portal" || state.H != h {
		t.Errorf("state %+v", state)
	}
}

func TestStartLinkSaysNotAcceptedWhenThePersonHoldsNoRole(t *testing.T) {
	e := start(t)
	h := e.hackathon("start-no", "open", soon)
	u := e.user("start-no")
	e.participant(h, u, "pending")
	for _, edition := range []*string{&h, nil} {
		res := e.start(u, &queryv1.DiscordServiceStartLinkRequest{HackathonId: edition, Then: "portal"}).Msg
		if res.GetReason() != "not_accepted" || res.Url != nil || res.State != nil {
			t.Errorf("edition %v: %v", edition, res)
		}
	}
}

func TestStartLinkAndCompleteLinkAreNotFoundWithoutDiscordSettingsOrASecret(t *testing.T) {
	for name, mod := range map[string]func(*domain.Options){
		"no settings": func(o *domain.Options) { o.Config = nil },
		"no secret":   func(o *domain.Options) { o.Secret = "" },
	} {
		e := start(t, mod)
		u := e.user("off")
		_, err := e.as(u).StartLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceStartLinkRequest{Then: "portal"}))
		rpctest.Refused(t, name+": start", err, connect.CodeNotFound, "Not available")
		_, err = e.as(u).CompleteLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{}))
		rpctest.Refused(t, name+": complete", err, connect.CodeNotFound, "Not available")
	}
}

func TestStartLinkRefusesAThenThatIsNeitherInviteNorPortal(t *testing.T) {
	e := start(t)
	u := e.user("then")
	for _, then := range []string{"", "elsewhere"} {
		_, err := e.as(u).StartLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceStartLinkRequest{Then: then}))
		if code(err) != connect.CodeInvalidArgument {
			t.Errorf("then %q: %v", then, err)
		}
	}
}

func TestTheConnectRouteAllowsTenAttemptsAnHourPerPersonAndAddress(t *testing.T) {
	e := start(t)
	h := e.hackathon("limit", "open", soon)
	u := e.user("limit")
	e.participant(h, u, "approved")
	from := func(ip string) queryv1connect.DiscordServiceClient {
		return e.as(u, connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
			return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
				req.Header().Set(auth.ClientIPHeader, ip)
				return next(ctx, req)
			}
		})))
	}
	start := func(c queryv1connect.DiscordServiceClient) string {
		res, err := c.StartLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Then: "portal"}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetReason()
	}
	a := from("203.0.113.7")
	for i := range 10 {
		if reason := start(a); reason != "" {
			t.Fatalf("attempt %d: %s", i+1, reason)
		}
	}
	if reason := start(a); reason != "rate_limited" {
		t.Errorf("the 11th attempt: %q", reason)
	}
	// Another address, and the callback, have their own ten.
	if reason := start(from("203.0.113.8")); reason != "" {
		t.Errorf("another address: %q", reason)
	}
	res, err := a.CompleteLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{}))
	if err != nil || res.Msg.GetReason() != "bad_state" {
		t.Errorf("callback: %v, %v", res, err)
	}
}

func TestCompleteLinkLinksWithTheStateTheConnectStepMade(t *testing.T) {
	e := start(t)
	e.world.Set(func(w *discordtest.World) { w.Username, w.GlobalName = "ada", "Ada L" })
	h := e.hackathon("complete", "open", soon)
	u := e.user("complete")
	e.participant(h, u, "approved")
	state := e.start(u, &queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Ramadan: proto.Bool(true), Then: "invite"}).Msg.GetState()
	res, err := e.as(u).CompleteLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{State: state, Code: "code-d-complete"}))
	if err != nil {
		t.Fatal(err)
	}
	m := res.Msg
	if !m.Ok || m.GetThen() != "invite" || m.GetUsername() != "ada" || m.GetHome() != "hackathon" || m.GetInviteUrl() != "https://discord.gg/test" || m.Hackathon.GetId() != h || m.Reason != nil {
		t.Errorf("got %v", m)
	}
	if got, ok := e.world.Last("d-complete"); !ok || got.Accepted != 1 || got.Ramadan != 1 {
		t.Errorf("published %+v", got)
	}

	// Back to the portal sends no invite.
	state = e.start(u, &queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Then: "portal"}).Msg.GetState()
	res, err = e.as(u).CompleteLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{State: state, Code: "code-d-complete"}))
	if err != nil || !res.Msg.Ok || res.Msg.GetThen() != "portal" || res.Msg.InviteUrl != nil {
		t.Errorf("%v, %v", res, err)
	}
}

func TestCompleteLinkRefusesAStateThatIsNotTheCallers(t *testing.T) {
	e := start(t)
	h := e.hackathon("badstate", "open", soon)
	u, other := e.user("badstate"), e.user("badstate-other")
	e.participant(h, u, "approved")
	e.participant(h, other, "approved")
	theirs := e.start(other, &queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Then: "portal"}).Msg.GetState()
	mine := e.start(u, &queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Then: "portal"}).Msg.GetState()
	expired, _ := domain.SignState(domain.State{U: u, H: h, T: "portal"}, secret, time.Now().Add(-time.Hour))
	forged, _ := domain.SignState(domain.State{U: u, H: h, T: "portal"}, strings.Repeat("y", 40), time.Now())
	for name, state := range map[string]string{"another person's": theirs, "missing": "", "garbage": "garbage", "expired": expired, "signed under another secret": forged} {
		res, err := e.as(u).CompleteLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{State: state, Code: "code-x"}))
		if err != nil || res.Msg.Ok || res.Msg.GetReason() != "bad_state" || res.Msg.Hackathon != nil {
			t.Errorf("%s: %v, %v", name, res, err)
		}
	}
	if len(e.world.Paths()) != 0 {
		t.Errorf("Discord was called: %v", e.world.Paths())
	}

	// A bad state is reported before a missing code, as the route did.
	res, _ := e.as(u).CompleteLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{State: theirs, Denied: true}))
	if res.Msg.GetReason() != "bad_state" {
		t.Errorf("%v", res.Msg)
	}
	// A good state with no code, or with Discord's error, is the person saying no.
	for name, req := range map[string]*queryv1.DiscordServiceCompleteLinkRequest{
		"no code": {State: mine}, "denied": {State: mine, Code: "code-x", Denied: true},
	} {
		res, err := e.as(u).CompleteLink(t.Context(), connect.NewRequest(req))
		if err != nil || res.Msg.Ok || res.Msg.GetReason() != "cancelled" || res.Msg.Hackathon != nil {
			t.Errorf("%s: %v, %v", name, res, err)
		}
	}
	if len(e.world.Paths()) != 0 {
		t.Errorf("Discord was called: %v", e.world.Paths())
	}
}

func TestCompleteLinkSendsThePersonBackWithWhyItFailed(t *testing.T) {
	e := start(t)
	h := e.hackathon("fail", "open", soon)
	u := e.user("fail")
	e.judge(h, u)
	state := e.start(u, &queryv1.DiscordServiceStartLinkRequest{HackathonId: &h, Then: "portal"}).Msg.GetState()
	complete := func() *queryv1.DiscordServiceCompleteLinkResponse {
		res, err := e.as(u).CompleteLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{State: state, Code: "code-d-fail"}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	e.world.Set(func(w *discordtest.World) { w.TokenStatus = 429 })
	if m := complete(); m.Ok || m.GetReason() != "rate_limited" || m.GetRetryAfter() != 5 || m.GetHome() != "judge" || m.Hackathon.GetId() != h {
		t.Errorf("rate limited: %v", m)
	}
	e.world.Set(func(w *discordtest.World) { w.TokenStatus, w.MeStatus = 0, 403 })
	if m := complete(); m.GetReason() != "discord_denied" || m.RetryAfter != nil {
		t.Errorf("denied: %v", m)
	}
	// Discord not answering at all is the route's catch: no edition is known.
	e.world.Set(func(w *discordtest.World) { w.MeStatus, w.Down = 0, true })
	if m := complete(); m.Ok || m.GetReason() != "discord_error" || m.Hackathon != nil || m.Home != nil {
		t.Errorf("down: %v", m)
	}
}

func TestTheCallbackAllowsTenAttemptsAnHourToo(t *testing.T) {
	e := start(t)
	u := e.user("callback-limit")
	var last string
	for range 11 {
		res, err := e.as(u).CompleteLink(t.Context(), connect.NewRequest(&queryv1.DiscordServiceCompleteLinkRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		last = res.Msg.GetReason()
	}
	if last != "rate_limited" {
		t.Errorf("the 11th attempt: %q", last)
	}
}

// access.golden lists each method with its access level, whether it reads, its
// input kind and the cache keys it evicts, so a change to any of them is a diff
// someone reads.
func TestAccessGolden(t *testing.T) {
	var lines []string
	methods := queryv1.File_query_v1_discord_proto.Services().Get(0).Methods()
	for i := range methods.Len() {
		md := methods.Get(i)
		opts := md.Options().(*descriptorpb.MethodOptions)
		access, _ := proto.GetExtension(opts, queryv1.E_Access).(queryv1.Access)
		input, _ := proto.GetExtension(opts, queryv1.E_Input).(queryv1.Input)
		evicts, _ := proto.GetExtension(opts, queryv1.E_Evicts).([]string)
		mode := "write"
		if opts.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS {
			mode = "read"
		}
		lines = append(lines, strings.Join([]string{string(md.FullName()), access.String(), mode, input.String(), "evicts=" + strings.Join(evicts, ",")}, " "))
	}
	got := strings.Join(lines, "\n") + "\n"
	if *update {
		if err := os.WriteFile("testdata/access.golden", []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/access.golden")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("access changed; rerun with -update if it is meant to.\ngot:\n%swant:\n%s", got, want)
	}
}
