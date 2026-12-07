// Package seed fills a local database with fake people, events and one
// hackathon, so every screen has something to show. It ports
// packages/db/scripts/seed-local.ts and seed-club-projects.ts.
//
// Every row has a fixed id or a natural key, so a second run finds its rows and
// writes nothing new. The one thing that moves with the clock is the status
// samples, which start from the current five-minute bucket as they always did.
package seed

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // the venue's clock must not depend on the host's zoneinfo

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
)

const (
	day        = 24 * time.Hour
	adminID    = "seed-admin"
	adminEmail = "admin@example.test"
	edition    = "Hacklytics Local"
)

// Per extra step of scale, this many hackers (in teams of four) and members.
const (
	stepHackers = 100
	stepMembers = 40
)

// Options says how much to seed.
type Options struct {
	// Scale is the number of steps, at least 1. Step 1 is the base seed, the
	// people and edition the TypeScript seed wrote. Each step after it adds
	// stepHackers hackers with their teams, projects and judging entries, and
	// stepMembers members with their history and check-ins.
	Scale int
	// Now is the clock, the zero value meaning time.Now.
	Now time.Time
}

// Account is a seeded sign-in and what it can do.
type Account struct{ Role, UserID string }

// Email is the address the account signs in with.
func (a Account) Email() string { return emailFor(a.UserID) }

// Accounts is one known sign-in for each role. The base seed writes the
// super admin, judge, member and hacker; the rest are added for the checks
// that need staff tiers and a banned address.
var Accounts = []Account{
	{"super admin", adminID},
	{"admin", "seed-staff"},
	{"bug tester", "seed-bug-tester"},
	{"volunteer", "seed-volunteer"},
	{"judge", "seed-judge"},
	{"member", "seed-member-cont"},
	{"hacker", "seed-hacker-1"},
	{"banned hacker", "seed-banned"},
}

type person struct {
	id, name   string
	member     string // "", "active" or "lapsed"
	memberType string
	bootcamp   bool
	adminRole  string // the admin table's role, "" for none
}

// people are the accounts that are not hackers. The first six and the judge are
// the base seed; the rest are the extra roles.
var people = []person{
	{id: adminID, name: "Ada Admin", member: "active", memberType: "continuous", adminRole: "super_admin"},
	{id: "seed-member-new", name: "Priya Raman", member: "active", memberType: "new", bootcamp: true},
	{id: "seed-member-cont", name: "Marcus Lee", member: "active", memberType: "continuous"},
	{id: "seed-member-lapsed", name: "Sofia Alvarez", member: "lapsed", memberType: "continuous"},
	{id: "seed-visitor-1", name: "Noah Kim"},
	{id: "seed-visitor-2", name: "Ava Chen"},
	{id: "seed-judge", name: "Dr. Elena Park"},
	{id: "seed-staff", name: "Sam Staff", adminRole: "admin"},
	{id: "seed-bug-tester", name: "Bailey Tester", adminRole: "bug_tester"},
	{id: "seed-volunteer", name: "Vic Volunteer", adminRole: "volunteer"},
	{id: "seed-banned", name: "Blair Banned"},
}

type hacker struct{ id, name, status string }

// squad is a team, the project it submitted and that project's judging entry.
// Its first hacker is the captain and submits.
type squad struct {
	team, project, blurb string
	tracks, prizes       []string // prizes are judging challenge labels
	hackers              []hacker
}

var (
	baseSquads = []squad{
		{
			team: "Gradient Descenders", project: "ClinicFlow", blurb: "Predicts clinic wait times.",
			tracks: []string{"Healthcare"}, prizes: []string{"Healthcare"},
			hackers: []hacker{
				{"seed-hacker-1", "Jordan Blake", "checked_in"},
				{"seed-hacker-2", "Riley Okafor", "checked_in"},
				{"seed-hacker-3", "Sam Whitaker", "approved"},
			},
		},
		{
			team: "Overfit Club", project: "PlayCaller", blurb: "Suggests play calls from tracking data.",
			tracks: []string{"Sports"}, prizes: []string{},
			hackers: []hacker{
				{"seed-hacker-4", "Taylor Nguyen", "approved"},
				{"seed-hacker-5", "Casey Moreno", "approved"},
			},
		},
	}
	// soloHackers have no team.
	soloHackers = []hacker{
		{"seed-hacker-6", "Devon Patel", "pending"},
		{"seed-hacker-7", "Quinn Hart", "waitlisted"},
		{"seed-hacker-8", "Rowan Ellis", "rejected"},
	}
)

var bootcampTitles = []string{"Python and Pandas", "Visualization", "Regression", "Classification"}

