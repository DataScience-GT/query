# Monitoring

Prometheus, Grafana and ClickHouse, under a compose profile. They run only when you start them, and nothing here writes to Postgres.

```bash
docker compose -f docker/compose.yml --profile monitoring up -d
pnpm dev                      # Prometheus scrapes the local site on port 3001
```

| What | Where | Login |
| --- | --- | --- |
| Grafana | http://localhost:3002 | admin / admin (anonymous viewing is on) |
| Prometheus | http://localhost:9090 | none |
| ClickHouse | http://localhost:8123 | dsgt / dsgt |
| Metrics endpoint | http://localhost:3001/api/metrics | none |

Leave `METRICS_TOKEN` unset locally: the local scrape sends no token.

The "DSGT Portal" dashboard comes from `grafana/dashboards/dsgt-portal.json`. Edit that file; changes in the Grafana UI are not kept.

## Storage

Prometheus keeps 15 days in the `promdata` volume, ClickHouse uses `chdata`, and nothing is stored in the production database. The metrics endpoint runs a few counts, cached for 60 seconds.

To delete the volumes:

```bash
docker compose -f docker/compose.yml --profile monitoring down -v
```

## Which numbers to believe in production

Metrics come from the Go service, which runs 0 to 10 instances. Each scrape reads one of them.

**Correct from any instance.** These are recounted from the database:

- `dsgt_members_active`, `dsgt_members_lapsed`
- `dsgt_bootcamp_enrolled{term}`
- `dsgt_resumes_stored`, `dsgt_resume_bytes_stored`
- `dsgt_hackathon_participants{edition,phase,status}`, `dsgt_hackathon_projects`, `dsgt_hackathon_checkins_today`
- `dsgt_hackathon_judging_projects`, `dsgt_hackathon_votes`, `dsgt_hackathon_judging_active`

The hackathon numbers cover only `open`, `closed` and `in_progress` editions, so a completed one disappears. Check-ins are hackathon badge scans since midnight Eastern, not club door check-ins.

`dsgt_hackathon_judging_projects` counts the projects in judging, `dsgt_hackathon_votes` their evaluations that hold a rating for every rating item (the ones placings count, written responses or not), both without deleted projects. `dsgt_hackathon_judging_active` is 1 while judging is open and, where a schedule is saved, its first presentation has started. Challenges judged without a schedule can be scored before that.

**One instance only, lost on scale-down:** `dsgt_rpc_duration_seconds`, `dsgt_go_*`, `dsgt_process_*` and the `*_failures_total` counters. In production read them as "at least this often".

## Scraping production

The `mainweb-prod` job in `prometheus.yml` targets `datasciencegt.org`. It needs the token in `monitoring/secrets/metrics-token` (gitignored, no trailing newline):

```bash
printf '%s' "$(gcloud secrets versions access latest --secret=METRICS_TOKEN --project=dsgt-website)" > monitoring/secrets/metrics-token
docker compose -f docker/compose.yml --profile monitoring restart prometheus
```

Without the file the target shows as down on http://localhost:9090/targets. A 404 means the token does not match.

Prometheus scrapes only while your machine is running. For history, send the same job to a hosted Prometheus.

## Alerts

Prometheus evaluates `rules/app.yml` and `rules/hackathon.yml` and shows them at http://localhost:9090/alerts. There is no Alertmanager, so nothing notifies anyone.

- `PortalApiErrorRate`: more than 10% of API calls fail for 10 minutes.
- `PortalApiSlow`, `PortalApiTailSlow`: p95 above 2 s, or p99 above 5 s.
- `HackathonJudgingIdle`: `dsgt_hackathon_judging_active` is 1, there are projects to judge and `dsgt_hackathon_votes` is 0, for 30 minutes. It means no score at all since judging began, not none in the last 30 minutes. A test score silences it, so reopen test evaluations before judging starts, which deletes them.

Sending alerts to ClickUp is not built. It would take Alertmanager with a webhook receiver that pipes its payload to `node tooling/scripts/src/clickup-task.ts --stdin`.

## ClickHouse

History you can aggregate without loading Neon. The schema in `clickhouse/init/` is applied on the first boot of an empty volume.

```bash
export DATABASE_URL=postgresql://…   # queryctl does not read the root .env
cd apps/api && CLICKHOUSE_URL=http://localhost:8123 go run ./cmd/queryctl export-clickhouse
```

It only reads Postgres, so it is safe with the production `DATABASE_URL`. Running it again replaces rows once ClickHouse merges; the view reads with `FINAL`, so its totals are right before then.

## ClickUp

```bash
CLICKUP_TOKEN=pk_… CLICKUP_LIST_ID=901… \
  node tooling/scripts/src/clickup-task.ts "Bootcamp schedule still unset" "Room, time and Deepnote URL are null"
```

Keep this a script. A public route that creates tasks would let anyone fill the workspace with junk.
