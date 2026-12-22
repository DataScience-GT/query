# Monitoring

Prometheus, Grafana and ClickHouse, behind a compose profile. Nothing here runs
unless you ask for it, and nothing here writes to Postgres.

```bash
docker compose --profile monitoring up -d
pnpm dev                      # the scrape target is next dev on the host
```

| What | Where | Login |
| --- | --- | --- |
| Grafana | http://localhost:3002 | admin / admin (anonymous viewing is on) |
| Prometheus | http://localhost:9090 | — |
| ClickHouse | http://localhost:8123 | dsgt / dsgt |
| Metrics endpoint | http://localhost:3001/api/metrics | — |

Grafana is on 3002 because mainweb's `next dev` binds 3001.

The "DSGT Portal" dashboard is provisioned from
`grafana/dashboards/dsgt-portal.json`. Edits made in the Grafana UI are
overwritten on the next scan — change the JSON.

## The 0.5 GB database

Neon is capped at 0.5 GB, so none of this stores anything there. Prometheus
keeps its series in the `promdata` volume (15-day retention), ClickHouse in
`chdata`. The only contact with Postgres is a handful of `count(*)` reads on
the metrics endpoint, behind a 60-second cache — at a 30-second scrape interval
that is at most one round of counts a minute.

If disk on your machine matters, `docker compose down -v` removes the volumes.

## Which numbers to believe in production

Production runs on Firebase App Hosting: instances autoscale and are discarded.
That splits the metrics in two.

**Trustworthy anywhere** — recomputed from the database on each scrape, so the
number of instances is irrelevant:

- `dsgt_members_active`, `dsgt_members_lapsed`
- `dsgt_bootcamp_enrolled{term}`
- `dsgt_hackathon_participants{edition,phase,status}`, `dsgt_hackathon_projects`,
  `dsgt_hackathon_checkins_today`, `dsgt_hackathon_judging_projects`,
  `dsgt_hackathon_votes`, `dsgt_hackathon_judging_active` — only editions that
  are `open`, `closed`, or `in_progress`. A completed edition disappears on
  the next refresh. Badge scans are hackathon QR rows since midnight Eastern,
  not club door check-ins.

**A sample, in production** — in-process counters and histograms. Each scrape
reads one arbitrary instance, and a scale-down throws its numbers away:

- `dsgt_rpc_duration_seconds`, and everything `dsgt_process_*` / `dsgt_go_*`

Locally, where one `next dev` process serves everything, they are exact. In
production read them as "this happened at least this often" — a non-zero error
count is still worth acting on, the exact total is not.

## Scraping production

The `mainweb-prod` job in `prometheus.yml` targets `datasciencegt.org` and is
always on. It needs two things before the target turns green:

1. A rollout that includes `METRICS_TOKEN` (wired in `apphosting.yaml`). Without
   it the route returns 404 in production — it fails closed rather than
   serving counts to anyone who asks.
2. The same value in `monitoring/secrets/metrics-token` (gitignored, no
   trailing newline):

   ```
   printf '%s' "$(gcloud secrets versions access latest --secret=METRICS_TOKEN --project=dsgt-website)" > monitoring/secrets/metrics-token
   ```

Then `docker compose --profile monitoring restart prometheus`. Until the file
exists the target shows as down on http://localhost:9090/targets and nothing
else is affected.

Your laptop has to be running for prod scrapes to land. If you want history that
survives closing it, point the same job at a hosted Prometheus (Grafana Cloud's
free tier takes remote-write) instead of this container.

## Alerts

`rules/app.yml` and `rules/hackathon.yml` are evaluated by Prometheus and show
at http://localhost:9090/alerts. There is **no Alertmanager in this stack**, so
nothing routes a firing alert anywhere on its own — you have to look, or add
one.

The alerts that matter:

- `PortalApiErrorRate` — more than one portal API call in ten is failing.
- `PortalApiSlow` and `PortalApiTailSlow` — p95 above 2s, or p99 above 5s.
- `HackathonJudgingIdle` — judging is on, tables are assigned, and no scores
  have landed for 30 minutes.

To route them into ClickUp, run Alertmanager with a webhook receiver and pipe
its payload to `node tooling/scripts/src/clickup-task.ts --stdin`. That step is not built
here.

## ClickHouse

For history you want to aggregate without paying for it in Neon. Schema in
`clickhouse/init/01-schema.sql`, applied on first boot of an empty volume.

```bash
export DATABASE_URL=postgresql://…   # queryctl reads the environment, not the root .env
cd apps/api && CLICKHOUSE_URL=http://localhost:8123 go run ./cmd/queryctl export-clickhouse
```

Reads Postgres, writes ClickHouse, and is safe against production `DATABASE_URL`
— it only SELECTs. The tables are `ReplacingMergeTree` keyed on row id, so
re-running replaces rather than duplicates once ClickHouse merges; the view
reads with `FINAL`, so its totals are right before that. Put it on a daily
cron if you want.

## ClickUp

`tooling/scripts/src/clickup-task.ts` files a task from the command line:

```bash
CLICKUP_TOKEN=pk_… CLICKUP_LIST_ID=901… \
  node tooling/scripts/src/clickup-task.ts "Bootcamp schedule still unset" "Room, time and Deepnote URL are null"
```

Deliberately a script and not a route on the site: an inbound endpoint that
creates tasks on an unauthenticated POST is a way for anyone who finds it to
fill the workspace with junk.
