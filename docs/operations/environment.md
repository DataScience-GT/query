# Environment variables

The names the services read. Never commit values.

- **Web app** (App Hosting) reads `apphosting.yaml`, which maps secrets from Secret Manager.
- **Go service** (`query-backend` on Cloud Run) reads what the `Deploy the service` step of `ci.yml` sets. Each deploy replaces its whole configuration.

| Service | Reads |
| --- | --- |
| Web app | `AUTH_SECRET`, `NEXTAUTH_SECRET`, `AUTH_URL`, `NEXTAUTH_URL`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `DISCORD_CLIENT_ID`, `DISCORD_CLIENT_SECRET`, `EMAIL_SERVER_*`, `EMAIL_FROM`, `BACKEND_URL`, `CSP_ENFORCE`, `TRUSTED_PROXY_HOPS`, `UPSTASH_REDIS_FROM`, `PORT`, `HOSTNAME`, `NODE_ENV` |
| Go service | `BACKEND_ALLOWED_CALLER`, `DATABASE_URL`, `AUTH_SECRET`, `NEXTAUTH_SECRET`, `AUTH_URL`, `NEXTAUTH_URL`, `RESUME_BUCKET`, `BOOTCAMP_BUCKET`, `DISCORD_*`, `EMAIL_SERVER_*`, `EMAIL_FROM`, `CRON_SECRET`, `METRICS_TOKEN`, `DDOS_*`, `UPSTASH_REDIS_FROM`. Optional, not set today: `UPSTASH_REDIS_REST_URL`, `UPSTASH_REDIS_REST_TOKEN`, `CACHE_PREFIX`, `GITHUB_TOKEN`, `JUDGING_CPSAT_*`, `PHOTO_BUCKET`, `DB_POOL_*`, `EMAIL_MAX_*` |

The web app never connects to the database.

## Required for a working portal

| Variable | Notes |
| --- | --- |
| `DATABASE_URL` | Go service and `queryctl`. Neon pooled URL in production; locally `pnpm local:up` writes the PGBoxDB URL into `.env` |
| `AUTH_SECRET`, `NEXTAUTH_SECRET` | Both services, set from the secret `AUTH_SECRET`. NextAuth signs with it; Go derives the Discord token key from it |
| `AUTH_URL`, `NEXTAUTH_URL` | Public origin. Must match the host users open |

Without `DATABASE_URL` the Go service starts but refuses every call that needs the database, and `queryctl` stops. Without `BACKEND_URL` the web app falls back to JWT sessions, and the routes that forward to Go answer 503.

## Go backend

| Variable | Notes |
| --- | --- |
| `BACKEND_URL` | Web app. Address of the Go service, no path. `apphosting.yaml` sets `https://query-backend-672446353769.us-east4.run.app`, RUNTIME only. Each call carries a Google identity token for this address, so the web app's service account needs `roles/run.invoker`. Unset or not `http(s)`: forwarded routes answer 503 "Backend unavailable". A local `http://` address gets no token |
| `BACKEND_ALLOWED_CALLER` | Go service. The one service account it answers: `111149117949457600139`, the unique ID of `firebase-app-hosting-compute@dsgt-website.iam.gserviceaccount.com` (`gcloud iam service-accounts describe <email> --format='value(uniqueId)'`). A verified email equal to the value also matches. Unset, Go refuses everything but `/healthz*`; a local run (`AUTH_URL` starting `http://`) skips the check |

