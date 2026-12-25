# GCP setup

Access to the `dsgt-website` project, for deploys and secrets. Local development needs none of this: see [Getting started](../getting-started.md).

## Install

- [Google Cloud CLI](https://cloud.google.com/sdk/docs/install)
- Firebase CLI: `npm install -g firebase-tools`

## Log in

With a Google account that has access to `dsgt-website`:

```bash
gcloud auth login
gcloud auth application-default login
firebase login
gcloud config set project dsgt-website
firebase use dsgt-website
```

## Read a secret

Secrets live in Secret Manager. You need the `Secret Manager Secret Accessor` role.

```bash
gcloud secrets versions access latest --secret=<NAME> --project=dsgt-website
```

Do not copy production values into local env files.

Which secrets each service uses: [Deployment](./deployment.md) and [Environment variables](./environment.md).
