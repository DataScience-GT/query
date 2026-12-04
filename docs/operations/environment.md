# Environment variables

Names the process actually reads. Do not commit values. App Hosting maps many of these from GCP Secret Manager in `apphosting.yaml`.

Turbo `globalEnv` lists the ones that must invalidate the build cache when they change.

## Required for a working portal

| Variable | Used by | Notes |
| --- | --- | --- |
| `DATABASE_URL` | `@query/db` | Neon pooled URL in prod; local `postgresql://postgres:postgres@localhost:5433/neondb` |
| `AUTH_SECRET` / `NEXTAUTH_SECRET` | NextAuth | App Hosting sets both from secret `AUTH_SECRET` |
| `AUTH_URL` / `NEXTAUTH_URL` | NextAuth | Public origin. Must match the host users open |

Without `DATABASE_URL`, `db` is null, sessions fall back to JWT, and tRPC procedures that require DB fail with `PRECONDITION_FAILED`.

## OAuth

| Variable | Provider |
| --- | --- |
| `GOOGLE_CLIENT_ID` | Google (App Hosting secret `AUTH_GOOGLE_ID`) |
| `GOOGLE_CLIENT_SECRET` | Google (`AUTH_GOOGLE_SECRET`) |
| `DISCORD_CLIENT_ID` | Discord sign-in, and the [Discord link](../features/discord.md). Optional for sign-in; both Discord vars are required to register the provider. A plain value in `apphosting.yaml` |
| `DISCORD_CLIENT_SECRET` | Discord (secret `discord-client-secret`) |
| `GITHUB_TOKEN` | Optional. Lets the judging [repo check](../judging/repo-check.md) read repos at 5000 requests an hour instead of 60. Needs no scopes for public repos. |

## Email

| Variable | Default / notes |
| --- | --- |
| `EMAIL_SERVER_HOST` | SMTP host |
| `EMAIL_SERVER_PORT` | `587` |
| `EMAIL_SERVER_USER` | SMTP username |
| `EMAIL_SERVER_PASSWORD` | Secret |
| `EMAIL_FROM` | From address; must be verified with the provider |
| `EMAIL_MAX_CONNECTIONS` | `5` |
| `EMAIL_MAX_MESSAGES` | `100` |

## Stripe

| Variable | Notes |
| --- | --- |
| `STRIPE_SECRET_KEY` | Server |
| `NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY` | Browser Payment Element |
| `STRIPE_WEBHOOK_SECRET` | Webhook signature |
| `STRIPE_MOCK_MODE` | Test helper; listed in Turbo `globalEnv` |

## Database pool

| Variable | Default |
| --- | --- |
| `DB_POOL_MAX` | `20` |
| `DB_CONNECTION_TIMEOUT_MS` | `3000` |

## Resume book

| Variable | Default / notes |
| --- | --- |
| `RESUME_BUCKET` | Cloud Storage bucket holding resume PDFs (App Hosting sets `dsgt-resumes`). Unset means uploads return 503 rather than failing obscurely. Credentials are ADC — the runtime service account needs `roles/storage.objectAdmin`. See [Resume book](../resume-book.md) |
| `BOOTCAMP_BUCKET` | Cloud Storage bucket holding bootcamp workshop ZIPs (App Hosting sets `dsgt-bootcamp`). Unset means uploads and downloads return 503. Same ADC and same `roles/storage.objectAdmin` as above. Downloads are proxied and gated on the caller's bootcamp term, so the bucket keeps public access prevention on |

## Judging schedule

