# `@query/core`

Values that every Data Science at Georgia Tech workspace shares: the site origin, the organisation's identity, and time units. No runtime dependencies. ESM only.

It is part of the [query](https://github.com/DataScience-GT/query) monorepo.

## Entries

### `@query/core`

Touches no Node API, so a browser bundle, an edge runtime or a static site build can import it.

| Module | Exports |
| --- | --- |
| site | `SITE_ORIGIN` |
| identity | `ORG_NAME`, `ORG_NAME_SPOKEN`, `ORG_SHORT`, `ORG_TAGLINE`, `VERIFIED_MEMBERS_LABEL`, `CONTACT_EMAIL`, `NOREPLY_EMAIL`, `SOCIAL_LINKS`, `HACKLYTICS_URL`, `MLH_CODE_OF_CONDUCT_URL` |
| time | `VENUE_TZ`, `MINUTE`, `HOUR`, `DAY`, `SELF_CHECK_IN_LEAD_MS`, `STATUS_BUCKET_MS` |
| bloom | `BLOOM_TINTS`, `BloomTint` |

```ts
import { ORG_NAME, SITE_ORIGIN, DAY } from "@query/core";
```

### `@query/core/server`

Server only. `siteOrigin()` reads `process.env.NEXTAUTH_URL` and `AUTH_URL`. Do not import it from a browser bundle.

```ts
import { siteOrigin } from "@query/core/server";
```

## Building

`pnpm --filter @query/core build` compiles `src/` to `dist/` as ESM with `.d.ts` files. In the monorepo, `exports` point at `src/`. `publishConfig` swaps `exports`, `main` and `types` to `dist/` when the package is packed or published.

## License

Apache License 2.0. See [LICENSE](./LICENSE).
