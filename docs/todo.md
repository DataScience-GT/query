# TODO

Delete a line when it is done.

## Deploy

- [ ] **Point Prometheus at production.** The deploy sets `METRICS_TOKEN` on the Go service from Secret Manager (`ci.yml`). Read it with `gcloud secrets versions access latest --secret=METRICS_TOKEN --project=dsgt-website`, then scrape `/api/metrics` with `Authorization: Bearer <token>`. A 404 means the token did not match, not an outage.

## p99

- [ ] **Decide on `minInstances` and Neon's suspend delay before Hacklytics** (held until then, decided 2026-11-19). The worst `/status` buckets (0.8 to 1.3 s p95) line up with Neon waking after 5 idle minutes, not with cold starts: `/api/ping`, which never touches the database, stays at 300 to 550 ms. Cheapest first:
  - a longer suspend delay on a paid Neon plan
  - `minInstances: 1` (about $30-50 a month at `cpu: 2` / 1 GiB)
  - `DB_POOL_MIN`, which keeps Neon awake
- [ ] **Read `dsgt_rpc_duration_seconds` before optimising further.** It is bucketed for the tail.
- [ ] **Metrics are per instance.** The registry is in memory, with up to 10 instances and scale to zero. A scrape samples one instance, and counters reset when it stops. Fleet-wide numbers need aggregation.

## Housekeeping

- [ ] **Confirm the `/events` freshness.** The server holds the events answer for 15 minutes (30 for the first visitor after a quiet spell) and the CDN holds the page for 300 seconds. A staff save clears it on the server instance that took it, but others can be that far behind. Someone should agree this is fresh enough.
