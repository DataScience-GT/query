# Environment variables

Names the processes actually read. Do not commit values. Two services read them. mainweb runs on App Hosting and gets its settings from `apphosting.yaml`, mapping secrets from GCP Secret Manager. The Go service (`query-backend`, Cloud Run) gets its own from the `Deploy the service` step of `ci.yml`, which replaces the service's whole configuration on each deploy. mainweb never connects to the database and holds no Stripe, bucket, flood-limit, metrics or cron settings.

| Service | Reads |
| --- | --- |
| mainweb (`apphosting.yaml`) | `AUTH_SECRET` and `NEXTAUTH_SECRET`, `AUTH_URL` and `NEXTAUTH_URL`, `GOOGLE_CLIENT_ID` and `GOOGLE_CLIENT_SECRET`, `DISCORD_CLIENT_ID` and `DISCORD_CLIENT_SECRET`, `EMAIL_SERVER_*` and `EMAIL_FROM` (sign-in codes), `BACKEND_URL`, `CSP_ENFORCE`, `TRUSTED_PROXY_HOPS`, `UPSTASH_REDIS_FROM` (only for the `cache` field of `/api/ping`), `PORT`, `HOSTNAME`, `NODE_ENV` |
| Go service (`ci.yml`) | `BACKEND_ALLOWED_CALLER`, `DATABASE_URL`, `AUTH_SECRET` and `NEXTAUTH_SECRET`, `AUTH_URL` and `NEXTAUTH_URL`, `STRIPE_SECRET_KEY`, `NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY`, `STRIPE_WEBHOOK_SECRET`, `RESUME_BUCKET`, `BOOTCAMP_BUCKET`, `DISCORD_CLIENT_ID`, `DISCORD_CLIENT_SECRET` and `DISCORD_INVITE_URL`, `EMAIL_SERVER_*` and `EMAIL_FROM`, `CRON_SECRET`, `METRICS_TOKEN`, `DDOS_*`, `UPSTASH_REDIS_FROM`. Optional, not set today: `UPSTASH_REDIS_REST_URL` and `_TOKEN`, `CACHE_PREFIX`, `GITHUB_TOKEN`, `JUDGING_CPSAT_URL`, `JUDGING_CPSAT_PYTHON`, `JUDGING_CPSAT_SCRIPT`, `DB_POOL_*`, `EMAIL_MAX_*`, `STRIPE_MOCK_MODE` |

Turbo `globalEnv` lists the ones that must invalidate the build cache when they change.

## Required for a working portal

| Variable | Used by | Notes |
| --- | --- | --- |
| `DATABASE_URL` | Go service (`apps/api/internal/db`, `queryctl`) | Neon pooled URL in prod; local the `pgboxdb url query_local` URL, which `pnpm local:up` writes into `.env`. mainweb never reads it |
| `AUTH_SECRET` / `NEXTAUTH_SECRET` | NextAuth in mainweb; the Go service derives the Discord token key from it | App Hosting and `deploy-backend` both set both from secret `AUTH_SECRET` |
| `AUTH_URL` / `NEXTAUTH_URL` | NextAuth | Public origin. Must match the host users open |

Without `DATABASE_URL` the Go service starts but refuses every call that needs the database, and `queryctl` stops. Without `BACKEND_URL`, mainweb falls back to JWT sessions and the routes that forward to Go answer 503.

## Go backend

