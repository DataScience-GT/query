# Main website (`web`)

Path: `apps/web`  
Workspace name: `web`  
Framework: Next.js 16 App Router, React 19, Tailwind 4, `output: "standalone"`  
Dev: `next dev --port 3001`

This is the club’s public site **and** the authenticated portal. There is no separate `apps/portal` app; portal routes live in the `(portal)` route group and the sign-in screens in `(auth)`.

## Public routes

| Path | Page |
| --- | --- |
| `/` | Home: hero, bootcamp, club projects, Hacklytics |
| `/team` | Team |
| `/events` | Public club events (`kind` is `club`); bootcamp sessions are not listed here |
| `/projects` | Club projects — current roster and past archive, read from `club_project` by the Go service |
| `/history` | Club history |
| `/bootcamp` | Public bootcamp page and a link to join in the portal. In fall, the running semester's sessions, or the syllabus when none are posted. In spring, always the syllabus, never sessions |
| `/docs` | In-app docs UI |
| `/status` | Uptime and latency from real traffic, see [Status page](../features/status.md) |
| `/sitemap.xml` / `robots.txt` | Generated via `app/sitemap.ts`, `app/robots.ts` |

`/`, `/events`, `/projects` and `/bootcamp` are prerendered and revalidated every 300 seconds; `/status` renders on every request (`force-dynamic`). None has a signed-in caller, so they read the Go service through `publicClient` in `lib/rpc/public.ts`, not the database. `PublicSiteService` (`packages/contract/proto/query/v1/public_site.proto`, handler `apps/api/internal/rpc/publicsite`) gives the events, the bootcamp sessions and the club-project roster, and `StatusService` gives `/status`. The loaders are `lib/club-projects.server.ts`, `lib/bootcamp-sessions.server.ts`, the `Events` call in `app/events/page.tsx` and `app/status/load.ts`. When Go does not answer, `unreachable()` in `lib/rpc/public.ts` decides. During `next build` (and in dev) the page renders its empty state and the first revalidation fills it, because a build has no identity token for the private Go service. Every public read times out after 10 seconds (`PUBLIC_TIMEOUT_MS`), so a hung Go cannot stall a regeneration for the default five minutes. On a running production server it rethrows, so Next keeps serving the last good page and tries again on the next request, instead of caching an empty page for five minutes. `/status` does not use `unreachable()`: it shows Down and asks Go again on the next view ([Status page](../features/status.md)).

`app/api/csp-report/route.ts` forwards CSP violation reports (enforced and Report-Only) to the Go service's `/csp-report`, which size-caps, rate-limits per address and logs them, and answers 204 either way.

## Sign-in routes (`app/(auth)`)

| Path | Page |
| --- | --- |
| `/login` | Sign-in (Google, Discord if configured, email code). The same page for every visitor; `callbackUrl` only sets where they land |
| `/verify` | Email code entry |
| `/auth/error` | NextAuth error page, where a failed sign-in lands (`pages.error` in `packages/auth/src/config.ts`) |
| `/judge/guest/invalid-link` | Where a room QR code with a bad signature, a revoked link or an archived room ends up |

The group's layout mounts the theme and `SessionProvider` and nothing else: no `RpcProvider`, react-query or sidebar, so a first-time visitor downloads none of the portal's data stack. It is a sibling of `(portal)` under the root layout, so moving between the two is a client navigation, not a reload. A Connect query hook in any of these pages would throw at runtime, because `RpcProvider` is not mounted here. `/judge/guest/invalid-link` lives here, not beside `/judge/guest/[hackathonId]` in `(portal)`; the static segment still wins over the dynamic one across groups.

## Portal routes (`app/(portal)`)

Unauthenticated and authenticated product UI. `proxy.ts` marks these prefixes `private, no-store`.

| Path | Audience |
| --- | --- |
| `/dashboard` | Home for everyone: hackathon and club panels. A new person starts here |
| `/settings` | Profile / account |
| `/club` | Club page: check in, membership, events, history |
| `/club/bootcamp` | Bootcamp (free optional add-on, term-gated) |
| `/initiatives` | Browse / apply |
| `/lead`, `/lead/[id]` | Project leader |
| `/hackathons`, `/hackathons/[id]` | Edition pages (info, schedule, teams, projects, judging, points, results) |
| `/hacklytics` | Current Hacklytics interest / portal landing |
| `/submit` | Project submission |
| `/judge`, `/judge/register` | Judge home / apply |
| `/judge/[hackathonId]` | Judge desk for one edition |
| `/scan` | QR scanning |
| `/admin` | Staff home |
| `/admin/hackathons`, `/admin/hackathons/[id]` | Edition admin (attendees, waves, announcements, analytics, events, judges, points, store). `[id]` is the name slug (`hacklytics-digital-bloom`), not a percent-encoded name. |
| `/admin/members` | Membership admin |
| `/admin/attendees` | Redirects to `/admin` (Club events), keeping `?event=` |
| `/admin/judging`, `/admin/judging/[hackathonId]` | Pick an edition, then run its judging: import, rooms, schedule, results |
| `/admin/initiatives` | Initiative / proposal review, and the project cards the website lists |
| `/admin/bootcamp` | Bootcamp attendance grid and the weekly workshop table (`?term=` opens one semester) |
| `/admin/semester` | When the next semester starts, what to get ready for it, and the switch that opens its projects |
| `/admin/staff` | Admin users |
| `/admin/analytics` | Overview |
| `/admin/audit` | Audit log |
| `/admin/projects` | Project admin |
| `/admin/setup` | Redirects to `/admin/judging`. Do not create a second hackathon from judging — create it under Hackathons. |

