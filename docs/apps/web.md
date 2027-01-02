# Main website (`web`)

Path: `apps/web`  
Workspace name: `web`  
Framework: Next.js 16 App Router, React 19, Tailwind 4, `output: "standalone"`  
Dev: `next dev --port 3001`

The public site and the signed-in portal. Portal routes are in the `(portal)` route group and sign-in screens in `(auth)`. There is no `apps/portal`.

## Public routes

| Path | Page |
| --- | --- |
| `/` | Home: hero, bootcamp, club projects, Hacklytics |
| `/team` | Team |
| `/events` | Public club events (`kind` is `club`). Bootcamp sessions are not listed |
| `/projects` | Club projects: current roster and past archive |
| `/history` | Club history |
| `/privacy` | Privacy policy. The Google sign-in consent screen links here |
| `/bootcamp` | Bootcamp page with a link to join in the portal. In fall it lists the semester's sessions, or the syllabus when none are posted. In spring it always shows the syllabus |
| `/docs` | In-app docs UI |
| `/status` | Uptime and latency from real traffic ([Status page](../features/status.md)) |
| `/sitemap.xml`, `/robots.txt` | From `app/sitemap.ts` and `app/robots.ts` |

`/`, `/events`, `/projects`, `/bootcamp` and `/status` render on every request (`force-dynamic`), because a build cannot reach the private Go service. `proxy.ts` lets the CDN hold them for 300 seconds (`s-maxage`), and browsers revalidate. The data a link click or prefetch fetches for them is `private, no-store`. The header only fetches the first four ahead once someone hovers, focuses or touches their link, so looking around does not wake the database. Even Next's default prefetch of a portal page renders the portal layout, which reads Go for a signed-in visitor, so the Join and Apply links are also fetched only on hover, focus or touch, and the Portal card on the 404 and error pages is not fetched ahead at all. The automatic prefetch of other links renders no page data.

`/team`, `/history` and `/privacy` read nothing from Go: they are prerendered and revalidated every 300 seconds.

These pages have no signed-in caller, so they read the Go service through `publicClient` in `lib/rpc/public.ts`, not the database:

- `PublicSiteService` (`packages/contract/proto/query/v1/public_site.proto`, handler `apps/api/internal/rpc/publicsite`) gives events, bootcamp sessions and the club-project roster.
- `StatusService` gives `/status`.
- The loaders are `lib/club-projects.server.ts`, `lib/bootcamp-sessions.server.ts`, the `Events` call in `app/events/page.tsx` and `app/status/load.ts`.

Every public read times out after 10 seconds (`PUBLIC_TIMEOUT_MS`). `lastGood()` in `lib/rpc/public.ts` keeps each read's last good answer in the server instance's memory:

- An answer is returned as is for an hour, or 15 minutes for events, where a room or a time can change. Up to twice that it is returned at once and refreshed in the background. Older, the page waits for Go.
- If Go fails, the held answer stays.
- With nothing held, the page waits for Go. If Go fails, `unreachable()` rethrows on a production server, so the visitor gets an error instead of an empty page. In dev the page renders its empty state.
- A save in club events (check-ins count), club projects or bootcamp expires the held answers, so the next visit asks Go again. So does one that ends in a server error or times out, since it may still have saved. A refused one (4xx) and joining the bootcamp do not. Only the server instance that passed the save along knows. Other instances can be 15 minutes behind on events and an hour on the rest (twice that for the first visitor after a quiet spell), and the CDN can add 5 minutes.

`/status` shows Down instead and asks Go again on the next view.

`app/api/csp-report/route.ts` forwards CSP violation reports, enforced and Report-Only, to the Go service's `/csp-report`. Go caps the size, rate-limits per address, logs them and answers 204.

## Sign-in routes (`app/(auth)`)

| Path | Page |
| --- | --- |
| `/login` | Google, Discord if configured, or email code. `callbackUrl` only sets where the visitor lands |
| `/verify` | Email code entry |
| `/auth/error` | Where a failed sign-in lands (`pages.error` in `packages/auth/src/config.ts`) |
| `/judge/guest/invalid-link` | A room QR code with a bad signature, a revoked link or an archived room |