| Variable | Notes |
| --- | --- |
| `BACKEND_URL` | Address of the Go service in `apps/api`, no path: `https://query-backend-672446353769.us-east4.run.app` in `apphosting.yaml`, RUNTIME only. mainweb forwards the Stripe webhook, cron, judge activation and interest, Discord, bootcamp materials and `/api/rpc` to it, and the prerendered public pages (`/`, `/events`, `/projects`, `/bootcamp`) call it as they regenerate, while `/status` calls it on every request; `next build` has no identity token for it, so the prerendered pages render their empty state there ([Public routes](../apps/web.md#public-routes)). The service is private, so each call carries a Google identity token for this address, fetched from the metadata server (the host needs one, and its service account needs `roles/run.invoker` on the service). Unset or not an `http(s)` address, those routes answer 503 "Backend unavailable". A local `http://` address gets no token. See [Go backend — Cloud Run](./deployment.md#go-backend--cloud-run), which also lists what the Go service itself reads |
| `RESUME_BUCKET` | Read by the Go service, not by mainweb: the Cloud Storage bucket for resume PDFs, `dsgt-resumes` in the deploy step. Unset, the resume upload, download and ZIP routes answer 503. Details under [Resume book](#resume-book) |

## OAuth

| Variable | Provider |
| --- | --- |
| `GOOGLE_CLIENT_ID` | Google (App Hosting secret `AUTH_GOOGLE_ID`) |
| `GOOGLE_CLIENT_SECRET` | Google (`AUTH_GOOGLE_SECRET`) |
| `DISCORD_CLIENT_ID` | Discord sign-in, and the [Discord link](../features/discord.md). Optional for sign-in; both Discord vars are required to register the provider. A plain value in `apphosting.yaml` |
| `DISCORD_CLIENT_SECRET` | Discord (secret `discord-client-secret`) |
| `GITHUB_TOKEN` | Optional, read by the Go service. Lets the judging [repo check](../judging/repo-check.md) read repos at 5000 requests an hour instead of 60. Needs no scopes for public repos. Not set on the service today: add it to the `Deploy the service` step of `ci.yml`, because a value set only by hand is dropped by the next deploy |

## Email

| Variable | Default / notes |
| --- | --- |
| `EMAIL_SERVER_HOST` | SMTP host. Both services need the SMTP settings: mainweb sends the sign-in codes, the Go service sends everything else |
| `EMAIL_SERVER_PORT` | `587` |
| `EMAIL_SERVER_USER` | SMTP username |
| `EMAIL_SERVER_PASSWORD` | Secret |
| `EMAIL_FROM` | From address; must be verified with the provider |
| `EMAIL_MAX_CONNECTIONS` | `5` |
| `EMAIL_MAX_MESSAGES` | `100` |

## Stripe

| Variable | Notes |
| --- | --- |
| `STRIPE_SECRET_KEY` | Go service only |
| `NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY` | Browser Payment Element. The Go service holds it and serves it to the page; mainweb no longer does |
| `STRIPE_WEBHOOK_SECRET` | Webhook signature, checked by the Go service (mainweb forwards the webhook) |
| `BACKEND_ALLOWED_CALLER` | Go service | The one service account Go answers: `111149117949457600139`, the unique ID of `firebase-app-hosting-compute@dsgt-website.iam.gserviceaccount.com` (`gcloud iam service-accounts describe <email> --format='value(uniqueId)'`). Matched against the token's `sub`, which every identity token carries; a verified `email` equal to the value also matches. Unset with a non-`http://` `AUTH_URL`, Go refuses every request except `/healthz*`; a local run (`AUTH_URL` is `http://`) skips the check |
| `STRIPE_MOCK_MODE` | Test helper, read by the Go service; honoured only when `AUTH_URL` is `http://` |

## Database pool

Read by the Go service (`apps/api/internal/db`).

| Variable | Default |
| --- | --- |
| `DB_POOL_MAX` | `20` |
| `DB_CONNECTION_TIMEOUT_MS` | `3000`. Bounds opening a connection and waiting for a free one when all `DB_POOL_MAX` are busy |

## Resume book

| Variable | Default / notes |
| --- | --- |
| `RESUME_BUCKET` | Cloud Storage bucket holding resume PDFs (`dsgt-resumes`). Read by the Go service (`/files/resume*`), which gets it from the `Deploy the service` step of `ci.yml`; mainweb no longer reads it. Unset means uploads and the resume book ZIP return 503 rather than failing obscurely. Credentials are ADC — the Go service's account, `query-backend@`, needs `roles/storage.objectAdmin`. See [Resume book](../resume-book.md) |
| `BOOTCAMP_BUCKET` | Cloud Storage bucket holding bootcamp workshop ZIPs (`deploy-backend` sets `dsgt-bootcamp` on the Go service). Unset means uploads and downloads return 503. Same ADC and same `roles/storage.objectAdmin` as above. Downloads are proxied and gated on the caller's bootcamp term, so the bucket keeps public access prevention on |

## Judging schedule

| Variable | Default / notes |
| --- | --- |
| `JUDGING_CPSAT_URL` | Optional Go service setting, not set today (add it to the `Deploy the service` step of `ci.yml`). Address of the CP-SAT service (`apps/cpsat/server.py` on Cloud Run, no path), for hosts with no Python of their own. Set, the runner posts the problem there with a Google identity token for that address (so the host needs a Google metadata server, and its service account needs `roles/run.invoker` on the service) and the three uses below work through it. It wins over `JUDGING_CPSAT_PYTHON` when both are set. Must be `https`, or `http` on localhost, which gets no token; anything else is ignored. Left commented out in `apphosting.yaml` until the service is deployed (see [Deploy the CP-SAT service](../judging/scheduler.md#deploy-the-cp-sat-service)): a URL that points nowhere makes every fallback wait out its timeout |
| `JUDGING_CPSAT_PYTHON` | A Python with OR-Tools (`python3` or a path), to run `cpsat.py` on this server itself. Set (or `JUDGING_CPSAT_URL` is), the planner runs CP-SAT as the backup (`JudgingScheduleService.SolveCpsat`, one request after `Preview` finds no schedule), the schedule section can run it longer, and `AssignJudges` uses it to pick judges. Neither set means preview has no backup, CP-SAT is download, run on a laptop, upload, and the app assigns judges itself. Production does not set this: App Hosting installs no Python or OR-Tools, so it uses `JUDGING_CPSAT_URL` |
| `JUDGING_CPSAT_SCRIPT` | Path to `cpsat.py`. Default: found by walking up from the working directory |

## Security / proxy

| Variable | Default / notes |
| --- | --- |
| `METRICS_TOKEN` | Bearer token for `/metrics` (mainweb's `/api/metrics` forwards to it). Read by the Go service; Secret Manager secret `METRICS_TOKEN`. See [Status page: Metrics endpoint](../features/status.md#metrics-endpoint) |
| `TRUSTED_PROXY_HOPS` | Read by mainweb (`lib/rpc/client-ip.ts`), which sends Go the client address it resolves. App Hosting sets `2` (Google's front end, then the App Hosting hop in front of Cloud Run; the production log shows 3 entries). Increment if a CDN is added. Process logs `[Security] x-forwarded-for has N entries` at startup; hops should be `entries - 1` |
| `DDOS_MAX_REQUESTS_PER_MINUTE` | Read by the Go service (`internal/ratelimit/flood.go`); `deploy-backend` sets `20000` |
| `DDOS_SUSPICIOUS_THRESHOLD` | `14000` in `deploy-backend` |
| `DDOS_BLOCK_DURATION_MS` | `30000` in `deploy-backend` |
| `DDOS_BURST_THRESHOLD` | `3000` in `deploy-backend` (code default 100) |
| `DDOS_BURST_WINDOW_MS` | Code default if unset |
| `DDOS_CLEANUP_INTERVAL_MS` | Code default if unset |
| `CSP_ENFORCE` | `true` makes the CSP enforcing; unset it is Report-Only. Read at BUILD (headers are baked into the routes manifest), so `apphosting.yaml` sets it for BUILD and RUNTIME. Production sets it |
| `CRON_SECRET` | Bearer token for `POST /api/cron/application-reminders`, which mainweb forwards to the Go service's `/cron/application-reminders`. The Go service reads it. Unset, the route answers 404, no reminder is sent and no old data is [cleaned up](./data-retention.md). Secret Manager secret `CRON_SECRET`, set on the Go service by `deploy-backend`, and the same value as in the Cloud Scheduler job's Authorization header. See [Hackathons: Reminder setup](../features/hackathons.md#reminder-setup) |

## Shared Redis

Optional, and read by the Go service (`apps/api/internal/upstash`), which holds the cache and the cross-instance rate limits. Both of the first two unset (local dev, tests, CI, previews) keeps the in-memory behaviour; the client never fails the service.

| Variable | Notes |
| --- | --- |
| `UPSTASH_REDIS_REST_URL` | Upstash REST endpoint. App Hosting secret `upstash-redis-rest-url`, RUNTIME only |
| `UPSTASH_REDIS_REST_TOKEN` | Upstash REST token. Secret `upstash-redis-rest-token`, RUNTIME only |
| `CACHE_PREFIX` | Key prefix. Default: Cloud Run `K_SERVICE` (one per backend), then `dev`. Keys are `query:<prefix>:...`, so a preview and production never share keys even on one database. Only the Go service uses it; mainweb keeps no Redis state and needs no prefix |
| `UPSTASH_REDIS_FROM` | ISO time (set on both mainweb and the Go service; mainweb reads it only for `/api/ping`). Before it, nothing is sent to Redis and every instance stays in-memory; checked per call, so running instances switch on time. Unset means now; a value that does not parse keeps Redis off. `apphosting.yaml` sets it to Hacklytics 2027 check-in, `2027-02-26T17:00:00-05:00` |

Setup, once:

1. Create a database at console.upstash.com: Redis, **Regional**, region `us-east-1` (nearest to App Hosting in `us-east4`), TLS on. The free tier is enough to start; the cache poll costs about 43,000 commands a day per instance that stays up.
2. Copy its REST URL and REST token (the REST ones, not the `redis://` URL).
3. Create two Secret Manager secrets from them (the names here are the ones `apphosting.yaml` already shows commented out): `upstash-redis-rest-url` and `upstash-redis-rest-token`, and let `query-backend@` read them (`roles/secretmanager.secretAccessor`).
4. Add them to the Go service: `UPSTASH_REDIS_REST_URL` and `UPSTASH_REDIS_REST_TOKEN` in the `secrets` list of the `Deploy the service` step of `ci.yml`. They stay out of it until the secrets exist, because a reference to a missing secret fails the deploy.
5. Deploy. The Go service starts sending to Redis at `UPSTASH_REDIS_FROM`. (`/api/ping` reports `"cache"` from mainweb's own environment, so it says `memory` unless the two `UPSTASH_REDIS_REST_*` entries in `apphosting.yaml` are uncommented as well. Do that only to make `/api/ping` say so.)

See [Architecture: Caching](../architecture.md#caching) for what is shared and what happens when Redis is down.

## Runtime (App Hosting)

| Variable | Value |
| --- | --- |
| `PORT` | `8080` |
| `HOSTNAME` | `0.0.0.0` |
| `NODE_ENV` | `production` |

`gcp-setup.md` mentions `RESEND_API_KEY`; the mailer in this repo uses SMTP (`EMAIL_SERVER_*`), not Resend.

## Local files

`.env.example` lists every variable with local defaults (a PGBoxDB database and the Mailpit in `docker/compose.local.yml`, Stripe mock mode, no buckets). `pnpm local:up` copies it to `.env` and `apps/web/.env.local`. `ALLOW_NON_LOCAL_SERVICES` and `LOCAL_SMTP_PORT` / `LOCAL_MAILPIT_PORT` are read only by the local tooling; see [Getting started](../getting-started.md).

`queryctl` reads the process environment only, so `pnpm local:up` loads the root `.env` into it before running `queryctl`; when you run `go run ./cmd/queryctl` or `./cmd/server` yourself, export the variables first. `pnpm dev` starts the Go service through `tooling/scripts/src/with-env.ts`, which loads the root `.env` first (variables already set win). Next.js loads `apps/web/.env.local`.
