# Status page, metrics and latency

The public `/status` page shows uptime and latency recorded from real traffic. The Prometheus metrics endpoint, alert rules and Grafana dashboard are the deeper view for officers and developers. To run the monitoring stack, see `monitoring/README.md`.

## The `/status` page

`/status` shows whether the site is up, how fast it is, and 90 days of history. It renders on every request and makes one call, `StatusService.Summary` (`apps/api/internal/rpc/status`, reads in `apps/api/internal/status/summary.go`). Keep it `force-dynamic`: a build cannot reach the private Go service and would ship a Down page.

To keep a sleeping Neon database asleep, Go caches:

- the whole summary, failed or not, for 15 seconds,
- the finished days for 6 hours, so a late bucket can be missing from them for that long.

### Where the numbers come from

Every Go API call is timed by `metrics.Interceptor` and counted into an in-memory five-minute bucket (`apps/api/internal/status/recorder.go`). There is no background worker: the first call in a later bucket writes the finished one to `status_sample`, with a `select 1` result.

- A quiet period has no rows. The page shows no data, never down.
- The newest bucket appears about five minutes late. An instance that scales down loses its open bucket.
- Only API calls are counted, not pages served without one.
- A failed write is retried with the next flush, up to 12 buckets, and counted in `dsgt_status_sample_write_failures_total`.
- Rows older than 90 days are deleted on an instance's first flush, then daily.

### The external probe

Sampled numbers cannot show an outage nobody could reach. `.github/workflows/uptime.yml` probes from outside.

- Every 5 minutes (or `workflow_dispatch`) it runs `tooling/scripts/src/uptime-probe.ts`, which requests `https://datasciencegt.org/api/ping` up to 3 times with a 10 second timeout each.
- `/api/ping` returns `ok`, the version, the commit and the cache type. It must never touch the database. A probe that queried it would keep Neon awake, and billing, around the clock.
- The result goes to `uptime.json` on the `status-data` branch. Every run force-pushes a single new commit, so the branch does not grow.
- The same run records the latest `main` commit and its `App Hosting - Rollout` result.
- `/status` reads that file (`apps/web/app/status/uptime.ts`, revalidated every 300 seconds, 3 second timeout). If that fails, the outside sections are left out.

If the workflow cannot push, check the repository's Actions workflow permissions and that no branch rule blocks force pushes to `status-data`.

`uptime.json`, version 1:

| Field | Meaning |
| --- | --- |
| `updatedAt` | Epoch ms of the last run |
| `recent` | Probes from the last 24 hours (400 at most): `{ t, ok, ms, code }`. `code` 0 means no answer |
| `days` | Up to 90 UTC days of older probes: `{ day, probes, up, worstMs }` |
| `deploy` | `{ sha, committedAt, rollout }` for the newest `main` commit |

The probe changes the headline only here (`apps/web/lib/uptime.ts`):

- **Down**: the last 2 probes failed. This overrides the database view.
- **Stale**: the newest probe is over 30 minutes old. The page says so and claims nothing from it. Stale beats Down.

GitHub cron is best effort: runs can start 5 to 15 minutes late or be skipped, and schedules are disabled after 60 days without repository activity.

### Table

`status_sample` has one row per bucket per instance, keyed `(bucket_start, instance_id)`. No user, route or request detail is stored.

| Column | Meaning |
| --- | --- |
| `bucket_start` | Start of the five-minute bucket, UTC |
| `requests` | API calls |
| `errors` | Server errors only |
| `p50_ms`, `p95_ms`, `p99_ms` | From a sample of up to 500 durations. Old rows have `p99_ms` null |
| `db_ok`, `db_ms` | `select 1` when the bucket was written |

With under 100 calls in a bucket, p99 is the slowest call. Across instances the page shows the slowest instance.

### What counts as an error

Connect codes `unknown`, `internal`, `data_loss`, `unimplemented`, `unavailable` and `deadline_exceeded`. Client errors such as `unauthenticated`, `invalid_argument` and `resource_exhausted` do not count.

### Uptime rule

Instances are summed per bucket. A bucket is **up** when every instance's `db_ok` is true and `errors / requests` is under 5%. Uptime is up minutes divided by minutes with data.

The rule is written twice and both must change together:

- Go, per day: `apps/api/internal/status/summary.go` and `apps/api/db/queries/status.sql`.
- Web, 24 hour headline: `apps/web/lib/status.ts`.

### Current status

`deriveStatus` in `apps/web/lib/status.ts` uses the live check and the last 15 minutes:

- **Down**: the live `select 1` failed, Go could not be reached, or at least half the requests were server errors.
- **Degraded**: a bucket broke the uptime rule, or the live ping took over 1 second.
- **Operational**: anything else, including no recent traffic.

If the call to Go fails, the page still says the database did not answer, though the database may be fine. Check the server log for `Failed to load status`.

### What the page shows

- The headline and reason, 90 and 30 day uptime.
- A 90 day strip, one bar per UTC day (99% or better, 95 to 99%, under 95%, no data).
- 24 hour charts of p95 latency and of requests and errors. Times are Eastern.
- The outside check, when available: its own 90 day strip, 24 hour, 30 day and 90 day uptime, the last probe and the last deploy.