// id is a UUID that is the same on every run for the same parts.
func id(parts ...any) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "seed:%v", parts))
	b := sum[:16]
	b[6] = b[6]&0x0f | 0x50 // version 5, so a strict UUID parser takes it
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func emailFor(userID string) string {
	if userID == adminID {
		return adminEmail
	}
	return strings.TrimPrefix(userID, "seed-") + "@example.test"
}

// splitName is first and last name, "Seed" when there is no last one.
func splitName(name string) (first, last string) {
	first, last, _ = strings.Cut(name, " ")
	if last == "" {
		last = "Seed"
	}
	return first, last
}

// term is the bootcamp term a purchase made at now buys into, by Atlanta's
// calendar, as membership.ts currentTerm.
func term(now time.Time) (string, error) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return "", err
	}
	et := now.In(loc)
	if et.Month() <= time.May {
		return fmt.Sprintf("%d-spring", et.Year()), nil
	}
	return fmt.Sprintf("%d-fall", et.Year()), nil
}

// writer runs statements in order and keeps the first error, so the seed reads
// as the list of writes it is.
type writer struct {
	ctx context.Context
	tx  pgx.Tx
	err error
}

// exec runs a statement and reports the rows it wrote.
func (w *writer) exec(sql string, args ...any) int64 {
	if w.err != nil {
		return 0
	}
	tag, err := w.tx.Exec(w.ctx, sql, args...)
	if err != nil {
		w.err = fmt.Errorf("seed: %.40s: %w", sql, err)
		return 0
	}
	return tag.RowsAffected()
}

type seeder struct {
	*writer
	now  time.Time
	term string
}

// Run writes the seed in one transaction, so a failure leaves nothing behind.
func Run(ctx context.Context, pool *pgxpool.Pool, opts Options) error {
	if opts.Scale < 1 {
		return fmt.Errorf("seed: scale is %d, it must be at least 1", opts.Scale)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = jstime.Millis(now)
	t, err := term(now)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		s := seeder{&writer{ctx: ctx, tx: tx}, now, t}
		steps := opts.Scale - 1
		s.people(steps)
		s.events(steps)
		s.hackathon(steps)
		s.statusSamples()
		s.clubProjects()
		return s.err
	})
}

// everyone is every account the seed writes.
func everyone(steps int) []person {
	all := slices.Clone(people)
	add := func(hs ...hacker) {
		for _, h := range hs {
			all = append(all, person{id: h.id, name: h.name})
		}
	}
	add(soloHackers...)
	for _, sq := range baseSquads {
		add(sq.hackers...)
	}
	for step := 1; step <= steps; step++ {
		all = append(all, bulkMembers(step)...)
		for _, sq := range bulkSquads(step) {
			add(sq.hackers...)
		}
	}
	return all
}

func bulkMembers(step int) []person {
	members := make([]person, stepMembers)
	for k := range members {
		members[k] = person{
			id:   fmt.Sprintf("seed-s%d-member-%d", step, k+1),
			name: fmt.Sprintf("Member %d-%d", step, k+1), member: "active",
			memberType: [...]string{"new", "continuous"}[k%2],
		}
	}
	return members
}

// bulkSquads are the teams of four that one step of scale adds.
func bulkSquads(step int) []squad {
	statuses := [...]string{"checked_in", "approved", "approved", "approved", "pending", "waitlisted", "rejected", "approved", "checked_in", "approved"}
	squads := make([]squad, stepHackers/4)
	for t := range squads {
		hackers := make([]hacker, 4)
		for k := range hackers {
			n := t*4 + k + 1
			hackers[k] = hacker{fmt.Sprintf("seed-s%d-hacker-%d", step, n), fmt.Sprintf("Hacker %d-%d", step, n), statuses[n%len(statuses)]}
		}
		squads[t] = squad{
			team: fmt.Sprintf("Team %d-%d", step, t+1), project: fmt.Sprintf("Project %d-%d", step, t+1),
			blurb: "A project for the load seed.", tracks: []string{"Finance"}, prizes: []string{}, hackers: hackers,
		}
	}
	return squads
}

