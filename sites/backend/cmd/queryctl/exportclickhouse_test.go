// ports: none, new in the Go backend (packages/db/scripts/export-clickhouse.mts had no TS test)
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/seed"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

const repoHackathonSQL = "../../../../monitoring/clickhouse/init/02-hackathon.sql"

// post is one request that the fake ClickHouse received.
type post struct {
	query, user, password, contentType, body string
}

// fakeClickHouse records every request, and answers 500 "boom" to an insert into
// failTable.
func fakeClickHouse(t *testing.T, failTable string) (clickhouse, func() []post) {
	t.Helper()
	var mu sync.Mutex
	var got []post
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, post{r.URL.Query().Get("query"), r.Header.Get("X-ClickHouse-User"), r.Header.Get("X-ClickHouse-Key"), r.Header.Get("content-type"), string(body)})
		mu.Unlock()
		if failTable != "" && strings.Contains(r.URL.Query().Get("query"), "INSERT INTO dsgt."+failTable+" ") {
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	return clickhouse{url: srv.URL, user: "reader", password: "pw", db: "dsgt"}, func() []post {
		mu.Lock()
		defer mu.Unlock()
		return append([]post(nil), got...)
	}
}

// insertsOf are the posts that carry rows, by table.
func insertsOf(posts []post) (tables []string, byTable map[string][]map[string]any) {
	byTable = map[string][]map[string]any{}
	for _, p := range posts {
		table, ok := strings.CutPrefix(strings.TrimSuffix(p.query, " FORMAT JSONEachRow"), "INSERT INTO dsgt.")
		if !ok {
			continue
		}
		tables = append(tables, table)
		for line := range strings.SplitSeq(p.body, "\n") {
			var row map[string]any
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				panic(err)
			}
			byTable[table] = append(byTable[table], row)
		}
	}
	return tables, byTable
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestExportClickhouseCopiesEveryTable(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	if err := seed.Run(t.Context(), pool, seed.Options{Scale: 1, Now: time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	// Metadata is free-form: a plan, a bootcamp flag and an add-on; values that are not
	// text; text that is not JSON; and none, with the optional columns empty.
	exec(t, pool, `INSERT INTO stripe_payment (stripe_session_id, customer_email, amount_total, currency, payment_status, linked_user_id, metadata, created_at, updated_at) VALUES
		('cs_semester', 'a@example.test', 2500, 'eur', 'paid', 'seed-member-cont', '{"plan":"semester","bootcamp":"true","type":"bootcamp_addon"}', '2026-01-02T03:04:05.678Z', '2026-01-03T03:04:05.000Z'),
		('cs_typed', 'b@example.test', 4000, 'usd', 'paid', NULL, '{"plan":3,"bootcamp":true}', '2026-02-02T00:00:00Z', '2026-02-02T00:00:00Z'),
		('cs_text', 'c@example.test', 1, 'usd', 'paid', NULL, 'not json', '2026-02-02T00:00:00Z', '2026-02-02T00:00:00Z'),
		('cs_bare', 'd@example.test', NULL, NULL, 'unpaid', NULL, NULL, '2026-02-02T00:00:00Z', '2026-02-02T00:00:00Z')`)
	exec(t, pool, `INSERT INTO hackathon_event (hackathon_id, name, type, location, start_time, end_time)
		SELECT id, 'Opening', 'ceremony', 'Klaus', now(), now() FROM hackathon`)
	exec(t, pool, `INSERT INTO hackathon_event_attendee (event_id, participant_id, checked_in_at)
		SELECT e.id, p.id, '2026-03-04T05:06:07.089Z' FROM hackathon_event e, hackathon_participant p WHERE p.user_id = 'seed-hacker-1'`)
	exec(t, pool, `INSERT INTO judging_project (hackathon_id, name, table_number) SELECT id, 'ClinicFlow', 7 FROM hackathon`)
	exec(t, pool, `INSERT INTO judge_vote (judge_id, project_id, score, voted_at, updated_at)
		SELECT j.id, p.id, 9, '2026-03-04T05:06:07Z', '2026-03-04T05:06:08Z' FROM judge j, judging_project p`)

	ch, received := fakeClickHouse(t, "")
	var out bytes.Buffer
	if err := exportClickhouse(t.Context(), pool, ch, repoHackathonSQL, &out); err != nil {
		t.Fatal(err)
	}
	if want := "Exported 4 payments, 4 membership events, 8 registrations, 2 projects, 1 scans, and 1 votes (20 rows).\n"; out.String() != want {
		t.Errorf("output %q, want %q", out.String(), want)
	}

	posts := received()
	// The schema goes first: every statement of the file, comments left out.
	var schema []string
	for _, p := range posts {
		if !strings.HasPrefix(p.query, "INSERT ") {
			schema = append(schema, p.query)
		}
		if p.user != "reader" || p.password != "pw" {
			t.Errorf("a request carried user %q and key %q", p.user, p.password)
		}
	}
	if len(schema) != 6 || !strings.HasPrefix(schema[0], "CREATE DATABASE IF NOT EXISTS dsgt") || !strings.HasPrefix(schema[5], "CREATE VIEW") || strings.Contains(strings.Join(schema, ""), "--") {
		t.Errorf("schema statements: %q", schema)
	}
	if posts[0].query != schema[0] || posts[0].contentType != "" {
		t.Errorf("the first request is %+v, want the schema's first statement", posts[0])
	}

	tables, rows := insertsOf(posts)
	if want := []string{"payments", "membership_events", "hackathon_registrations", "hackathon_projects", "hackathon_scans", "hackathon_votes"}; strings.Join(tables, " ") != strings.Join(want, " ") {
		t.Errorf("inserted into %v, want %v in that order", tables, want)
	}
	for _, p := range posts {
		if strings.HasPrefix(p.query, "INSERT ") && p.contentType != "text/plain" {
			t.Errorf("an insert has content type %q", p.contentType)
		}
	}

	payments := map[string]map[string]any{} // by customer
	for _, row := range rows["payments"] {
		payments[row["customer_email"].(string)] = row
	}
	for email, want := range map[string]map[string]any{
		"a@example.test": {"amount_cents": 2500.0, "currency": "eur", "payment_status": "paid", "plan": "semester", "bootcamp": 1.0, "addon_only": 1.0, "linked": 1.0, "created_at": "2026-01-02 03:04:05.678", "updated_at": "2026-01-03 03:04:05.000"},
		"b@example.test": {"amount_cents": 4000.0, "currency": "usd", "plan": "annual", "bootcamp": 0.0, "addon_only": 0.0, "linked": 0.0},
		"c@example.test": {"amount_cents": 1.0, "plan": "annual", "bootcamp": 0.0, "addon_only": 0.0},
		"d@example.test": {"amount_cents": 0.0, "currency": "usd", "payment_status": "unpaid", "plan": "annual", "bootcamp": 0.0, "addon_only": 0.0, "linked": 0.0},
	} {
		for key, v := range want {
			if payments[email][key] != v {
				t.Errorf("payment of %s: %s = %v, want %v", email, key, payments[email][key], v)
			}
		}
	}

	var joined, expired int
	for _, row := range rows["membership_events"] {
		if row["term_days"] != 365.0 {
			t.Errorf("membership event %v has term_days %v, want 365", row["id"], row["term_days"])
		}
		switch row["action"] {
		case "joined":
			joined++
		case "expired":
			expired++
		}
	}
	if joined != 3 || expired != 1 {
		t.Errorf("membership events: %d joined, %d expired; want 3 and 1", joined, expired)
	}

	if scan := rows["hackathon_scans"][0]; scan["event_name"] != "Opening" || scan["hackathon"] != "Hacklytics Local" || scan["checked_in_at"] != "2026-03-04 05:06:07.089" {
		t.Errorf("scan row: %v", scan)
	}
	if vote := rows["hackathon_votes"][0]; vote["score"] != 9.0 || vote["voted_at"] != "2026-03-04 05:06:07.000" || vote["updated_at"] != "2026-03-04 05:06:08.000" {
		t.Errorf("vote row: %v", vote)
	}
	statuses := map[string]int{}
	for _, row := range rows["hackathon_registrations"] {
		statuses[row["status"].(string)]++
		if row["hackathon"] != "Hacklytics Local" || row["registered_at"] == nil {
			t.Errorf("registration row: %v", row)
		}
	}
	if statuses["checked_in"] != 2 || statuses["approved"] != 3 || statuses["pending"] != 1 || statuses["waitlisted"] != 1 || statuses["rejected"] != 1 {
		t.Errorf("registration statuses: %v", statuses)
	}
	for _, row := range rows["hackathon_projects"] {
		if row["status"] != "submitted" || row["submitted_at"] == nil {
			t.Errorf("project row: %v", row)
		}
	}
}

// An empty table sends nothing, and a database without history still gets its schema.
func TestExportClickhouseSendsNoInsertForAnEmptyTable(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	ch, received := fakeClickHouse(t, "")
	var out bytes.Buffer
	if err := exportClickhouse(t.Context(), pool, ch, repoHackathonSQL, &out); err != nil {
		t.Fatal(err)
	}
	if want := "Exported 0 payments, 0 membership events, 0 registrations, 0 projects, 0 scans, and 0 votes (0 rows).\n"; out.String() != want {
		t.Errorf("output %q, want %q", out.String(), want)
	}
	if tables, _ := insertsOf(received()); len(tables) != 0 || len(received()) != 6 {
		t.Errorf("inserts %v among %d requests, want only the 6 schema statements", tables, len(received()))
	}
}

func TestExportClickhouseNamesWhatClickHouseRefused(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	exec(t, pool, `INSERT INTO stripe_payment (stripe_session_id, customer_email, payment_status) VALUES ('cs_1', 'a@example.test', 'paid')`)
	ch, _ := fakeClickHouse(t, "payments")
	if err := exportClickhouse(t.Context(), pool, ch, repoHackathonSQL, &bytes.Buffer{}); err == nil || err.Error() != "ClickHouse rejected the insert into payments: 500 boom\n" {
		t.Errorf("error %q, want the table, status and ClickHouse's text", err)
	}
	if err := exportClickhouse(t.Context(), pool, ch, "no-such-file.sql", &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "no-such-file.sql") {
		t.Errorf("error %v, want the missing schema file named", err)
	}
}

func TestExportClickhouseUsage(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if err := run(t.Context(), []string{"export-clickhouse", "extra"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage: queryctl export-clickhouse") {
		t.Errorf("export-clickhouse with an argument = %v, want its usage", err)
	}
	if err := run(t.Context(), []string{"export-clickhouse"}, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "DATABASE_URL is not set") {
		t.Errorf("export-clickhouse with no DATABASE_URL = %v, want it named", err)
	}
}