| Variable | Default / notes |
| --- | --- |
| `JUDGING_CPSAT_URL` | Address of the CP-SAT service (`packages/api/scripts/judging-schedule/server.py` on Cloud Run, no path), for hosts with no Python of their own. Set, the runner posts the problem there with a Google identity token for that address (so the host needs a Google metadata server, and its service account needs `roles/run.invoker` on the service) and the three uses below work through it. It wins over `JUDGING_CPSAT_PYTHON` when both are set. Must be `https`, or `http` on localhost, which gets no token; anything else is ignored. Left commented out in `apphosting.yaml` until the service is deployed (see [Deploy the CP-SAT service](../judging/scheduler.md#deploy-the-cp-sat-service)): a URL that points nowhere makes every fallback wait out its timeout |
| `JUDGING_CPSAT_PYTHON` | A Python with OR-Tools (`python3` or a path), to run `cpsat.py` on this server itself. Set (or `JUDGING_CPSAT_URL` is), the planner runs CP-SAT as the backup (`judging.schedule.solveCpsat`, one request after `judging.schedule.preview` finds no schedule), the schedule section can run it longer, and `judging.schedule.assignJudges` uses it to pick judges. Neither set means preview has no backup, CP-SAT is download, run on a laptop, upload, and the app assigns judges itself. Production does not set this: App Hosting installs no Python or OR-Tools, so it uses `JUDGING_CPSAT_URL` |
| `JUDGING_CPSAT_SCRIPT` | Path to `cpsat.py`. Default: found by walking up from the working directory |

## Security / proxy

| Variable | Default / notes |
| --- | --- |
| `TRUSTED_PROXY_HOPS` | App Hosting sets `2` (Google's front end, then the App Hosting hop in front of Cloud Run; the production log shows 3 entries). Increment if a CDN is added. Process logs `[Security] x-forwarded-for has N entries` at startup; hops should be `entries - 1` |
| `DDOS_MAX_REQUESTS_PER_MINUTE` | App Hosting `20000` |
| `DDOS_SUSPICIOUS_THRESHOLD` | `14000` |
| `DDOS_BLOCK_DURATION_MS` | `30000` |
| `DDOS_BURST_THRESHOLD` | `3000` |
| `DDOS_BURST_WINDOW_MS` | Code default if unset |
| `DDOS_CLEANUP_INTERVAL_MS` | Code default if unset |
| `CSP_ENFORCE` | `true` makes the CSP enforcing; unset it is Report-Only. Read at BUILD (headers are baked into the routes manifest), so `apphosting.yaml` sets it for BUILD and RUNTIME. Production sets it |
| `CRON_SECRET` | Bearer token for `POST /api/cron/application-reminders`. Unset, the route answers 404 and no reminder is sent. App Hosting secret `CRON_SECRET`, RUNTIME only, and the same value as in the Cloud Scheduler job's Authorization header. See [Hackathons: Reminder setup](../features/hackathons.md#reminder-setup) |

## Shared Redis

Optional. Both of the first two unset (local dev, tests, CI, previews) keeps the in-memory behaviour; importing the client never throws.

| Variable | Notes |
| --- | --- |
| `UPSTASH_REDIS_REST_URL` | Upstash REST endpoint. App Hosting secret `upstash-redis-rest-url`, RUNTIME only |
| `UPSTASH_REDIS_REST_TOKEN` | Upstash REST token. Secret `upstash-redis-rest-token`, RUNTIME only |
| `CACHE_PREFIX` | Key prefix. Default: Cloud Run `K_SERVICE` (one per backend), then `NODE_ENV`. Keys are `query:<prefix>:...`, so a preview and production never share keys even on one database |
| `UPSTASH_REDIS_FROM` | ISO time. Before it, nothing is sent to Redis and every instance stays in-memory; checked per call, so running instances switch on time. Unset means now; a value that does not parse keeps Redis off. `apphosting.yaml` sets it to Hacklytics 2027 check-in, `2027-02-26T17:00:00-05:00` |

Setup, once:

1. Create a database at console.upstash.com: Redis, **Regional**, region `us-east-1` (nearest to App Hosting in `us-east4`), TLS on. The free tier is enough to start; the cache poll costs about 43,000 commands a day per instance that stays up.
2. Copy its REST URL and REST token (the REST ones, not the `redis://` URL).
3. `firebase apphosting:secrets:set upstash-redis-rest-url` and `firebase apphosting:secrets:set upstash-redis-rest-token`. Answer yes when asked to grant the backend access, which is what lets the rollout read them.
4. Uncomment the two `UPSTASH_REDIS_REST_*` entries in `apphosting.yaml`. They stay commented until the secrets exist, because a reference to a missing secret breaks the rollout.
5. Roll out. `curl https://datasciencegt.org/api/ping` reports `"cache":"memory"` until `UPSTASH_REDIS_FROM`, then `"cache":"redis"`.

See [Architecture: Caching](../architecture.md#caching) for what is shared and what happens when Redis is down.

## Runtime (App Hosting)

| Variable | Value |
| --- | --- |
| `PORT` | `8080` |
| `HOSTNAME` | `0.0.0.0` |
| `NODE_ENV` | `production` |

`gcp-setup.md` mentions `RESEND_API_KEY`; the mailer in this repo uses SMTP (`EMAIL_SERVER_*`), not Resend.

## Local files

`.env.example` lists every variable with local defaults (Postgres and Mailpit from `docker/compose.local.yml`, Stripe mock mode, no buckets). `pnpm local:up` copies it to `.env` and `sites/mainweb/.env.local`. `ALLOW_NON_LOCAL_SERVICES` and `LOCAL_DB_PORT` / `LOCAL_SMTP_PORT` / `LOCAL_MAILPIT_PORT` are read only by the local tooling; see [Getting started](../getting-started.md).

`drizzle.config.ts` loads **root** `.env` via dotenv. Next.js also loads `sites/mainweb/.env.local`. Keep `DATABASE_URL` consistent in both if you use both files.