The layout mounts only the theme and `SessionProvider`, to keep a first visit light. A Connect query hook on these pages throws at runtime, because `RpcProvider` is not mounted.

## Portal routes (`app/(portal)`)

`proxy.ts` serves these with `no-store`.

| Path | Audience |
| --- | --- |
| `/dashboard` | Home. It shows the hackathon, the club or both, whichever the person is part of. A new person gets the Join page |
| `/settings` | Profile and account |
| `/club` | Check in, membership, events, history |
| `/checkin` | The club door QR. With `?code=` it shows a confirm screen; without, it goes to `/club#checkin` |
| `/club/bootcamp` | Bootcamp, a free optional add-on by term |
| `/initiatives` | Browse and apply |
| `/subteams` | Subteams |
| `/lead`, `/lead/[id]` | Project leaders |
| `/hackathons`, `/hackathons/[id]` | Edition pages: info, schedule, teams, projects, judging, points, results |
| `/hackathons/[id]/checkin` | Hackathon check-in |
| `/hackathons/[id]/claim` | Where a project claim email lands |
| `/hackathons/[id]/volunteer` | Volunteer signup |
| `/hacklytics` | An announced edition that is not yet taking registrations, with the interest form |
| `/judge`, `/judge/register` | Judge home and application |
| `/judge/[hackathonId]` | Judge desk |
| `/judge/activate/[linkId]` | Where a room QR code is scanned |
| `/judge/guest/[hackathonId]` | Guest judge desk, locked to one room |
| `/scan` | Hackathon check-in desk |
| `/scan/club` | Club door scanner |
| `/admin` | Club events |
| `/admin/attendees` | Redirects to `/admin`, keeping `?event=` |
| `/admin/hackathons`, `/admin/hackathons/[id]` | Edition admin: attendees, waves, announcements, analytics, events, judges, points, store. `[id]` is the name slug (`hacklytics-digital-bloom`), not a percent-encoded name |
| `/admin/hackathons/[id]/events/[eventId]/code` | Door screen with an event's code |
| `/admin/judging`, `/admin/judging/[hackathonId]` | Pick an edition, then run its judging: import, rooms, schedule, results |
| `/admin/judging/[hackathonId]/qr` | Printable room and table QR codes |
| `/admin/judging/interest` | Judge interest list |
| `/admin/setup` | Redirects to `/admin/judging`. Create hackathons under Hackathons, never a second one from judging |
| `/admin/members` | Membership |
| `/admin/initiatives` | Proposal review and the project cards on the website |
| `/admin/subteams` | Subteams |
| `/admin/resumes` | Resume book |
| `/admin/bootcamp` | Attendance grid and weekly workshops (`?term=` opens one semester) |
| `/admin/semester` | When the next semester starts, what to prepare, and the switch that opens its projects |
| `/admin/staff` | Admin users |
| `/admin/analytics` | Club growth |
| `/admin/projects` | Projects |

## API routes