## API routes

| Path | Role |
| --- | --- |
| `/api/rpc/[...path]` | The browser's way to Go: `POST /api/rpc/query.v1.<Service>/<Method>`, Connect over JSON. It checks the origin and the method name, then forwards to Go with the session (`app/api/rpc/[...path]/route.ts`) |
| `/api/auth/[...nextauth]` | NextAuth handlers |
| `/api/auth/verify-email` | Email-code verification |
| `/api/bootcamp/materials/[workshopId]` | Delete a workshop and its ZIPs (`DELETE`, staff) |
| `/api/bootcamp/materials/[workshopId]/[kind]` | Upload (`POST`, staff), download (`GET`, gated on the workshop's term and publish state; in spring also the fall before, one week at a time) or clear (`DELETE`, staff) the `materials` or `solution` ZIP |

## Client data

- `lib/rpc/client.tsx` — `RpcProvider` (the Connect transport to `/api/rpc`) and `RpcHydrate`; `lib/rpc/server.ts` — `prefetch` and `load`, which call Go from server components as the request's visitor
- `lib/query-client.ts` — TanStack Query client
- `lib/use-portal-context.ts` — `UserService.GetPortalContext`
- `components/portal/portal-sidebar-sections.tsx` — the sidebar nav, drawn on the server by the `(portal)` layout from `loadPortalBootstrap`. Icons arrive as elements, so the sidebar does not read the portal context or registrations in the browser. After a change that moves either (membership, roles, a new or withdrawn registration), call `useInvalidatePortalContext` or `router.refresh()`, or the nav keeps showing the old state until the next page load.
- Which sections a non-staff viewer gets (`portalNavSections` in `lib/portal-nav.ts`): Home always. Club for a member, a lapsed member or a project leader. Hackathon for anyone with a registration (any status, past editions included; the interest list is not one), a judge or a scanner. A read that failed shows the section. Only links are hidden, so direct URLs still work.
- `(portal)/providers.tsx` — Query + Connect (`RpcProvider`) providers
- `(auth)/layout.tsx` — theme and session only, for `/login` and `/verify`

Helpers: `lib/hackathon-slug.ts`, `lib/phone.ts`, `lib/bootcamp-schedule.ts`, `lib/chunk-error.ts`, `lib/rpc/errors.ts`, `lib/safe-callback.ts` (the last two have unit tests).

## Config highlights (`next.config.mjs`)

- Transpiles `@query/auth`, `@query/core`, `@query/ui`
- `outputFileTracingRoot` is the monorepo root (needed for standalone on App Hosting)
- Security headers: HSTS, CSP (enforced in production via `CSP_ENFORCE=true`; Report-Only otherwise), frame options SAMEORIGIN (admin print/QR iframes), Permissions-Policy (camera **not** denied — `/scan` needs it)
- React Compiler enabled

`start.sh` is a local convenience script (turbo build, firebase hosting deploy, then `pnpm dev`). Production does **not** use it; App Hosting uses `apphosting.yaml`.

## UI stack

Portal: `@query/ui` tokens and primitives, Lucide icons, QR scanner (`@yudiel/react-qr-scanner`), Chart.js on admin analytics. Public marketing: `components/PublicPage` (the frame every public page but home shares, with `Block`, `NextStep`, `ButtonLink` and `TextLink` in `parts.tsx`), `Navbar`, `Footer`, `ProjectTable`, `WeekArt`. The deadline bar (`components/DeadlineBar.tsx`) hides itself once Hacklytics applications close, so a page that shows it needs `revalidate`.

## Fonts

The families are subset by hand and committed; `next/font` is not used. `body` is Arial, so public pages only reach Geist through `font-sans` and `font-mono`. Geist loads everywhere, Schibsted Grotesk and Newsreader in the portal. Each layout imports its own `fonts.generated.css` and preloads from `lib/fonts.generated.ts`.

```bash
pip install -r apps/web/scripts/subset-fonts.requirements.txt
python apps/web/scripts/subset-fonts.py          # rebuild the fonts
python apps/web/scripts/subset-fonts.py --check  # after next build
```

Each font has a **core** file (ASCII, curly quotes, dashes, ellipsis, plus `·` and `©`) and an **extended** file behind `unicode-range`, which a page downloads only when it uses one of those characters. Only Regular Geist, Schibsted Grotesk and Newsreader cores are preloaded. Rerun the script for a new Geist weight, italic Newsreader, a headline under 18px, or a character `--check` reports; its header has the full list.

Four limits are deliberate:

- Geist is static, one file per weight, with hinting kept. The variable font has no hinting, so on Windows at 1x every Geist glyph changes. Setting `hinting` to False saves about 5 KB per file.
- Other axis ranges stop only at a design master. Cutting between masters rounds the advances, and text moves.
- Kerning does not cross between the core and extended files, so accented words sit slightly wider than they did.
- `Ĕ ĕ Ĭ ĭ Ŏ ŏ` come from the fallback stack in Geist. Geist builds them from a letter and U+0306, and Chrome only sees the characters in a face's `unicode-range`, so the letter would have to join the extended range and every page would download it. Characters beyond Latin Extended-A also fall back.

## Tests

```bash
pnpm test   # includes apps/web/lib
```
