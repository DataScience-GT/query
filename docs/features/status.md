# Status page, metrics and latency

Two things share the word status. The public `/status` page shows uptime and latency recorded from real traffic, for anyone. The Prometheus metrics endpoint, the alert rules and the Grafana dashboard are the deeper view officers and developers use to see whether dues are being granted and whether the API is slow. This page covers both.

Running the monitoring stack locally and scraping production is in the repo's `monitoring/README.md`. Payment-specific counters are explained in [Payments](./payments.md).

## The `/status` page

`/status` shows whether the site is up, how fast it is, and 90 days of uptime history. The traffic numbers are read from Postgres by the Go service; an external probe adds an outside view (see [The external probe](#the-external-probe)). The page renders on every request (`export const dynamic = "force-dynamic"`), not from a saved copy: a prerender at build cannot reach the private Go service and would ship a Down page. Each render makes one call, `StatusService.Summary` (`packages/contract/proto/query/v1/status.proto`, handler `apps/api/internal/rpc/status`, reads in `apps/api/internal/status/summary.go`). Go runs the live `select 1`, reads the last 24 hours, and folds today's bar from those rows. The 90 days of finished UTC days come from a second query whose answer Go keeps for 6 hours (keyed on the current UTC day, so it rolls over at midnight); a failed query is not kept. Go also reuses a whole summary, a failed one too, for 15 seconds, so a busy page is not a database read per visitor (the method is public, and each uncached read would wake a sleeping Neon compute). The kept days can miss a bucket that is flushed after they were read, up to about 6 hours.

### Where the numbers come from

There is no background worker in the app. Every API call to the Go service is already timed by `metrics.Interceptor` (`apps/api/internal/metrics/observe.go`); it also hands each call to the recorder in `apps/api/internal/status/recorder.go`, which counts it into an in-process five-minute bucket (requests, server errors, a bounded sample of durations for p50, p95 and p99).

The first call that lands in a later bucket writes the finished bucket to `status_sample` and returns without waiting. The write is an upsert keyed on bucket and instance; a retry replaces the row, so a write that landed but lost its reply is not counted twice. It runs `select 1` and stores whether it answered and how long it took. A failed write is retried with the next flush (up to 12 buckets, then dropped) and counted in `dsgt_status_sample_write_failures_total`. The first flush after a process starts, and then once a day, the same code deletes rows older than 90 days.

Consequences, stated plainly:

- A quiet period has no rows. The page shows it as no data, never as down.
- The newest bucket appears about five minutes late, and an instance that scales down loses the bucket it had open.
- Only API calls are counted. Pages served without an API call are not. A prerendered public page (`/`, `/events`, `/projects`, `/bootcamp`) makes its Go calls when it regenerates, about one per five minutes, not one per visitor. `/status` renders per request, so each view is one `StatusService.Summary` call, counted like any other.
- A database that is fully down cannot store its own outage. The live check on the page (a `select 1` that Go runs when the page asks) and the retried bucket's saved ping cover that.

### The external probe

The sampled numbers have a blind spot: no traffic means no data, and the app cannot see itself being unreachable. A GitHub Actions workflow, `.github/workflows/uptime.yml`, covers that from outside. The repo is public, so the minutes are free.

- Every 5 minutes (`cron: "*/5 * * * *"`, also `workflow_dispatch`) it runs `tooling/scripts/src/uptime-probe.ts`: plain Node, no install step. The script requests `https://datasciencegt.org/api/ping` up to 3 times with a 10 second timeout each. A non-2xx answer or a timeout is a failed attempt. It records the status code and latency of the first success, or of the last failure (`code` 0 means no answer).
- `/api/ping` (`app/api/ping/route.ts`) returns `{ ok: true }` with `cache-control: no-store` and touches nothing else. It deliberately never reaches the database: Neon bills compute while awake and suspends after about 5 idle minutes, so a probe that ran a query would keep it awake 24 hours a day. It is not an API call to Go, so it does not count as traffic in `status_sample`, and `proxy.ts` only sets headers on it.
- The result goes to `uptime.json` on the `status-data` branch. Every run builds a new orphan commit and force-pushes it, so the branch is always exactly one commit and the repository does not grow. The workflow uses the `github-actions[bot]` identity and only needs `contents: write`.
- The same run records the latest `main` commit (SHA, commit time) and the conclusion of its `App Hosting - Rollout` check run as `deploy`, using the workflow token. The site never calls the GitHub API; a failed lookup keeps the previous value.
- `/status` fetches `raw.githubusercontent.com/.../status-data/uptime.json` on the server (`app/status/uptime.ts`, `revalidate: 300`, 3 second timeout). If the fetch or the parse fails, the outside sections are left out and the page renders from the database alone.

`uptime.json`, version 1, bounded:

| Field | Meaning |
| --- | --- |
| `updatedAt` | Epoch ms of the last run |
| `recent` | Probes from the last 24 hours (about 288, capped at 400): `{ t, ok, ms, code }` |
| `days` | Up to 90 UTC days of probes older than 24 hours: `{ day, probes, up, worstMs }` |
| `deploy` | `{ sha, committedAt, rollout }` for the newest `main` commit |

Rolling `recent` into `days` is the pure function `applyProbe` in the script, tested in `tooling/scripts/src/__tests__/uptime-probe.test.ts`. The read side (windows, stale and down rules) is `apps/web/lib/uptime.ts`, tested in `apps/web/lib/__tests__/uptime.test.ts`.

How the headline uses it:

- **Down**: the last 2 probes both failed. This overrides the database view. One failed probe is not enough; it already retried 3 times, and a single miss can be the network between GitHub and the site.
- **Stale**: the newest probe is older than 30 minutes. The page says the outside check is stale and claims nothing from it, even if the old probes failed. Stale beats Down.
- Otherwise the probe changes nothing and the headline stays the database-derived one.

GitHub cron is best effort. Scheduled runs often start 5 to 15 minutes late, can be skipped under load, and a repository with no activity for 60 days has its schedules disabled. That is why staleness is shown instead of assumed away, and why 30 minutes, not 5, is the stale threshold.

The page shows a separate 90 day strip for the outside check (not merged with the traffic strip, because the two measure different things), with 24 hour, 30 day and 90 day uptime, the last probe time and latency, and a deploy line (short SHA linked to the commit, commit time, rollout result). Windows are probes that passed over probes made; days are UTC.

After merge the maintainers must: allow the workflow to write (Settings, Actions, General, Workflow permissions: read and write, or leave the default and rely on the `permissions` block), and make sure no branch protection rule or ruleset blocks force pushes to `status-data`. Run the workflow once with `workflow_dispatch` to create the branch. Until it exists `/status` simply omits the outside sections.

### Table

`status_sample`, made by the goose migrations in `apps/api/db/migrations`. One row per five-minute bucket per instance; primary key `(bucket_start, instance_id)`; `instance_id` is random per process.

| Column             | Meaning                                             |
| ------------------ | --------------------------------------------------- |
| `bucket_start`     | Start of the five-minute bucket, UTC, `timestamptz` |
| `requests`         | API calls in the bucket                             |
| `errors`           | Server errors only                                  |
| `p50_ms`, `p95_ms` | From a bounded in-process sample (500 durations)    |
| `p99_ms`           | Same sample. Nullable: rows from before it was recorded are `null`, not 0 |
| `db_ok`, `db_ms`   | `select 1` taken when the bucket was written        |

`p99_ms` is nullable, so rows from before it existed need no backfill. Percentiles are nearest-rank over the sample, so a bucket with fewer than 100 calls reports its slowest call as p99. At this site's traffic that is most buckets, which is the point: one slow call is the tail. Across instances the page shows the slowest instance's value, as it does for p95.

Aggregates only. No user, route or request detail is stored.

### What counts as an error

Calls that ended in the Connect codes `unknown`, `internal`, `data_loss`, `unimplemented`, `unavailable` or `deadline_exceeded`. Client errors (`unauthenticated`, `permission_denied`, `invalid_argument`, `not_found`, `resource_exhausted` and so on) are not downtime and are not counted.

### Uptime rule

Instances are summed per bucket first. A five-minute bucket is **up** when every instance's database check succeeded (`db_ok`) and `errors / requests` is under 5%. Uptime % is up minutes divided by minutes with data. The rule is written twice, and the two must agree. Go applies it to each day (`isUp` and the `buckets_up` count in `StatusDays`, with `errorRateLimit`, in `apps/api/internal/status/summary.go` and `apps/api/db/queries/status.sql`), which gives the `minutes_up` behind the uptime percentages and the 90 day strip. The site applies it to the 24 hour buckets for the headline (`isUp` and `ERROR_RATE_LIMIT` in `apps/web/lib/status.ts`). Tests: `apps/api/internal/status/summary_test.go` and `apps/web/lib/__tests__/status.test.ts`.

### Current status

Derived on the site (`deriveStatus` in `lib/status.ts`) from the live check and the last 15 minutes of buckets:

- **Down**: the live `select 1` failed, the page could not reach Go at all, or at least half of the requests in the last 15 minutes were server errors.
- **Degraded**: a bucket in the last 15 minutes broke the uptime rule, or the live ping took over 1 second.
- **Operational**: anything else, including when there is no recent traffic.

The first two Down causes read alike. When the call to Go fails, the loader builds a failed live check, so the headline gives the database reason ("The database did not answer a check just now.") although the database may be fine. The server log has `Failed to load status`, and the charts say the history is unavailable.

### What the page shows

The status headline with the reason, 90 day and 30 day uptime, a 90 day strip with one bar per UTC day (colour by uptime: 99% or better, 95 to 99%, under 95%, gray for no data, with a tooltip and a table view), a 24 hour p95 latency chart (slowest instance per bucket; the tooltip and the table also give the worst p99, and the 90 day tooltip and table give each day's worst p99, shown as "n/a" for days recorded before p99 existed) and a 24 hour requests and errors chart. Times are Eastern. The loader is `apps/web/app/status/load.ts`: one `StatusService.Summary` call through `publicClient` (no caller headers; it times out after 10 seconds, `PUBLIC_TIMEOUT_MS` in `lib/rpc/public.ts`), mapped to `Bucket` and `Day` rows, then `deriveStatus`, `fillBuckets` (a gap for each five-minute slot with no traffic) and `fillDays` (an empty entry for each day with no rows) from `lib/status.ts`. Go gives each read a 3 second deadline. If the database is asleep or stalled, the summary comes back with a failed live check and no history, not as an error. If the call itself fails, the loader renders the same Down page with empty charts. Either way the page does not fail. Unlike the other public pages (see [Public routes](../apps/web.md#public-routes)) it does not rethrow, because showing Down is what the page is for. Nothing saves the Down page: it renders per request, so the next view asks Go again, and a build ships no Down copy. An open tab refreshes itself every 5 minutes while visible, and on return to the tab if the last refresh was 5 minutes ago or more (`AutoRefresh.tsx`).

## Metrics endpoint

`GET /api/metrics` on the site forwards to `GET /metrics` on the Go service (`apps/api/cmd/server/routes_metrics.go`). The Next route, `apps/web/app/(portal)/api/metrics/route.ts`, passes only the `Authorization` header on (Node runtime, never cached: `force-dynamic`). Go checks it. The Go service is private, so Prometheus scrapes the site and never Cloud Run.

| Environment | Auth |
| --- | --- |
| Anywhere with `METRICS_TOKEN` set (on the Go service) | The request must send `Authorization: Bearer <token>`. Without a match the route returns **404**, not 401, so it does not advertise itself |
| No token, `AUTH_URL` starting `http://` (a local run) | Open |
| No token, anywhere else | Every request gets **404** |

The handler calls `Refresher.Refresh` and serves the registry as Prometheus text with `cache-control: no-store`. Nothing writes to the database.

```mermaid
flowchart LR
  A["Any API call to Go"] --> B["metrics.Interceptor<br/>dsgt_rpc_duration_seconds"]
  C["Stripe grant paths"] --> D["Counters in the registry"]
  B --> E["Prometheus registry<br/>in process memory"]
  D --> E
  F["Prometheus scrape every 30s<br/>GET /api/metrics with Bearer token<br/>forwarded to Go /metrics"] --> G["Refresher<br/>count queries, 60s cache"]
  G --> E
  E --> H["Prometheus text response"]
  H --> I["Rules: alerts and p99 recordings"]
  H --> J["Grafana dashboard DSGT Portal"]
```

## Two kinds of number

Production runs several instances that autoscale and get discarded. That splits the metrics in two. All names are prefixed `dsgt_` (`apps/api/internal/metrics/`).

**Recomputed from the database on each refresh. Correct on any instance.** `Refresher.Refresh` (`gauges.go`) runs a handful of `count` queries at most once every 60 seconds per instance (`gaugeTTL`); a scrape that arrives mid-refresh waits for it. A failure leaves the previous values in place and only increments `dsgt_metrics_refresh_failures_total`.

| Metric | Meaning |
| --- | --- |
| `dsgt_members_active`, `dsgt_members_lapsed` | Paid term not ended, and term ended |
| `dsgt_bootcamp_enrolled{term}` | Members whose `bootcamp_term` is the current term |
| `dsgt_payments_by_plan{plan}` | Paid payments by plan in their metadata |
| `dsgt_payments_unlinked` | Paid, claimed by nobody |
| `dsgt_resumes_stored`, `dsgt_resume_bytes_stored` | Resume book size |
| `dsgt_hackathon_participants{edition,phase,status}` | Registrations per live edition |
| `dsgt_hackathon_projects`, `_checkins_today`, `_judging_projects`, `_votes`, `_judging_active` | Per live edition. Live means status `open`, `closed` or `in_progress`; a finished edition drops out on the next refresh. Check-ins are hackathon badge scans since midnight Eastern, not club door check-ins |

`dsgt_payments_unlinked` is not zero and is not meant to be: most paid rows are people who paid through Stripe and have not signed in since, and the sign-in link claims them when they do. Watch the 24 hour change, not the total.

**In-process counters and histograms. A sample in production.** Each scrape hits one arbitrary instance, and a scale-down throws its numbers away. Read them as "at least this often".

| Metric | Meaning |
| --- | --- |
| `dsgt_payment_intents_total{plan,bootcamp,addon_only}` | Intents minted, by what the server charged |
| `dsgt_membership_grants_total{source,plan}` | Grants by the path that made them |
| `dsgt_membership_grant_failures_total{source}` | A grant threw after the payment was recorded |
| `dsgt_payments_recovered_total` | Charges `reconcileMyPayments` found unrecorded |
| `dsgt_rpc_duration_seconds{procedure,code}` | Histogram of every API call; `code` is the Connect code, or `ok` |
| `dsgt_process_*`, `dsgt_go_*` | Default process and Go runtime metrics: memory, goroutines, GC |

A local `go run ./cmd/server` is one process, so these are exact there.

## Latency

`metrics.Interceptor` (`apps/api/internal/metrics/observe.go`) is the outermost interceptor on every Connect service. It times the call and labels it with the procedure and the Connect code (`ok` when there is none). It is outermost on purpose: a request the rate limiter rejects is still a request, and a spike of cheap rejections is what an incident looks like. The procedures are a fixed set, so label cardinality is bounded.

Buckets (seconds): 0.01, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 2.5, 5, 10. A p95 or p99 is interpolated inside whichever bucket it lands in, so a threshold with no bucket edge near it is a straight line across a range. Between 5 and 10 seconds the figure is an estimate, not a measurement, and nothing above 10 is reported at all. `internal/metrics/latency_test.go` holds three things together: the bucket edges, the quantile arithmetic, and the rules in `monitoring/rules/payments.yml`. It fails if an alerted threshold has no edge or if a rule reads a recording that does not exist. `observe_test.go` covers the interceptor itself.

## Alerts

Evaluated by Prometheus from `monitoring/rules/`. There is no Alertmanager in the stack, so nothing routes a firing alert anywhere; someone has to look at Prometheus or the Grafana alert list, or add a receiver.

| Alert | Fires when | Means |
| --- | --- | --- |
| `MembershipGrantFailing` | Any grant failure in 15 minutes | Money taken, membership not granted. `reconcileMyPayments` repairs it on the member's next dashboard load |
| `UnlinkedPaymentsClimbing` | `dsgt_payments_unlinked` up by more than 5 in 24 hours, held 1 hour | Link paths are not claiming payments |
| `ReconcileRecoveringOften` | More than 3 recoveries in an hour | The webhook or the confirm call is dropping payments. Check that `payment_intent.succeeded` is subscribed in Stripe |
| `PortalApiErrorRate` | More than 10% of calls end in any code but `ok` for 10 minutes | Client errors such as `unauthenticated` and `invalid_argument` count, as `ok="false"` did before the Go service. It is not the status page's server-error rule |
| `PortalApiSlow` | p95 above 2s for 10 minutes | |
| `PortalApiTailSlow` | p99 above 5s for 10 minutes | One call in a hundred is slow. Sort `procedure:dsgt_rpc_duration_seconds:p99` to find which, and compare event loop lag |
| `HackathonJudgingIdle` | Judging on, tables assigned, zero scores, for 30 minutes (`monitoring/rules/hackathon.yml`) | Judges may be blocked from submitting |

Two recording rules, `job:dsgt_rpc_duration_seconds:p99` and `procedure:dsgt_rpc_duration_seconds:p99`, exist because `histogram_quantile` over a 5 minute rate is the most expensive expression on the dashboard.

## Admin analytics (inside the portal)

`/admin/analytics` does not need Prometheus. It uses three `AdminService` methods (`packages/contract/proto/query/v1/admin.proto`, handlers in `apps/api/internal/rpc/admin/admin.go`), each behind a short cache so open tabs do not multiply the load. `AnalyticsOverview` and `HackathonLive` poll every 15 seconds; `Growth` is fetched once:

| Method | Shows | Cache |
| --- | --- | --- |
| `AnalyticsOverview` | Participants, club events, live hackathons, today's badge scans and door check-ins | 15s |
| `HackathonLive` | The same counts as the hackathon gauges, from `metrics.LiveHackathons` | 15s |
| `Growth` | Members per month for 12 months and bootcamp enrolment per term | 300s |

See [Admin tools](./admin.md).

## Adding a metric

1. Counters and histograms: create them in `apps/api/internal/metrics/metrics.go` with `promauto.With(Registry)` and increment where the thing happens. Remember they are a sample in production.
2. Anything that must be right in production: make it a gauge set inside `Refresher.run` (`gauges.go`), from a count query in `db/queries/metrics.sql`. Keep the query read-only and cheap; the database is a 0.5 GB Neon instance.
3. If you alert on it, add the rule under `monitoring/rules/` and, for latency, make sure a bucket edge sits on the threshold. The tests will say if not.
4. Edit the dashboard in `monitoring/grafana/dashboards/dsgt-portal.json`. Changes made in the Grafana UI are overwritten.

## Code and tests

| What | Where |
| --- | --- |
| Registry, counters, gauges | `apps/api/internal/metrics/` (`metrics.go`, `gauges.go`) |
| Timing interceptor | `apps/api/internal/metrics/observe.go` (`Interceptor`) |
| Endpoint | `apps/api/cmd/server/routes_metrics.go` (Go `/metrics`), forwarded by `apps/web/app/(portal)/api/metrics/route.ts` |
| Status page | `apps/web/app/status/` (`page.tsx`, `load.ts`, `uptime.ts`, `AutoRefresh.tsx`), headline and gap-filling in `apps/web/lib/status.ts`, outside check in `apps/web/lib/uptime.ts` |
| Status summary | `packages/contract/proto/query/v1/status.proto`, `apps/api/internal/rpc/status/`, `apps/api/internal/status/summary.go`, `apps/api/db/queries/status.sql` |
| External probe | `.github/workflows/uptime.yml`, `tooling/scripts/src/uptime-probe.ts`, `apps/web/app/api/ping/route.ts` |
| Status samples | `apps/api/internal/status/recorder.go`, `apps/api/db/queries/status.sql`, table from the goose migrations |
| Stack and rules | `monitoring/` (`prometheus.yml`, `rules/payments.yml`, `rules/hackathon.yml`, `grafana/dashboards/dsgt-portal.json`, `README.md`) |
| Tests | `apps/api/internal/metrics/` (`latency_test.go`, `gauges_test.go`, `observe_test.go`), `apps/api/cmd/server/routes_metrics_test.go`, `apps/api/internal/status/` (`recorder_test.go`, `summary_test.go`), `apps/api/internal/rpc/status/status_test.go`, `apps/web/lib/__tests__/status.test.ts`, `apps/web/lib/__tests__/uptime.test.ts`, `apps/web/app/status/__tests__/load.test.ts`, `apps/web/app/status/__tests__/uptime.test.ts`, `tooling/scripts/src/__tests__/uptime-probe.test.ts` |