| Path | Role |
| --- | --- |
| `/api/rpc/[...path]` | The browser's way to Go: `POST /api/rpc/query.v1.<Service>/<Method>`, Connect over JSON. Checks the origin and method name, then forwards with the session |
| `/api/auth/[...nextauth]`, `/api/auth/verify-email` | NextAuth handlers and email-code verification |
| `/api/discord/connect`, `/api/discord/callback` | Discord role linking ([Discord](../features/discord.md)) |
| `/api/judge-interest` | The judge interest form on the Hacklytics site. Public; Go checks the origin and limits |
| `/api/resume`, `/api/resume/[userId]`, `/api/resume-book` | Upload or remove your own resume, download one, download the book as a ZIP |
| `/api/photo/[name]` | A profile photo. Public to anyone with the link. It reads the bucket and never the database ([Profile photos](../features/membership.md#profile-photos)) |
| `/api/bootcamp/materials/[workshopId]` | Delete a workshop and its ZIPs (`DELETE`, staff) |
| `/api/bootcamp/materials/[workshopId]/[kind]` | The `materials` or `solution` ZIP. `POST` uploads and `DELETE` clears (staff). `GET` downloads, gated on the workshop's term and publish state; in spring the previous fall opens too, one week at a time |
| `/api/cron/application-reminders` | Scheduled job endpoint, guarded by `CRON_SECRET` |
| `/api/metrics` | Prometheus target. Go answers 404 without the bearer token |
| `/api/wake` | Wakes the database when someone on the public site or the Hacklytics site reaches for a sign-in, Join or Apply link, at most once every four minutes |
| `/api/ping` | Uptime probe. Touches no database, so it does not keep Neon awake |

## Client data

- `lib/rpc/client.tsx`: `RpcProvider` (the Connect transport to `/api/rpc`) and `RpcHydrate`.
- `lib/rpc/server.ts`: `prefetch` and `load`, which call Go from server components as the visitor.
- `lib/query-client.ts`: TanStack Query client.
- `lib/use-portal-context.ts`: `UserService.GetPortalContext`.
- `(portal)/providers.tsx`: session, Query and Connect providers.
- `components/portal/portal-nav-sections.tsx`: the menu (a top bar, and a tab bar with More on phones), drawn on the server from `loadPortalBootstrap`. After a change to membership, roles or a registration, call `useInvalidatePortalContext` or `router.refresh()`, or the menu stays stale until the next page load.

Which menu sections a non-staff viewer gets (`portalNavSections` in `lib/portal-nav.ts`):

| Section | Shown to |
| --- | --- |
| Home | Everyone |
| Club | Members, lapsed members, project leaders |
| Hackathon | Anyone with a registration (any status, past editions included), judges, scanners. The interest list does not count |

A read that failed shows the section. Only links are hidden, so direct URLs still work.

## Config (`next.config.mjs`)

- Transpiles `@query/auth`, `@query/core`, `@query/ui`.
- `outputFileTracingRoot` is the monorepo root, needed for standalone on App Hosting.
- Security headers: HSTS, CSP (enforced with `CSP_ENFORCE=true`, Report-Only otherwise), frame options SAMEORIGIN (admin print and QR iframes), and a Permissions-Policy that allows the camera for `/scan`.
- React Compiler is on.

Production uses `apphosting.yaml`.

## UI stack

- Portal: `@query/ui`, Lucide icons, QR scanner (`@yudiel/react-qr-scanner`), Chart.js on admin analytics.
- Public pages: `components/PublicPage` (the frame for every public page but home, with `Block`, `NextStep`, `ButtonLink` and `TextLink` in `parts.tsx`), `Navbar`, `Footer`, `ProjectTable`, `WeekArt`.

The deadline bar (`components/DeadlineBar.tsx`) hides itself once Hacklytics applications close, so a page that shows it needs `revalidate` or `force-dynamic`.

## Fonts

The fonts are Geist Sans (400, 500, 600, 700, 900) and Geist Mono (400 to 700), subset by a script and committed. `next/font` is not used. The CSS is `app/fonts.generated.css`, and preloads come from `lib/fonts.generated.ts` (Regular Sans and Mono cores only).

```bash
pip install -r apps/web/scripts/subset-fonts.requirements.txt
python apps/web/scripts/subset-fonts.py          # rebuild the fonts
python apps/web/scripts/subset-fonts.py --check  # after next build
```

Each weight has a **core** file (ASCII, curly quotes, dashes, ellipsis, non-breaking space, `©`, `·`, `←`, `→`) and an **extended** file behind `unicode-range`, downloaded only when a page uses one of its characters. Rerun the script for a new weight or a character that `--check` reports. Its header has the full list.

Known limits:

- The files are static, one per weight, with hinting kept. The variable font has no hinting, so it would change every glyph on Windows at 1x. Setting `hinting` to `False` saves about 5 KB per file.
- Kerning does not cross between the core and extended files, so accented words sit slightly wider.
- `Ĕ ĕ Ĭ ĭ Ŏ ŏ`, and characters beyond Latin Extended-A, come from the fallback font.

## Tests

`pnpm test` at the repo root includes `apps/web/lib`.
