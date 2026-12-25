# `@query/core`

Values that every workspace shares: the site origin, the organisation's identity, and time units. Package: `packages/core`.

It has no runtime dependencies and imports no other workspace, so any layer can use it, including the static event sites. `turbo.json` tags it `core` and denies it every other layer, which `pnpm turbo boundaries` enforces.

## Modules

| File | Exports |
| --- | --- |
| `src/site.ts` | `SITE_ORIGIN`, the production origin |
| `src/identity.ts` | `ORG_NAME`, `ORG_NAME_SPOKEN`, `ORG_SHORT`, `ORG_TAGLINE`, `VERIFIED_MEMBERS_LABEL`, `CONTACT_EMAIL`, `NOREPLY_EMAIL`, `SOCIAL_LINKS`, `HACKLYTICS_URL`, `MLH_CODE_OF_CONDUCT_URL` |
| `src/time.ts` | `VENUE_TZ`, `MINUTE`, `HOUR`, `DAY`, `SELF_CHECK_IN_LEAD_MS`, `STATUS_BUCKET_MS` |
| `src/bloom.ts` | `BLOOM_TINTS`, `BloomTint` |
| `src/server.ts` | `siteOrigin()`, imported as `@query/core/server` |

`@query/core` touches no Node API, so browser bundles and Astro builds can import it. `@query/core/server` reads `NEXTAUTH_URL` and `AUTH_URL`: import it only in server code.

## Adding a value

Put a value here only when two workspaces need it.

Lists that describe a database column stay in `apps/web/lib/db-constants.ts`: hackathon and participant status, shirt size, level of study and volunteer lists. The Go service checks the same values in the `buf.validate` `in:` lists of the protos (for example `packages/contract/proto/query/v1/hackathon.proto` and `hackathon_admin.proto`), so change a list in both places.

`tooling/scripts/src/uptime-probe.ts` keeps its own `DAY_MS` and production URL. The uptime workflow runs it with plain Node and no install step, so it cannot import a workspace package.
