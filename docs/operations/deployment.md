# Deployment

Three surfaces: the main website (Firebase App Hosting), the Go backend it forwards to (Cloud Run) and the Hacklytics site (Firebase Hosting).

## Main website — Firebase App Hosting

Config: [`apphosting.yaml`](../../apphosting.yaml) at the repo root.

| | |
| --- | --- |
| App | `apps/web` (workspace `web`) |
| Runtime | Node 24 |
| Output | Next standalone (`apps/web/.next/standalone/apps/web/server.js`) |
| Concurrency | 80 |
| CPU / memory | 2 / 1024 MiB |
| Instances | 0–10 |
| GCP project | `dsgt-website` |

Build command (abbreviated):

1. `pnpm install`
2. `pnpm turbo run build --filter=web`
3. Copy `.next/static` (and `public` if present) into the standalone tree

The build does not touch the database schema. The goose migrations in `apps/api/db/migrations` own it, and the `deploy-backend` job applies them before each Go deploy ([Go backend — Cloud Run](#go-backend--cloud-run)). It needs no database: mainweb never connects to one, and `apphosting.yaml` gives it no `DATABASE_URL`. The public pages that prerender (the home page, `/events`, `/projects`, `/bootcamp`) call the Go service, which `next build` cannot reach (a build has no identity token for it), so they render their empty state at build and fill in at their first revalidation ([Public routes](../apps/web.md#public-routes)).

Run: `node apps/web/.next/standalone/apps/web/server.js`

Secrets are GCP Secret Manager. Grant the App Hosting backend access once per secret, e.g. `firebase apphosting:secrets:grantaccess AUTH_SECRET --backend query`.

Env mapping (names only) is in `apphosting.yaml`: `AUTH_SECRET` (also copied to `NEXTAUTH_SECRET`), Google/Discord OAuth, SMTP, `TRUSTED_PROXY_HOPS=2`, `BACKEND_URL` (the Go service's address; without it the routes that forward to Go answer "Backend unavailable").

## Go backend — Cloud Run

Code: `apps/api`. Config: the `deploy-backend` job in [`ci.yml`](../../.github/workflows/ci.yml).

| | |
| --- | --- |
| Service | `query-backend`, Cloud Run, `us-east4`, project `dsgt-website` |
| Address | `https://query-backend-672446353769.us-east4.run.app` (the deterministic URL: name, project number, region). mainweb reads it from `BACKEND_URL` in `apphosting.yaml` |
| Access | Private (`--no-allow-unauthenticated`). Go trusts the identity headers mainweb sets (session, judge guest, client IP), so a public service would let anyone set them. Only the App Hosting runtime service account (`firebase-app-hosting-compute@`, the account mainweb runs as) holds `roles/run.invoker`; mainweb sends a Google identity token in `X-Serverless-Authorization`. Project-level `roles/owner` and `roles/editor` (and the default compute account) still carry `run.routes.invoke`, so Cloud Run admits them; Go refuses them with 403 because the token's `sub` (the account's unique ID) is not `BACKEND_ALLOWED_CALLER` (`docs/operations/security.md`, Caller check). Set that variable on the service before or with the first deploy that has this code: unset, Go refuses everything but `/healthz*` |
| Runs as | `query-backend@dsgt-website.iam.gserviceaccount.com`, an account of its own (created and switched to on 2026-12-12 with `gcloud run services update --service-account`; live from revision `query-backend-00004`). It has `roles/secretmanager.secretAccessor` on the nine secrets listed under Environment below (`AUTH_SECRET`, `CRON_SECRET`, `DATABASE_URL`, `discord-client-secret`, `EMAIL_SERVER_PASSWORD`, `METRICS_TOKEN`, `STRIPE_SECRET_KEY`, `NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY`, `STRIPE_WEBHOOK_SECRET`) and `roles/storage.objectAdmin` on `gs://dsgt-resumes` and `gs://dsgt-bootcamp`, and nothing else. It is deliberately not an invoker of the service: the account Go runs as must not be able to mint a token that Go accepts, so a bug in Go cannot call itself as mainweb. `ci.yml` `RUNTIME_SA` names it, so every deploy keeps it |
| Size | 1 CPU, 512 MiB, concurrency 80, 0 to 10 instances, 300 s request timeout |
| Image | `us-east4-docker.pkg.dev/dsgt-website/query/backend:<commit sha>`, built from `apps/api/Dockerfile`. It holds `/server` (the entrypoint) and `/queryctl` |
| Database | Neon (`DATABASE_URL`). Only this service connects to it: mainweb holds no database credential |

### What deploys it, and when

A push to `main` runs `deploy-backend` once `verify` passes. Pull requests and `dev` never deploy it. The job, in order:

1. Build and push the image, tagged with the commit sha.
2. Run `queryctl migrate up` as the Cloud Run job `query-migrate`, from that image, with `DATABASE_URL` read from Secret Manager (so the connection string never reaches GitHub). If it fails, the job stops and the service is not touched.
3. `gcloud run deploy query-backend` with the image.

Migrations run before the service, so new code never starts on the old schema. The old revision keeps serving while a migration runs, so write each migration to be safe for the code that is still live: add a column, ship the code, drop the old one in a later release. Two pushes to `main` never deploy at once; the second waits.

The schema now belongs to the goose migrations in `apps/api/db/migrations` (`queryctl migrate status` lists them), not to `drizzle-kit push`. A schema change is a new migration there.

`00002_indexes.sql` is the first one after the baseline: it adds two indexes the Go queries need and drops three the baseline carried that they do not use, all `CONCURRENTLY`, so it takes no lock that blocks the app. It raises `lock_timeout` to 2 minutes for its own run (a concurrent build waits for older transactions, and the 3s default cancels it) and restores 3s at the end. A cancelled build leaves an invalid index that a rerun would skip: `SELECT indexrelid::regclass FROM pg_index WHERE NOT indisvalid;`, `DROP INDEX CONCURRENTLY` it, then `queryctl migrate up` again. Goose is the only thing that creates or drops indexes.

`00003_payment_grant.sql` adds `payment_grant`, one row per payment whose grant passes a `PaymentID`. The PaymentIntent webhook, the confirm call, reconcile, and verified-email linking (`LinkPaidPaymentByVerifiedEmail`: sign-in, verify-email and `queryctl link-payments`) each try the insert, and the primary key lets only one succeed. Checkout-session webhook grants, mock checkout and the other linking RPCs (`AttemptAutoLink`, `LinkAccount`, `LinkPaymentToUser`) do not claim a row, so a missing row does not mean a payment (including a linked payment) was never granted. It is expand-only: a new table, no backfill. Payments granted before it have no row.

Google credentials come from Workload Identity Federation: GitHub's OIDC token for the run is traded for the deploy service account's short-lived credential, so no JSON key exists. The job reads two repository variables, `GCP_WORKLOAD_IDENTITY_PROVIDER` and `GCP_DEPLOY_SERVICE_ACCOUNT`. The provider accepts only the `main` branch of `DataScience-GT/query`, so a pull request or a feature branch cannot deploy.

### Environment

Names only. The `Deploy the service` step of `ci.yml` is where they are set, and it replaces the service's whole configuration each time. The service's list is its own: `apphosting.yaml` holds only what mainweb reads, so Stripe, the database, the buckets, the flood limits and the metrics and cron secrets are set here and nowhere else. A name that both read (the auth, Discord and SMTP settings) takes the same value in both.

| Kind | Names |
| --- | --- |
| Secrets (Secret Manager, `latest`) | `DATABASE_URL`, `AUTH_SECRET` (also as `NEXTAUTH_SECRET`), `CRON_SECRET`, `METRICS_TOKEN`, `STRIPE_SECRET_KEY`, `NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY`, `STRIPE_WEBHOOK_SECRET`, `DISCORD_CLIENT_SECRET` (secret `discord-client-secret`), `EMAIL_SERVER_PASSWORD` |
| Values | `AUTH_URL`, `NEXTAUTH_URL`, `BOOTCAMP_BUCKET`, `RESUME_BUCKET`, `DISCORD_CLIENT_ID`, `DISCORD_INVITE_URL`, `EMAIL_SERVER_HOST`, `EMAIL_SERVER_PORT`, `EMAIL_SERVER_USER`, `EMAIL_FROM`, `UPSTASH_REDIS_FROM`, `DDOS_BURST_THRESHOLD`, `DDOS_MAX_REQUESTS_PER_MINUTE`, `DDOS_SUSPICIOUS_THRESHOLD`, `DDOS_BLOCK_DURATION_MS` |
| Optional, not set | `UPSTASH_REDIS_REST_URL`, `UPSTASH_REDIS_REST_TOKEN`, `GITHUB_TOKEN`, `JUDGING_CPSAT_URL` (and `JUDGING_CPSAT_PYTHON`, `JUDGING_CPSAT_SCRIPT`), `CACHE_PREFIX`. These are settings of the Go service only. Add each to this step when you want it: a value set on the service by hand is dropped by the next deploy. Turning Redis on needs both `UPSTASH_REDIS_REST_*` secrets to exist first, because a reference to a missing secret fails the deploy |
| Defaults | `EMAIL_MAX_CONNECTIONS`, `EMAIL_MAX_MESSAGES`, `DB_POOL_*`, `STRIPE_MOCK_MODE` (honoured only when `AUTH_URL` is `http://`). Cloud Run sets `PORT` and `K_SERVICE` |

mainweb's list lives in `apphosting.yaml` and the Go service's in `ci.yml`. When you change a name both read, change both.

### One-time owner setup

The Artifact Registry repository `query`, the `query-backend` runtime account and the `roles/run.invoker` grant already exist (they came with the first deploy and the 2026-12-12 account switch, below). The deploy account, the workload identity pool and the two repository variables have to exist before the first `deploy-backend` run: without them its first step fails. The commands, from any shell with `gcloud` and `gh` logged in as an owner:

```bash
PROJECT=dsgt-website
PROJECT_NUMBER=672446353769
REGION=us-east4
REPO=DataScience-GT/query
RUNTIME_SA=query-backend@dsgt-website.iam.gserviceaccount.com
APPHOSTING_SA=firebase-app-hosting-compute@dsgt-website.iam.gserviceaccount.com
DEPLOY_SA=query-deploy@dsgt-website.iam.gserviceaccount.com

# 1. APIs. If gcloud says the Service Usage API is disabled (it is on this
#    project, see ci.yml), answer yes when it offers to enable it.
gcloud services enable run.googleapis.com artifactregistry.googleapis.com \
  iamcredentials.googleapis.com sts.googleapis.com --project $PROJECT

# 2. The Docker repository the images go to. Already applied.
gcloud artifacts repositories create query --project $PROJECT \
  --location $REGION --repository-format docker --description "query images"

# 3. The account the service runs as. Its own, not the App Hosting one: it
#    gets the secrets and buckets it reads and nothing else, and it is
#    deliberately NOT an invoker of the service, so a bug in Go cannot
#    mint a token Go accepts. Already applied.
gcloud iam service-accounts create query-backend --project $PROJECT \
  --display-name "query-backend runtime"
for secret in AUTH_SECRET CRON_SECRET DATABASE_URL discord-client-secret \
    EMAIL_SERVER_PASSWORD METRICS_TOKEN STRIPE_SECRET_KEY \
    NEXT_PUBLIC_STRIPE_PUBLISHABLE_KEY STRIPE_WEBHOOK_SECRET; do
  gcloud secrets add-iam-policy-binding $secret --project $PROJECT \
    --member serviceAccount:$RUNTIME_SA --role roles/secretmanager.secretAccessor
done
for bucket in dsgt-resumes dsgt-bootcamp; do
  gcloud storage buckets add-iam-policy-binding gs://$bucket \
    --member serviceAccount:$RUNTIME_SA --role roles/storage.objectAdmin
done

# 4. The account CI deploys as: run services and jobs, push images to this
#    repository only, and run them as the runtime account (the binding at
#    the end of this step is what lets it).
gcloud iam service-accounts create query-deploy --project $PROJECT \
  --display-name "query CI deploy"
gcloud projects add-iam-policy-binding $PROJECT \
  --member serviceAccount:$DEPLOY_SA --role roles/run.admin --condition=None
gcloud artifacts repositories add-iam-policy-binding query --project $PROJECT \
  --location $REGION --member serviceAccount:$DEPLOY_SA \
  --role roles/artifactregistry.writer
gcloud iam service-accounts add-iam-policy-binding $RUNTIME_SA --project $PROJECT \
  --member serviceAccount:$DEPLOY_SA --role roles/iam.serviceAccountUser

# 5. Workload Identity Federation: a pool, a GitHub OIDC provider that accepts
#    only ci.yml running on the main branch of this repository, and the right
#    for that identity to act as the deploy account. The repository is matched
#    by its numeric ID (1078405045), not its name, so a deleted and re-created
#    repository of the same name gets nothing. Applied 2026-12-13.
gcloud iam workload-identity-pools create github --project $PROJECT \
  --location global --display-name "GitHub Actions"
gcloud iam workload-identity-pools providers create-oidc query-repo \
  --project $PROJECT --location global --workload-identity-pool github \
  --display-name "DataScience-GT/query main" \
  --issuer-uri https://token.actions.githubusercontent.com \
  --attribute-mapping "google.subject=assertion.sub,attribute.repository_id=assertion.repository_id,attribute.ref=assertion.ref,attribute.workflow_ref=assertion.job_workflow_ref" \
  --attribute-condition "assertion.repository_id == '1078405045' && assertion.ref == 'refs/heads/main' && assertion.job_workflow_ref == '$REPO/.github/workflows/ci.yml@refs/heads/main'"
gcloud iam service-accounts add-iam-policy-binding $DEPLOY_SA --project $PROJECT \
  --role roles/iam.workloadIdentityUser \
  --member "principalSet://iam.googleapis.com/projects/$PROJECT_NUMBER/locations/global/workloadIdentityPools/github/attribute.repository_id/1078405045"

# 6. The two repository variables the job reads (variables, not secrets).
gh variable set GCP_WORKLOAD_IDENTITY_PROVIDER --repo $REPO \
  --body "projects/$PROJECT_NUMBER/locations/global/workloadIdentityPools/github/providers/query-repo"
gh variable set GCP_DEPLOY_SERVICE_ACCOUNT --repo $REPO --body "$DEPLOY_SA"

# 7. Let mainweb call the service, and nobody else: the App Hosting
#    account, not $RUNTIME_SA. Run once the service exists. Already applied.
gcloud run services add-iam-policy-binding query-backend \
  --project $PROJECT --region $REGION \
  --member serviceAccount:$APPHOSTING_SA --role roles/run.invoker
```

### First deploy

The service was first deployed by hand, before any pipeline run, so it was live and checked before mainweb pointed at it. The image was built from commit `151abc1e` and pushed as `us-east4-docker.pkg.dev/dsgt-website/query/backend:151abc1e`. `gcloud run deploy query-backend` created revision `query-backend-00001` with the size above, `--no-allow-unauthenticated`, the App Hosting runtime service account and the environment above. That account was then granted `roles/run.invoker` (step 7), and it is still the only invoker. On 2026-12-12 the service was moved to its own account with `gcloud run services update query-backend --service-account query-backend@dsgt-website.iam.gserviceaccount.com` (step 3 made it), which became revision `query-backend-00004`.

Checked with the owner's identity token, which needs `roles/run.invoker` too unless the owner is a project Owner:

```bash
URL=https://query-backend-672446353769.us-east4.run.app
TOKEN=$(gcloud auth print-identity-token)
curl -s -H "Authorization: Bearer $TOKEN" "$URL/healthz/db"          # ok
curl -s -o /dev/null -w '%{http_code}\n' "$URL/healthz/db"           # 403
```

Check `/healthz/db`, not `/healthz`: Cloud Run's front end reserves `/healthz` and answers it with its own 404 page, so the request never reaches Go. `/healthz/db` reads the database, and the answer is cached for 15 seconds. The `docker` job in CI still checks `/healthz`, which is right there: on localhost nothing sits in front of the container.

### Adopt the production database

Production's schema was built by `drizzle-kit push`, so goose has not recorded it. `queryctl migrate up` refuses such a database, which would stop the first `deploy-backend` run at its migration step. `queryctl migrate adopt` fixes that once: it builds a scratch database from the baseline (`00001_baseline.sql`) on the same server, compares columns, constraints, indexes and enums with the real one, and only when they are equal records the baseline in `public.goose_db_version`. On any difference it prints the lines (`-` only in the baseline, `+` only in the database) and records nothing. It needs a role that can create a database, as Neon's default owner role can. Run it before the first `deploy-backend` run, and test it on a Neon branch of production first:

```bash
# A copy of production's data and schema, from the Neon console or CLI.
neonctl branches create --project-id <project> --name adopt-test
cd apps/api
export DATABASE_URL=$(neonctl connection-string adopt-test --project-id <project>)
go run ./cmd/queryctl migrate adopt
go run ./cmd/queryctl migrate status
go run ./cmd/queryctl migrate up       # applies the migrations after the baseline
neonctl branches delete adopt-test --project-id <project>

# Then production, from apps/api at a commit with the corrected baseline (below).
# The URL goes from Secret Manager straight into the environment, never printed.
DATABASE_URL=$(gcloud secrets versions access latest --secret DATABASE_URL --project dsgt-website) \
  go run ./cmd/queryctl migrate adopt
```

Tested on 2026-12-13 against a schema-only dump of production restored on a local Postgres 18 (`pg_dump --schema-only --schema=public`, with Neon's internal `pg_attver` column options stripped). The first run refused on names only: production's constraints carry the `_fk`, `_unique` and `_pk` names of the older `drizzle-kit push` that built it, where the baseline had export's `_fkey`, `_key` and `_pkey`. Every definition matched. The baseline now uses production's names, and adopt, status and up then passed. An image built before that fix, such as `backend:151abc1e`, refuses production.

App Hosting builds of `main` do not touch the schema. They have no `DATABASE_URL` and do not run `drizzle-kit`. Run adopt once, before the first `deploy-backend` that expects goose to own the database. After `goose_db_version` records the baseline, a later push applies whatever is pending (`00002_indexes.sql`, `00003_payment_grant.sql`) and leaves the service alone if that migration fails.

### Release order

The Go backend is on `main` (it landed through `dev`). What is left is operational, not a merge:

1. The one-time setup so `deploy-backend` can authenticate, plus the invoker grant, if those are not already in place.
2. `queryctl migrate adopt` on production if `goose_db_version` does not yet record the baseline. Until then `migrate up` refuses the database and the job stops before it touches the service.
3. A push to `main` then runs `deploy-backend` (migrate, then redeploy Go) and the App Hosting build of mainweb, which has `BACKEND_URL`.

mainweb with `BACKEND_URL` set forwards the Stripe webhook, cron, judge activation and interest, Discord, bootcamp materials and `/api/rpc` to Go. Before Go is reachable and its schema adopted, those answer "Backend unavailable".

To roll Go back, send its traffic to the previous revision: `gcloud run services update-traffic query-backend --project dsgt-website --region us-east4 --to-revisions <revision>=100`. That does not undo a migration. A revision before `query-backend-00004` ran as the App Hosting account, so it keeps working only while that account still has the secret and bucket access it had then.

## Hacklytics — Firebase Hosting

Config: [`firebase.json`](../../firebase.json), [`.firebaserc`](../../.firebaserc).

| Hosting site / target | Public directory |
| --- | --- |
| `dsgt-website` | `apps/web/out` (legacy static path; **production mainweb is App Hosting**, not this) |
| target `hacklytics` | `apps/hacklytics-2027/out` |

Live deploys of Hacklytics: push to `main` runs `pnpm turbo run build --filter=hacklytics2027` then `FirebaseExtended/action-hosting-deploy` with `channelId: live` and `target: hacklytics`. Pull requests get preview channels `pr-<number>`.

Hacklytics 2026 is an archived site kept in the repo. Nothing here deploys it: `ci.yml` has no job for it and `firebase.json` has no target for it. The `verify` job does not build it either. See [Hacklytics 2026](../apps/hacklytics-2026.md#deploy).

Service account secret: `FIREBASE_SERVICE_ACCOUNT_DSGT_WEBSITE`.

## Local GCP access

See [GCP setup](./gcp-setup.md):

```bash
gcloud auth login
gcloud auth application-default login
firebase login
gcloud config set project dsgt-website
firebase use dsgt-website
```

`./scripts/sync-secrets.sh` is referenced there for pulling Secret Manager values into `.env.local`. If that script is not in the tree, copy secrets from Secret Manager manually or recreate the script.

## Docker

`.dockerignore` excludes git, `node_modules`, env files, markdown (except README), and Firebase metadata from an image build context. There is no root `Dockerfile` in the current tree; App Hosting builds from `apphosting.yaml`. The Go backend has its own, `apps/api/Dockerfile`, built with `apps/api` as the context (see [Go backend — Cloud Run](#go-backend--cloud-run)).

## First production admin

Sign in once, then insert an `admin` row with `role = 'super_admin'` and `is_active = true` for that `user_id`. Further staff are appointed from `/admin/staff`.
