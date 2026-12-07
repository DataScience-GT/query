package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
)

// hackathonTablesSQL is the ClickHouse schema for the hackathon history, read
// from the repo, relative to sites/backend where queryctl runs.
const hackathonTablesSQL = "../../monitoring/clickhouse/init/02-hackathon.sql"

// clickhouse is where the history goes, by its HTTP interface.
type clickhouse struct{ url, user, password, db string }

// post sends one statement, or the rows of an insert as its body, and returns
// ClickHouse's refusal as the text of the error.
func (c clickhouse) post(ctx context.Context, query, contentType, body, what string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url+"/?query="+url.QueryEscape(query), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("X-ClickHouse-User", c.user)
	req.Header.Set("X-ClickHouse-Key", c.password)
	if contentType != "" {
		req.Header.Set("content-type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		text, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("ClickHouse rejected %s: %d %s", what, resp.StatusCode, text)
	}
	return nil
}

// ensureHackathonTables applies the hackathon schema. The container runs its
// init files only on an empty volume.
func (c clickhouse) ensureHackathonTables(ctx context.Context, file string) error {
	raw, err := os.ReadFile(file) //nolint:gosec // G304: the path is a constant, or a test's.
	if err != nil {
		return fmt.Errorf("read the hackathon schema (run queryctl from sites/backend): %w", err)
	}
	var kept []string
	for line := range strings.SplitSeq(string(raw), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			kept = append(kept, line)
		}
	}
	for statement := range strings.SplitSeq(strings.Join(kept, "\n"), ";") {
		if statement = strings.TrimSpace(statement); statement != "" {
			if err := c.post(ctx, statement, "", "", "schema setup"); err != nil {
				return err
			}
		}
	}
	return nil
}

// insert sends rows as JSONEachRow, and returns how many.
func (c clickhouse) insert(ctx context.Context, table string, rows []map[string]any) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	lines := make([]string, len(rows))
	for i, row := range rows {
		b, err := json.Marshal(row)
		if err != nil {
			return 0, err
		}
		lines[i] = string(b)
	}
	query := fmt.Sprintf("INSERT INTO %s.%s FORMAT JSONEachRow", c.db, table)
	if err := c.post(ctx, query, "text/plain", strings.Join(lines, "\n"), "the insert into "+table); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// stamp is a time as ClickHouse's DateTime64 reads it, `YYYY-MM-DD hh:mm:ss.mmm`
// in UTC. No time is the epoch.
func stamp(t *time.Time) string {
	if t == nil {
		return time.UnixMilli(0).UTC().Format("2006-01-02 15:04:05.000")
	}
	return t.UTC().Format("2006-01-02 15:04:05.000")
}

func stampOrNull(t *time.Time) any {
	if t == nil {
		return nil
	}
	return stamp(t)
}

func flag01(b bool) int {
	if b {
		return 1
	}
	return 0
}

// readMeta is the Stripe metadata of a payment as text pairs. Free-form: what is
// not a JSON object reads as empty, and a value that is not text matches nothing.
func readMeta(raw *string) map[string]string {
	meta := map[string]string{}
	if raw == nil {
		return meta
	}
	var parsed map[string]any
	if json.Unmarshal([]byte(*raw), &parsed) != nil {
		return meta
	}
	for k, v := range parsed {
		if s, ok := v.(string); ok {
			meta[k] = s
		}
	}
	return meta
}

// export is one ClickHouse table, the Postgres query that feeds it and how a
// row of that query becomes a row of the table.
type export struct {
	table, label, query string
	row                 func(pgx.CollectableRow) (map[string]any, error)
}