See [Deployment](./deployment.md#go-backend--cloud-run).

## OAuth

| Variable | Notes |
| --- | --- |
| `GOOGLE_CLIENT_ID` | App Hosting secret `AUTH_GOOGLE_ID` |
| `GOOGLE_CLIENT_SECRET` | App Hosting secret `AUTH_GOOGLE_SECRET` |
| `DISCORD_CLIENT_ID` | Discord sign-in and the [Discord link](../features/discord.md). Sign-in needs both Discord variables |
| `DISCORD_CLIENT_SECRET` | Secret `discord-client-secret` |
| `GITHUB_TOKEN` | Optional. Raises the judging [repo check](../judging/repo-check.md) from 60 to 5000 requests an hour. No scopes needed for public repos. Add it to the deploy step of `ci.yml`, not by hand |

## Discord server roles

Go service. The bot is on only when the guild ID, token and at least one role pair are set ([setup](../features/discord.md#setup)).

| Variable | Notes |
| --- | --- |
| `DISCORD_GUILD_ID` | Server ID |
| `DISCORD_BOT_TOKEN` | Secret `discord-bot-token` |
| `DISCORD_ROLE_IDS` | `key=roleId` pairs separated by spaces or commas (`hacker`, `judge`, `volunteer`, `ramadan`, flower names). An unknown or repeated key, or a non-numeric ID, turns the whole bot off |
| `DISCORD_INVITE_URL` | Server invite link |

## Email

Both services need SMTP: the web app sends sign-in codes, the Go service sends everything else.

| Variable | Notes |
| --- | --- |
| `EMAIL_SERVER_HOST` | SMTP host |
| `EMAIL_SERVER_PORT` | `587` |
| `EMAIL_SERVER_USER` | SMTP username |
| `EMAIL_SERVER_PASSWORD` | Secret |
| `EMAIL_FROM` | From address, verified with the provider |
| `EMAIL_MAX_CONNECTIONS` | Default `5` |
| `EMAIL_MAX_MESSAGES` | Default `100` |

## Database pool

Go service.

| Variable | Default |
| --- | --- |
| `DB_POOL_MAX` | `20` |
| `DB_POOL_MIN` | `0` |
| `DB_CONNECTION_TIMEOUT_MS` | `3000`. Bounds opening a connection and waiting for a free one |

## Resume book

Go service. Both buckets use its service account, which needs `roles/storage.objectAdmin`. Unset, uploads and downloads return 503.

| Variable | Notes |
| --- | --- |
| `RESUME_BUCKET` | Resume PDFs, the resume book's and project applications' (`dsgt-resumes`). See [Resume book](../resume-book.md) |
| `BOOTCAMP_BUCKET` | Bootcamp workshop ZIPs (`dsgt-bootcamp`). Downloads are proxied and checked against the caller's bootcamp term, so keep public access prevention on |

## Profile photos

Go service.

| Variable | Notes |
| --- | --- |
| `PHOTO_BUCKET` | Uploaded profile photos ([Profile photos](../features/membership.md#profile-photos)). A bucket of their own, never one of the two above. Unset, uploads are stored in the database. Once links exist, unsetting it breaks them |

## Judging schedule

Go service, all optional and not set in production. With `JUDGING_CPSAT_URL` or `JUDGING_CPSAT_PYTHON` set, the planner runs CP-SAT as a backup when no schedule is found, the schedule section can run it longer, and judge assignment uses it. With neither, you download the problem, run CP-SAT on a laptop and upload the result, and the app assigns judges itself.

| Variable | Notes |
| --- | --- |
| `JUDGING_CPSAT_URL` | Address of the CP-SAT service (`apps/cpsat/server.py` on Cloud Run), no path. `https`, or `http` on localhost; anything else is ignored. The Go service account needs `roles/run.invoker` on it. Wins over `JUDGING_CPSAT_PYTHON`. Set it only after [deploying the service](../judging/scheduler.md#deploy-the-cp-sat-service): a URL that points nowhere makes every fallback wait out its timeout |
| `JUDGING_CPSAT_PYTHON` | A Python with OR-Tools, to run `cpsat.py` on the same server |
| `JUDGING_CPSAT_SCRIPT` | Path to `cpsat.py`. By default found by walking up from the working directory |

## Security and proxy

| Variable | Notes |
| --- | --- |
| `METRICS_TOKEN` | Bearer token for `/metrics` (the web app's `/api/metrics` forwards to it). Go service, secret `METRICS_TOKEN`. See [Metrics endpoint](../features/status.md#metrics-endpoint) |
| `TRUSTED_PROXY_HOPS` | Web app. The number of proxies that append `X-Forwarded-For`; App Hosting uses `2`. Raise it if you add a CDN. The log line `[Security] x-forwarded-for has N entries` shows the count; set hops to entries minus 1 |
| `DDOS_MAX_REQUESTS_PER_MINUTE` | Go. `20000` in `ci.yml` (default 1000) |
| `DDOS_SUSPICIOUS_THRESHOLD` | Go. `14000` in `ci.yml` (default 700) |
| `DDOS_BLOCK_DURATION_MS` | Go. `30000` in `ci.yml` (default 5 minutes) |
| `DDOS_BURST_THRESHOLD` | Go. `3000` in `ci.yml` (default 100) |
| `DDOS_BURST_WINDOW_MS` | Go. Default 5 seconds |
| `DDOS_CLEANUP_INTERVAL_MS` | Go. Default 1 minute |
| `CSP_ENFORCE` | `true` enforces the CSP; otherwise Report-Only. Read at build time, so `apphosting.yaml` sets it for BUILD and RUNTIME |
| `CRON_SECRET` | Bearer token for `POST /api/cron/application-reminders`, which mainweb forwards to the Go service's `/cron/application-reminders`. The Go service reads it. Cloud Scheduler calls the route daily; application reminders go out on Mondays. Unset, the route answers 404, no reminder is sent and no old data is [cleaned up](./data-retention.md). Secret Manager secret `CRON_SECRET`, set on the Go service by `deploy-backend`, and the same value as in the Cloud Scheduler job's Authorization header. See [Hackathons: Reminder setup](../features/hackathons.md#reminder-setup) |

## Shared Redis

Optional. Read by the Go service (`apps/api/internal/upstash`) for the cache and cross-instance rate limits. Unset, everything stays in memory, and a Redis failure never takes the service down.

| Variable | Notes |
| --- | --- |
| `UPSTASH_REDIS_REST_URL` | REST endpoint. Secret `upstash-redis-rest-url` |
| `UPSTASH_REDIS_REST_TOKEN` | REST token. Secret `upstash-redis-rest-token` |
| `CACHE_PREFIX` | Key prefix in `query:<prefix>:...`. Default: Cloud Run `K_SERVICE`, then `dev` |
| `UPSTASH_REDIS_FROM` | ISO time before which nothing is sent to Redis; running instances switch on time. Unset means now; an unreadable value keeps Redis off. Set to Hacklytics 2027 check-in, `2027-02-26T17:00:00-05:00`, on both services (the web app uses it only for `/api/ping`) |

Setup, once:

1. At console.upstash.com create a Redis database: **Regional**, region `us-east-1`, TLS on. The cache poll costs about 43,000 commands a day per running instance.
2. Copy its REST URL and REST token, not the `redis://` URL.
3. Create the secrets `upstash-redis-rest-url` and `upstash-redis-rest-token`, and give `query-backend@` `roles/secretmanager.secretAccessor` on them.
4. Add `UPSTASH_REDIS_REST_URL` and `UPSTASH_REDIS_REST_TOKEN` to the `secrets` list of the deploy step in `ci.yml`. Not before step 3: a reference to a missing secret fails the deploy.
5. Deploy. Redis use starts at `UPSTASH_REDIS_FROM`.

`/api/ping` reads the web app's env, so it says `memory` unless you also uncomment the two `UPSTASH_REDIS_REST_*` entries in `apphosting.yaml`. That only changes what `/api/ping` says. What Redis shares, and what happens when it is down: [Caching](../architecture.md#caching).

## Runtime (App Hosting)

| Variable | Value |
| --- | --- |
| `PORT` | `8080` |
| `HOSTNAME` | `0.0.0.0` |
| `NODE_ENV` | `production` |

## Local files

`.env.example` has every variable a local run needs, with local defaults and no buckets. `pnpm local:up` copies it to `.env` and `apps/web/.env.local`. `ALLOW_NON_LOCAL_SERVICES`, `LOCAL_SMTP_PORT` and `LOCAL_MAILPIT_PORT` are read only by local tooling ([Getting started](../getting-started.md)).

`queryctl` and `./cmd/server` read only the process environment: export the variables before running them yourself. `pnpm local:up` and `pnpm dev` load the root `.env` for you; variables already set win. Next.js loads `apps/web/.env.local`.
