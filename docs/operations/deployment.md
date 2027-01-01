# Deployment

| Surface | Platform | Deploys when |
| --- | --- | --- |
| Web app (`apps/web`) | Firebase App Hosting | `main` updates |
| Go backend (`apps/api`) | Cloud Run | `deploy-backend` in [`ci.yml`](../../.github/workflows/ci.yml) |
| Hacklytics site (`apps/hacklytics-2027`) | Firebase Hosting | `deploy-hacklytics` in `ci.yml` |

GCP project: `dsgt-website`.

## Web app (Firebase App Hosting)

Config: [`apphosting.yaml`](../../apphosting.yaml). Node 24, Next standalone output, concurrency 80, 2 CPU, 1024 MiB, 0 to 10 instances.

The build runs `pnpm install --frozen-lockfile` and `turbo build --filter=web`, then copies the static files into the standalone tree. It runs `node apps/web/.next/standalone/apps/web/server.js`.

- The web app has no `DATABASE_URL` and never touches the database. Schema changes are applied by `deploy-backend`.
- `next build` cannot reach the Go service, so the pages that need it render per request ([Public routes](../apps/web.md#public-routes)).
- Without `BACKEND_URL`, every route that forwards to Go answers "Backend unavailable".

Secrets come from Secret Manager. Grant the App Hosting backend access once per secret:

```bash
firebase apphosting:secrets:grantaccess AUTH_SECRET --backend query
```

## Go backend — Cloud Run

| | |
| --- | --- |
| Service | `query-backend`, `us-east4` |
| Address | `https://query-backend-672446353769.us-east4.run.app`, set as `BACKEND_URL` in `apphosting.yaml` |
| Size | 1 CPU, 512 MiB, concurrency 80, 0 to 10 instances, 300 s request timeout |
| Image | `us-east4-docker.pkg.dev/dsgt-website/query/backend:<commit sha>`, from `apps/api/Dockerfile` (`/server` and `/queryctl`) |
| Database | Neon (`DATABASE_URL`). Only this service connects to it |

### Access

- The service is private (`--no-allow-unauthenticated`). Go trusts the identity headers the web app sets, so a public service would let anyone set them.
- Only the App Hosting runtime account (`firebase-app-hosting-compute@`) has `roles/run.invoker`.
- Project owners, editors and the default compute account still pass Cloud Run's check. Go answers them 403 unless the token is from `BACKEND_ALLOWED_CALLER` ([Caller check](./security.md#caller-check)). Unset, Go refuses everything but `/healthz*`.

### Runtime account

`query-backend@dsgt-website.iam.gserviceaccount.com` (`RUNTIME_SA` in `ci.yml`) has only:

- `roles/secretmanager.secretAccessor` on `AUTH_SECRET`, `CRON_SECRET`, `DATABASE_URL`, `discord-client-secret`, `discord-bot-token`, `EMAIL_SERVER_PASSWORD` and `METRICS_TOKEN`
- `roles/storage.objectAdmin` on `gs://dsgt-resumes` and `gs://dsgt-bootcamp`

Do not make it an invoker of the service. Otherwise a bug in Go could call itself as the web app.

### Deploys

A push to `main` deploys after `verify` passes, if `apps/api` or `ci.yml` changed since the previous `main` run, or that run did not pass. PRs and `dev` never deploy.

To redeploy unchanged code (for example after adding a secret version), open the newest CI/CD run on `main` and choose "Re-run all jobs". Re-running an older run puts its older backend live until the next backend change.

The job builds and pushes the image, runs `queryctl migrate up` as the Cloud Run job `query-migrate`, then deploys the service. A failed migration leaves the service untouched. The old revision keeps serving during the migration, so every migration must be safe for the live code ([Schema changes](../contributing.md#schema-changes)). Two deploys never run at once.

GitHub signs in with Workload Identity Federation; no JSON key exists. The job reads the repository variables `GCP_WORKLOAD_IDENTITY_PROVIDER` and `GCP_DEPLOY_SERVICE_ACCOUNT`. The provider accepts only `ci.yml` on `main` of `DataScience-GT/query`.

### Environment

The `Deploy the service` step of `ci.yml` sets the whole configuration on every deploy, so a value set by hand on the service is dropped. Secrets come from Secret Manager (`latest`).

| Kind | Names |
| --- | --- |
| Secrets | `DATABASE_URL`, `AUTH_SECRET` (also as `NEXTAUTH_SECRET`), `CRON_SECRET`, `METRICS_TOKEN`, `DISCORD_CLIENT_SECRET` (secret `discord-client-secret`), `DISCORD_BOT_TOKEN` (secret `discord-bot-token`), `EMAIL_SERVER_PASSWORD` |
| Values | `AUTH_URL`, `NEXTAUTH_URL`, `BACKEND_ALLOWED_CALLER`, `BOOTCAMP_BUCKET`, `RESUME_BUCKET`, `DISCORD_CLIENT_ID`, `DISCORD_INVITE_URL`, `DISCORD_GUILD_ID`, `DISCORD_ROLE_IDS`, `EMAIL_SERVER_HOST`, `EMAIL_SERVER_PORT`, `EMAIL_SERVER_USER`, `EMAIL_FROM`, `UPSTASH_REDIS_FROM`, `DDOS_BURST_THRESHOLD`, `DDOS_MAX_REQUESTS_PER_MINUTE`, `DDOS_SUSPICIOUS_THRESHOLD`, `DDOS_BLOCK_DURATION_MS` |
| Optional, not set | `UPSTASH_REDIS_REST_URL`, `UPSTASH_REDIS_REST_TOKEN`, `GITHUB_TOKEN`, `JUDGING_CPSAT_URL` (and `JUDGING_CPSAT_PYTHON`, `JUDGING_CPSAT_SCRIPT`), `CACHE_PREFIX`, [`PHOTO_BUCKET`](#profile-photo-bucket) |
| Defaults | `EMAIL_MAX_CONNECTIONS`, `EMAIL_MAX_MESSAGES`, `DB_POOL_*`. Cloud Run sets `PORT` and `K_SERVICE` |

- Add an optional setting to the deploy step, not to the service.
- Create a secret before referring to it: a reference to a missing secret fails the deploy.
- `apphosting.yaml` holds the web app's list. A name both read (auth, Discord, SMTP) must match in both.
- Payments were removed. If it is not done yet: deactivate the Stripe payment links and products, cancel open payment intents and disable the webhook endpoint. Delete the `STRIPE_*` secrets only once you no longer want to roll back to a revision that uses them. After migration `00017_drop_unused_tables`, payment features no longer work on a rollback to a revision older than v4.7.1.

### Profile photo bucket

Until this is done, uploaded photos stay in the database. Do it only once the web app and this service both run code that has `/api/photo`.

1. Create a private bucket and let the runtime account use it. Use a new one, not the resume or bootcamp bucket.

   ```bash
   gcloud storage buckets create gs://<bucket> --project dsgt-website --location us-east4 \
     --uniform-bucket-level-access --public-access-prevention --soft-delete-duration=0
   gcloud storage buckets add-iam-policy-binding gs://<bucket> \
     --member serviceAccount:query-backend@dsgt-website.iam.gserviceaccount.com --role roles/storage.objectAdmin
   ```

2. Add `PHOTO_BUCKET=<bucket>` to `env_vars` in the `Deploy the service` step of `ci.yml`, and merge to `main`. New uploads now go to the bucket.
3. Move the photos already in the database. The first run only counts them:

   ```bash
   IMAGE=$(gcloud run services describe query-backend --project dsgt-website --region us-east4 \
     --format 'value(spec.template.spec.containers[0].image)')
   gcloud run jobs deploy query-move-photos --project dsgt-website --region us-east4 --image "$IMAGE" \
     --service-account query-backend@dsgt-website.iam.gserviceaccount.com \
     --command /queryctl --args move-photos \
     --set-secrets DATABASE_URL=DATABASE_URL:latest --set-env-vars PHOTO_BUCKET=<bucket> \
     --max-retries 0 --task-timeout 15m
   gcloud run jobs execute query-move-photos --project dsgt-website --region us-east4 --wait
   ```

   Read the count in the job's log. To move them, run both commands again with `--args move-photos,--apply`. It is safe to repeat, and a photo someone replaces meanwhile is kept. A photo over 2 MiB is skipped and stays in the database.

Rolling either app back to before `/api/photo` breaks uploaded photos until it is rolled forward again.

### Roll back

```bash
gcloud run services update-traffic query-backend --project dsgt-website --region us-east4 --to-revisions <revision>=100
```

This does not undo a migration.

### Check the service

Use `/healthz/db`. Cloud Run's front end reserves `/healthz` and answers it with its own 404, so the request never reaches Go. `/healthz/db` reads the database and caches its answer for 15 seconds. Your account needs `run.routes.invoke`.

```bash
URL=https://query-backend-672446353769.us-east4.run.app
curl -s -H "Authorization: Bearer $(gcloud auth print-identity-token)" "$URL/healthz/db"   # ok
curl -s -o /dev/null -w '%{http_code}\n' "$URL/healthz/db"                                  # 403
```

### A failed index build

A cancelled `CREATE INDEX CONCURRENTLY` leaves an invalid index that a rerun skips. Find it, drop it, then run `queryctl migrate up` again:

```sql
SELECT indexrelid::regclass FROM pg_index WHERE NOT indisvalid;
DROP INDEX CONCURRENTLY <name>;
```

### A database goose has not recorded

`queryctl migrate up` refuses a database whose schema goose did not build, such as a restore of an old `drizzle-kit push` database. `queryctl migrate adopt` compares its columns, constraints, indexes and enums with `00001_baseline.sql`. It records the baseline only if they match, and otherwise prints the differences. It builds a scratch database on the same server, so the role must be able to create one. Try it on a Neon branch first:

```bash
neonctl branches create --project-id <project> --name adopt-test
cd apps/api
export DATABASE_URL=$(neonctl connection-string adopt-test --project-id <project>)
go run ./cmd/queryctl migrate adopt
go run ./cmd/queryctl migrate up
neonctl branches delete adopt-test --project-id <project>
```

### One-time owner setup

These already exist. Use the commands to rebuild them, from a shell with `gcloud` and `gh` logged in as an owner.

```bash
PROJECT=dsgt-website
PROJECT_NUMBER=672446353769
REGION=us-east4
REPO=DataScience-GT/query
RUNTIME_SA=query-backend@dsgt-website.iam.gserviceaccount.com
APPHOSTING_SA=firebase-app-hosting-compute@dsgt-website.iam.gserviceaccount.com
DEPLOY_SA=query-deploy@dsgt-website.iam.gserviceaccount.com

# 1. APIs. If gcloud says the Service Usage API is disabled, accept its offer to enable it.
gcloud services enable run.googleapis.com artifactregistry.googleapis.com \
  iamcredentials.googleapis.com sts.googleapis.com --project $PROJECT

# 2. Image repository.
gcloud artifacts repositories create query --project $PROJECT \
  --location $REGION --repository-format docker --description "query images"

# 3. Runtime account: only its secrets and buckets, never an invoker of the service.
gcloud iam service-accounts create query-backend --project $PROJECT \
  --display-name "query-backend runtime"
for secret in AUTH_SECRET CRON_SECRET DATABASE_URL discord-client-secret \
    discord-bot-token EMAIL_SERVER_PASSWORD METRICS_TOKEN; do
  gcloud secrets add-iam-policy-binding $secret --project $PROJECT \
    --member serviceAccount:$RUNTIME_SA --role roles/secretmanager.secretAccessor
done
for bucket in dsgt-resumes dsgt-bootcamp; do
  gcloud storage buckets add-iam-policy-binding gs://$bucket \
    --member serviceAccount:$RUNTIME_SA --role roles/storage.objectAdmin
done

# 4. Deploy account: run services and jobs, push to this repository, act as the runtime account.
gcloud iam service-accounts create query-deploy --project $PROJECT \
  --display-name "query CI deploy"
gcloud projects add-iam-policy-binding $PROJECT \
  --member serviceAccount:$DEPLOY_SA --role roles/run.admin --condition=None
gcloud artifacts repositories add-iam-policy-binding query --project $PROJECT \
  --location $REGION --member serviceAccount:$DEPLOY_SA \
  --role roles/artifactregistry.writer
gcloud iam service-accounts add-iam-policy-binding $RUNTIME_SA --project $PROJECT \
  --member serviceAccount:$DEPLOY_SA --role roles/iam.serviceAccountUser

# 5. Workload Identity Federation. Only ci.yml on main of this repository may use it.
#    The repository is matched by numeric ID, so a re-created repository gets nothing.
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

# 6. Repository variables (not secrets).
gh variable set GCP_WORKLOAD_IDENTITY_PROVIDER --repo $REPO \
  --body "projects/$PROJECT_NUMBER/locations/global/workloadIdentityPools/github/providers/query-repo"
gh variable set GCP_DEPLOY_SERVICE_ACCOUNT --repo $REPO --body "$DEPLOY_SA"

# 7. Let the web app call the service. Run once the service exists.
gcloud run services add-iam-policy-binding query-backend \
  --project $PROJECT --region $REGION \
  --member serviceAccount:$APPHOSTING_SA --role roles/run.invoker
```

## Hacklytics site (Firebase Hosting)

Config: [`firebase.json`](../../firebase.json), [`.firebaserc`](../../.firebaserc). Target `hacklytics`, public directory `apps/hacklytics-2027/out`.

- A push to `main` that changed Hacklytics files deploys the CI build to the live channel.
- PRs from this repository get preview channels `pr-<number>`.
- Both use the `FIREBASE_SERVICE_ACCOUNT_DSGT_WEBSITE` GitHub secret.

## First production admin

Sign in once, then insert an `admin` row with `role = 'super_admin'` and `is_active = true` for your `user_id`. Appoint further staff at `/admin/staff`.
