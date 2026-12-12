# `@query/core`

The values every workspace shares: where the site lives, who the organisation is, and the time units and zone the portal reasons in. Package: `packages/core`.

It has no runtime dependencies and imports no other workspace, so any layer can depend on it, including the static event sites. `turbo.json` tags it `core` and denies it every other layer, which `pnpm turbo boundaries` enforces.

## Modules

| File | Exports |
| --- | --- |
| `src/site.ts` | `SITE_ORIGIN`, the production origin |
| `src/identity.ts` | `ORG_NAME`, `ORG_NAME_SPOKEN`, `ORG_TAGLINE`, `CONTACT_EMAIL`, `NOREPLY_EMAIL`, `SOCIAL_LINKS` |
| `src/time.ts` | `VENUE_TZ`, `MINUTE`, `HOUR`, `DAY`, `SELF_CHECK_IN_LEAD_MS`, `STATUS_BUCKET_MINUTES`, `STATUS_BUCKET_MS` |
| `src/server.ts` | `siteOrigin()` and `configuredSiteOrigin()`, imported as `@query/core/server` |

The default entry, `@query/core`, is pure data. It touches no Node API, so a browser bundle or an Astro build can import it. `@query/core/server` reads `process.env.NEXTAUTH_URL` and `AUTH_URL`, and only server code imports it.

## What stays in mainweb

Values that describe a database column live in `sites/mainweb/lib/db-constants.ts`: the hackathon and participant status, shirt size, level of study and volunteer lists that the portal's forms and filters are built from. The Go service checks the same values in the `buf.validate` `in:` lists of the protos (for example `packages/contract/proto/query/v1/hackathon.proto` and `hackathon_admin.proto`), so a list changes in both places.

## Adding a value

Put a value here when two workspaces need it, instead of typing it again where it is used. A value that only one workspace reads stays in that workspace.

## Where it is not used

`tooling/scripts/src/uptime-probe.ts` keeps its own `DAY_MS` and the production URL. The uptime workflow runs it with plain Node and no install step, so it cannot resolve a workspace package.