var exports = []export{
	{"payments", "payments", `SELECT id::text, created_at, updated_at, amount_total, currency, payment_status, metadata, linked_user_id, customer_email
		FROM stripe_payment`,
		func(r pgx.CollectableRow) (map[string]any, error) {
			var (
				id, status, email          string
				created, updated           time.Time
				amount                     *int32
				currency, metadata, linked *string
			)
			if err := r.Scan(&id, &created, &updated, &amount, &currency, &status, &metadata, &linked, &email); err != nil {
				return nil, err
			}
			meta := readMeta(metadata)
			plan := "annual" // rows written before the plan existed bought the only thing on offer
			if meta["plan"] == "semester" {
				plan = "semester"
			}
			row := map[string]any{
				"id": id, "created_at": stamp(&created), "updated_at": stamp(&updated), "amount_cents": 0, "currency": "usd",
				"payment_status": status, "plan": plan, "bootcamp": flag01(meta["bootcamp"] == "true"),
				"addon_only": flag01(meta["type"] == "bootcamp_addon"), "linked": flag01(linked != nil), "customer_email": email,
			}
			if amount != nil {
				row["amount_cents"] = *amount
			}
			if currency != nil {
				row["currency"] = *currency
			}
			return row, nil
		}},
	{"membership_events", "membership events", `SELECT id::text, member_id::text, action, start_date, end_date, created_at FROM membership_history`,
		func(r pgx.CollectableRow) (map[string]any, error) {
			var (
				id, memberID, action string
				start, created       time.Time
				end                  *time.Time
			)
			if err := r.Scan(&id, &memberID, &action, &start, &end, &created); err != nil {
				return nil, err
			}
			termDays := 0.0
			if end != nil {
				termDays = math.Floor(float64(end.Sub(start))/float64(24*time.Hour) + 0.5) // Math.round
			}
			return map[string]any{
				"id": id, "member_id": memberID, "action": action, "start_date": stamp(&start), "end_date": stamp(end),
				"created_at": stamp(&created), "term_days": int(termDays),
			}, nil
		}},
	{"hackathon_registrations", "registrations", `SELECT p.id::text, h.name, p.registration_status, p.registered_at, p.updated_at
		FROM hackathon_participant p JOIN hackathon h ON h.id = p.hackathon_id`,
		func(r pgx.CollectableRow) (map[string]any, error) {
			var (
				id, hackathon, status string
				registered, updated   time.Time
			)
			if err := r.Scan(&id, &hackathon, &status, &registered, &updated); err != nil {
				return nil, err
			}
			return map[string]any{"id": id, "hackathon": hackathon, "status": status, "registered_at": stamp(&registered), "updated_at": stamp(&updated)}, nil
		}},
	{"hackathon_projects", "projects", `SELECT p.id::text, h.name, p.status, p.submitted_at, p.updated_at
		FROM hackathon_project p JOIN hackathon h ON h.id = p.hackathon_id`,
		func(r pgx.CollectableRow) (map[string]any, error) {
			var (
				id, hackathon, status string
				submitted             *time.Time
				updated               time.Time
			)
			if err := r.Scan(&id, &hackathon, &status, &submitted, &updated); err != nil {
				return nil, err
			}
			return map[string]any{"id": id, "hackathon": hackathon, "status": status, "submitted_at": stampOrNull(submitted), "updated_at": stamp(&updated)}, nil
		}},
	{"hackathon_scans", "scans", `SELECT a.id::text, h.name, e.name, a.checked_in_at
		FROM hackathon_event_attendee a JOIN hackathon_event e ON e.id = a.event_id JOIN hackathon h ON h.id = e.hackathon_id`,
		func(r pgx.CollectableRow) (map[string]any, error) {
			var (
				id, hackathon, event string
				checkedIn            time.Time
			)
			if err := r.Scan(&id, &hackathon, &event, &checkedIn); err != nil {
				return nil, err
			}
			return map[string]any{"id": id, "hackathon": hackathon, "event_name": event, "checked_in_at": stamp(&checkedIn)}, nil
		}},
	{"hackathon_votes", "votes", `SELECT v.id::text, h.name, v.score, v.voted_at, v.updated_at
		FROM judge_vote v JOIN judging_project p ON p.id = v.project_id JOIN hackathon h ON h.id = p.hackathon_id`,
		func(r pgx.CollectableRow) (map[string]any, error) {
			var (
				id, hackathon  string
				score          int32
				voted, updated time.Time
			)
			if err := r.Scan(&id, &hackathon, &score, &voted, &updated); err != nil {
				return nil, err
			}
			return map[string]any{"id": id, "hackathon": hackathon, "score": score, "voted_at": stamp(&voted), "updated_at": stamp(&updated)}, nil
		}},
}

// exportClickhouse copies payment, membership and hackathon history from
// Postgres into ClickHouse. It only reads Postgres, so production is a fine
// source. The ClickHouse tables are ReplacingMergeTree keyed on the row id: a
// second run replaces rows rather than duplicating them. Hackathon rows are ids,
// edition names and statuses; names and emails stay in Postgres.
func exportClickhouse(ctx context.Context, pool *pgxpool.Pool, c clickhouse, hackathonSQL string, out io.Writer) error {
	if err := c.ensureHackathonTables(ctx, hackathonSQL); err != nil {
		return err
	}
	var counts []string
	total := 0
	for _, e := range exports {
		rows, err := pool.Query(ctx, e.query)
		if err != nil {
			return err
		}
		mapped, err := pgx.CollectRows(rows, e.row)
		if err != nil {
			return err
		}
		n, err := c.insert(ctx, e.table, mapped)
		if err != nil {
			return err
		}
		counts = append(counts, fmt.Sprintf("%d %s", len(mapped), e.label))
		total += n
	}
	counts[len(counts)-1] = "and " + counts[len(counts)-1]
	_, err := fmt.Fprintf(out, "Exported %s (%d rows).\n", strings.Join(counts, ", "), total)
	return err
}

// exportClickhouseCommand is `queryctl export-clickhouse`. DATABASE_URL is the
// Postgres to read; CLICKHOUSE_URL, CLICKHOUSE_USER, CLICKHOUSE_PASSWORD and
// CLICKHOUSE_DB say where to write, and default to the local compose service.
func exportClickhouseCommand(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 0 {
		return errors.New("usage: queryctl export-clickhouse")
	}
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is not set")
	}
	pool, err := db.Connect(ctx, dbURL, os.Getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	env := func(key, def string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return def
	}
	c := clickhouse{
		url: env("CLICKHOUSE_URL", "http://localhost:8123"), user: env("CLICKHOUSE_USER", "dsgt"),
		password: env("CLICKHOUSE_PASSWORD", "dsgt"), db: env("CLICKHOUSE_DB", "dsgt"),
	}
	return exportClickhouse(ctx, pool, c, hackathonTablesSQL, out)
}
