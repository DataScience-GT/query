package discord_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	"github.com/DataScience-GT/query/sites/backend/internal/discord/discordtest"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const tokenSecret = "tttttttttttttttttttttttttttttttttttttttt"

var config = discord.Config{ClientID: "client-1", ClientSecret: "secret-1", InviteURL: "https://discord.gg/test"}

// kit seeds one test's database.
type kit struct {
	t    *testing.T
	pool *pgxpool.Pool
	q    *dbq.Queries
	w    *discordtest.World
}

func newKit(t *testing.T) *kit {
	t.Helper()
	pool, _ := testdb.New(t)
	return &kit{t: t, pool: pool, q: dbq.New(pool), w: discordtest.New(t)}
}

// discord is a Discord on this kit's database and fake server.
func (k *kit) discord(mod ...func(*discord.Options)) *discord.Discord {
	o := discord.Options{Config: &config, Secret: tokenSecret, API: k.w.URL(), Origin: "https://datasciencegt.org"}
	for _, m := range mod {
		m(&o)
	}
	return discord.New(k.pool, o)
}

func (k *kit) exec(sql string, args ...any) {
	k.t.Helper()
	if _, err := k.pool.Exec(context.Background(), sql, args...); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
}

func queryOne[T any](k *kit, sql string, args ...any) T {
	k.t.Helper()
	var v T
	if err := k.pool.QueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		k.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

func (k *kit) user(tag string) string {
	k.t.Helper()
	id := "dl-" + tag
	k.exec(`INSERT INTO "user" (id, email, name) VALUES ($1, $2, $3)`, id, id+"@example.test", "User "+tag)
	return id
}

type hackathonOpts struct {
	status     string
	start, end time.Time
}

func (k *kit) hackathon(tag string, opts ...func(*hackathonOpts)) string {
	k.t.Helper()
	o := hackathonOpts{status: "open", start: time.Date(2027, 2, 26, 14, 0, 0, 0, time.UTC), end: time.Date(2027, 2, 28, 17, 0, 0, 0, time.UTC)}
	for _, f := range opts {
		f(&o)
	}
	return queryOne[string](k, `INSERT INTO hackathon (name, start_date, end_date, status) VALUES ($1, $2, $3, $4) RETURNING id`, "DL "+tag, o.start, o.end, o.status)
}

func status(s string) func(*hackathonOpts) { return func(o *hackathonOpts) { o.status = s } }

func starting(year int, s string) func(*hackathonOpts) {
	return func(o *hackathonOpts) {
		o.start = time.Date(year, 2, 1, 0, 0, 0, 0, time.UTC)
		o.end = o.start.Add(48 * time.Hour)
		if s != "" {
			o.status = s
		}
	}
}

// participant registers a user at an edition, approved and fasting by default.
func (k *kit) participant(hackathon, user string, set ...string) string {
	k.t.Helper()
	status := "approved"
	if len(set) > 0 {
		status = set[0]
	}
	return queryOne[string](k, `INSERT INTO hackathon_participant (hackathon_id, user_id, registration_status, ramadan_fasting) VALUES ($1, $2, $3, 'Yes') RETURNING id`, hackathon, user, status)
}

func (k *kit) setStatus(participant, status string) {
	k.t.Helper()
	k.exec(`UPDATE hackathon_participant SET registration_status = $2 WHERE id = $1`, participant, status)
}

func (k *kit) judge(hackathon, user string, active bool) string {
	k.t.Helper()
	return queryOne[string](k, `INSERT INTO judge (user_id, hackathon_id, name, email, is_active) VALUES ($1, $2, 'Judge', $3, $4) RETURNING id`, user, hackathon, user+"@example.test", active)
}

func (k *kit) setJudge(judge string, active bool) {
	k.t.Helper()
	k.exec(`UPDATE judge SET is_active = $2 WHERE id = $1`, judge, active)
}

func (k *kit) volunteerStaff(user string) string {
	k.t.Helper()
	return queryOne[string](k, `INSERT INTO admin (user_id, role) VALUES ($1, 'volunteer') RETURNING id`, user)
}

func (k *kit) admin(user, role string) {
	k.t.Helper()
	k.exec(`INSERT INTO admin (user_id, role) VALUES ($1, $2)`, user, role)
}

func (k *kit) application(hackathon, user, status string) {
	k.t.Helper()
	k.exec(`INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ($1, $2, $3, 'in_person', '{}')`, user, hackathon, status)
}

func (k *kit) ban(email string) {
	k.t.Helper()
	k.exec(`INSERT INTO hackathon_ban (email, reason) VALUES ($1, 'test')`, email)
}

func (k *kit) link(user string) (dbq.DiscordLink, bool) {
	k.t.Helper()
	l, err := k.q.DiscordLinkOfUser(context.Background(), user)
	return l, err == nil
}

func (k *kit) mustLink(user string) dbq.DiscordLink {
	k.t.Helper()
	l, ok := k.link(user)
	if !ok {
		k.t.Fatalf("%s has no link", user)
	}
	return l
}

func (k *kit) expireToken(user string) {
	k.t.Helper()
	k.exec(`UPDATE discord_link SET token_expires_at = now() - interval '1 minute' WHERE user_id = $1`, user)
}

func (k *kit) participantRow(id string) dbq.DiscordParticipantRow {
	k.t.Helper()
	var r dbq.DiscordParticipantRow
	err := k.pool.QueryRow(context.Background(), `SELECT id, registration_status, food_group, ramadan_fasting, ramadan_role_opt_in, discord_user_id, discord_username, discord_linked_at FROM hackathon_participant WHERE id = $1`, id).
		Scan(&r.ID, &r.RegistrationStatus, &r.FoodGroup, &r.RamadanFasting, &r.RamadanRoleOptIn, &r.DiscordUserID, &r.DiscordUsername, &r.DiscordLinkedAt)
	if err != nil {
		k.t.Fatal(err)
	}
	return r
}

// state is a state for the user at the edition, as the connect route would have
// signed it.
func (k *kit) state(d *discord.Discord, user, hackathon string, ramadan *int, then string) string {
	k.t.Helper()
	token, err := discord.SignState(discord.State{U: user, H: hackathon, R: ramadan, T: then}, tokenSecret, time.Now())
	if err != nil {
		k.t.Fatal(err)
	}
	return token
}

// linkAs completes a link for the user as the Discord account, with a state the
// way the connect route made it.
func (k *kit) linkAs(d *discord.Discord, user, hackathon, account string, ramadan *int) (discord.LinkResult, error) {
	k.t.Helper()
	return d.Complete(context.Background(), user, k.state(d, user, hackathon, ramadan, "portal"), "code-"+account, false)
}

func (k *kit) mustLinkAs(d *discord.Discord, user, hackathon, account string) discord.LinkResult {
	k.t.Helper()
	res, err := k.linkAs(d, user, hackathon, account, nil)
	if err != nil {
		k.t.Fatal(err)
	}
	return res
}

func ptr[T any](v T) *T { return &v }

type linkOpts struct {
	// secret seals the tokens; empty is the test secret.
	secret  string
	expired bool
	sig     *string
	// attempted is when a sync last tried, or never.
	attempted *time.Time
}

// insertLink stores a link and tokens as if linked a while ago.
func (k *kit) insertLink(user, account string, o linkOpts) {
	k.t.Helper()
	access, refresh := k.w.Issue(account)
	secret := o.secret
	if secret == "" {
		secret = tokenSecret
	}
	sealedAccess, err := discord.SealToken(access, secret, user)
	if err != nil {
		k.t.Fatal(err)
	}
	sealedRefresh, _ := discord.SealToken(refresh, secret, user)
	expires := time.Now().Add(24 * time.Hour)
	if o.expired {
		expires = time.Now().Add(-time.Minute)
	}
	k.exec(`INSERT INTO discord_link (user_id, discord_user_id, discord_username, access_token_enc, refresh_token_enc, token_expires_at, roles_sig, sync_attempted_at) VALUES ($1, $2, $2, $3, $4, $5, $6, $7)`,
		user, account, sealedAccess, sealedRefresh, expires, o.sig, o.attempted)
}

func (k *kit) rolesSig(user string) *string { return k.mustLink(user).RolesSig }

func (k *kit) mark(users ...string) {
	k.t.Helper()
	if err := discord.MarkRolesPending(context.Background(), k.pool, users); err != nil {
		k.t.Fatal(err)
	}
}