The loader (`apps/web/app/status/load.ts`) gives up on Go after 10 seconds, and Go gives each database read 3 seconds. Unlike other [public pages](../apps/web.md#public-routes), `/status` does not rethrow a failure: showing Down is its job. An open tab does not refresh itself, so that it cannot keep Neon awake. Reload for newer numbers.

## Metrics endpoint

`GET /api/metrics` on the site forwards to `GET /metrics` on the Go service (`apps/api/cmd/server/routes_metrics.go`). The Go service is private, so Prometheus scrapes the site.

| Environment | Auth |
| --- | --- |
| `METRICS_TOKEN` set on the Go service | `Authorization: Bearer <token>`. Otherwise **404** |
| No token, `AUTH_URL` starting `http://` (local) | Open |
| No token, anywhere else | **404** |

```mermaid
flowchart LR
  A["Any API call to Go"] --> B["metrics.Interceptor<br/>dsgt_rpc_duration_seconds"]
  B --> E["Prometheus registry<br/>in process memory"]
  F["Prometheus scrape every 30s<br/>GET /api/metrics with Bearer token<br/>forwarded to Go /metrics"] --> G["Refresher<br/>count queries, 60s cache"]
  G --> E
  E --> H["Prometheus text response"]
  H --> I["Rules: alerts and p99 recordings"]
  H --> J["Grafana dashboard DSGT Portal"]
```

## Two kinds of number

Production runs several instances that come and go. All metric names start with `dsgt_` (`apps/api/internal/metrics/`).

**Counted from the database, correct on any instance.** Refreshed at most once a minute per instance. A failure keeps the old values and increments `dsgt_metrics_refresh_failures_total`.

| Metric | Meaning |
| --- | --- |
| `dsgt_members_active`, `dsgt_members_lapsed` | Membership running, and ended |
| `dsgt_bootcamp_enrolled{term}` | Members enrolled in the current term |
| `dsgt_resumes_stored`, `dsgt_resume_bytes_stored` | Resume book size |
| `dsgt_hackathon_participants{edition,phase,status}` | Registrations per live edition |
| `dsgt_hackathon_projects`, `_checkins_today`, `_judging_projects`, `_votes`, `_judging_active` | Per edition that is `open`, `closed` or `in_progress`. Check-ins are hackathon badge scans since midnight Eastern. `_judging_projects` and `_votes` are projects in judging and their evaluations that hold a rating for every rating item, without deleted projects. `_judging_active` is 1 while judging is open and, where a schedule is saved, its first presentation has started |

**In process memory, a sample in production.** Each scrape hits one instance, and a scale-down loses its numbers. Read them as "at least this often".

| Metric | Meaning |
| --- | --- |
| `dsgt_rpc_duration_seconds{procedure,code}` | Histogram of every API call. `code` is the Connect code or `ok` |
| `dsgt_process_*`, `dsgt_go_*` | Process and Go runtime |

## Latency

`metrics.Interceptor` (`observe.go`) is the outermost interceptor, so rate-limited requests are counted too.

Buckets (seconds): 0.01, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 2.5, 5, 10. Percentiles are interpolated within a bucket, so an alert threshold needs a bucket edge on it. Between 5 and 10 seconds is an estimate, and nothing above 10 is reported. `latency_test.go` fails if an alerted threshold has no edge or a rule reads a missing recording.

## Alerts

Prometheus evaluates `monitoring/rules/`. There is no Alertmanager, so a firing alert notifies nobody. Look at Prometheus or the Grafana alert list, or add a receiver.

| Alert | Fires when |
| --- | --- |
| `PortalApiErrorRate` | Over 10% of calls end in any code but `ok` for 10 minutes. Client errors count here, unlike on `/status` |
| `PortalApiSlow` | p95 above 2s for 10 minutes |
| `PortalApiTailSlow` | p99 above 5s for 10 minutes. Sort `procedure:dsgt_rpc_duration_seconds:p99` to find the method |
| `HackathonJudgingIdle` | Judging open and past the first scheduled presentation, projects to judge and no score at all since judging began, for 30 minutes. Judges may be unable to submit |

## Admin analytics

`/admin/analytics` needs no Prometheus. It reads three `AdminService` methods, `AnalyticsOverview`, `HackathonLive` and `Growth`: see [Admin tools](./admin.md#adminservice).

## Adding a metric

1. A counter or histogram goes in `apps/api/internal/metrics/metrics.go` with `promauto.With(Registry)`. It is only a sample in production.
2. A number that must be right in production is a gauge set in `Refresher.run` (`gauges.go`) from a count query in `apps/api/db/queries/metrics.sql`. Keep the query read-only and cheap.
3. To alert on it, add a rule under `monitoring/rules/`. For latency, put a bucket edge on the threshold.
4. Edit `monitoring/grafana/dashboards/dsgt-portal.json`. Changes made in the Grafana UI are overwritten.

## Code and tests

| What | Where |
| --- | --- |
| Metrics | `apps/api/internal/metrics/`, `apps/api/cmd/server/routes_metrics.go`, `apps/web/app/(portal)/api/metrics/route.ts` |
| Status page | `apps/web/app/status/`, `apps/web/lib/status.ts`, `apps/web/lib/uptime.ts` |
| Status data | `apps/api/internal/status/`, `apps/api/internal/rpc/status/`, `apps/api/db/queries/status.sql` |
| External probe | `.github/workflows/uptime.yml`, `tooling/scripts/src/uptime-probe.ts`, `apps/web/app/api/ping/route.ts` |
| Stack and rules | `monitoring/` |
| Tests | Next to the code, plus `apps/web/lib/__tests__/` and `apps/web/app/status/__tests__/` |
