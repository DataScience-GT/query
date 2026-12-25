# Hacklytics 2027 (`hacklytics2027`)

Static Astro site for Hacklytics 2027 (Digital Bloom). No database. Applications go to the portal.

[Full reference](../../docs/apps/hacklytics-2027.md)

```bash
pnpm --filter hacklytics2027 dev        # http://localhost:3000
pnpm --filter hacklytics2027 build      # static files -> out/
pnpm --filter hacklytics2027 preview    # serve out/
pnpm --filter hacklytics2027 typecheck  # tsc --noEmit over src/
```

Pages are in `src/pages/` (`index.astro`, `404.astro`). The edition (dates, links, text) is `src/event.config.ts`, and the page shell and sections come from `@query/event-kit`.

Most of the site is static HTML with no JavaScript. The flower beds are React islands, and so is the judge interest form while judge applications are open.