// nullable is a pointer to v, or nil when v is its zero value, for a column
// that holds NULL where the data has nothing.
func nullable[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// people writes every account, its staff tier, membership and history, and the
// ban on the banned account.
func (s seeder) people(steps int) {
	all := everyone(steps)
	for _, p := range all {
		s.exec(`INSERT INTO "user" (id, name, email, "emailVerified") VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
			p.id, p.name, emailFor(p.id), s.now)
	}
	s.exec(`INSERT INTO hackathon_ban (id, email, reason, banned_by) VALUES ($1, $2, 'Seed account for the ban checks', $3) ON CONFLICT DO NOTHING`,
		id("ban"), emailFor("seed-banned"), adminID)

	for _, p := range all {
		if p.adminRole != "" {
			s.exec(`INSERT INTO admin (user_id, role) VALUES ($1, $2) ON CONFLICT DO NOTHING`, p.id, p.adminRole)
		}
		if p.member == "" {
			continue
		}
		lapsed := p.member == "lapsed"
		first, last := splitName(p.name)
		start := s.now.Add(-60 * day)
		if lapsed {
			start = s.now.Add(-400 * day)
		}
		end := start.Add(365 * day)
		var bootcampTerm *string
		if p.bootcamp {
			bootcampTerm = &s.term
		}
		memberID := id("member", p.id)
		written := s.exec(`INSERT INTO member (id, user_id, member_type, first_name, last_name, school, major, graduation_year,
				is_active, bootcamp_member, bootcamp_term, membership_start_date, membership_end_date, skills, interests)
			VALUES ($1, $2, $3, $4, $5, 'Georgia Tech', 'Computer Science', 2027, $6, $7, $8, $9, $10, $11, $12)
			ON CONFLICT DO NOTHING`,
			memberID, p.id, p.memberType, first, last, !lapsed, p.bootcamp, bootcampTerm, start, end,
			[]string{"Python", "SQL"}, []string{"Machine Learning"})
		if written == 0 {
			continue // a member from an earlier run, or from the TypeScript seed, has its history
		}
		action := "joined"
		if lapsed {
			action = "expired"
		}
		s.exec(`INSERT INTO membership_history (id, member_id, action, start_date, end_date) VALUES ($1, $2, $3, $4, $5)`,
			id("history", p.id), memberID, action, start, end)
	}
}

// events writes the club events, the bootcamp sessions and workshops, and
// the attendance of the past general meeting and of bootcamp week 1.
func (s seeder) events(steps int) {
	for _, e := range []struct {
		qr, title, location string
		days                int
	}{
		{"seed-general-meeting", "General Body Meeting", "Klaus 1456", -10},
		{"seed-social", "Spring Social", "Tech Green", 3},
		{"seed-speaker", "Speaker Night: Data in Sports", "Scheller 100", 14},
	} {
		s.exec(`INSERT INTO event (title, description, location, event_date, qr_code, created_by_id)
			VALUES ($1, 'Fake event for local testing.', $2, $3, $4, $5) ON CONFLICT DO NOTHING`,
			e.title, e.location, s.now.Add(time.Duration(e.days)*day), e.qr, adminID)
	}
	for week := 1; week <= 4; week++ {
		// Week 3 is this week, so there is a past, a current and a future session.
		s.exec(`INSERT INTO event (title, description, location, event_date, qr_code, bootcamp_week, bootcamp_term, bootcamp_only, created_by_id)
			VALUES ($1, 'Fake bootcamp session for local testing.', 'Klaus 2443', $2, $3, $4, $5, true, $6) ON CONFLICT DO NOTHING`,
			fmt.Sprintf("Bootcamp Week %d", week), s.now.Add(time.Duration(week-3)*7*day), s.bootcampQR(week), week, s.term, adminID)
	}
	for week := 1; week <= 4; week++ {
		s.exec(`INSERT INTO bootcamp_workshop (term, week, title, is_published) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
			s.term, week, bootcampTitles[week-1], week <= 3)
	}

	attendees := []string{adminID, "seed-member-new", "seed-member-cont"}
	for step := 1; step <= steps; step++ {
		for _, m := range bulkMembers(step) {
			attendees = append(attendees, m.id)
		}
	}
	for _, qr := range []string{"seed-general-meeting", s.bootcampQR(1)} {
		s.exec(`INSERT INTO event_check_in (event_id, user_id, member_id)
			SELECT e.id, m.user_id, m.id FROM event e JOIN member m ON m.user_id = ANY($2) WHERE e.qr_code = $1
			ON CONFLICT DO NOTHING`, qr, attendees)
	}
}

func (s seeder) bootcampQR(week int) string { return fmt.Sprintf("seed-bootcamp-%s-w%d", s.term, week) }

// statusSamples is twelve hours of five-minute samples for the /status page.
func (s seeder) statusSamples() {
	bucket := s.now.Truncate(5 * time.Minute)
	for i := range 144 {
		errors := 0
		if i%37 == 0 {
			errors = 1
		}
		s.exec(`INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p50_ms, p95_ms, p99_ms)
			VALUES ($1, 'local-seed', $2, $3, $4, $5, $6) ON CONFLICT DO NOTHING`,
			bucket.Add(-time.Duration(i)*5*time.Minute), 40+(i*7)%60, errors, 60+(i*3)%40, 220+(i*11)%180, 400+(i*17)%500)
	}
	s.exec(`INSERT INTO system_settings (id) VALUES ('default') ON CONFLICT DO NOTHING`)
}
