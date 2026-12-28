# Hacklytics 2027 (`hacklytics2027`)

Path: `apps/hacklytics-2027`  
Workspace name: `hacklytics2027`  
Framework: Astro 7 (static build), React 19 islands, Tailwind 4 (`@tailwindcss/vite`)

The marketing site for Hacklytics 2027 ("Digital Bloom"). It has no database and no backend. Applications and judge interest go to the portal.

The page shell, navbar, footer and content sections come from [`@query/event-kit`](./event-kit.md). This site owns the edition config (`src/event.config.ts`), theme CSS, hero and pixel art.

## Run

```bash
pnpm --filter hacklytics2027 dev        # astro dev (port 3000)
pnpm --filter hacklytics2027 build      # static files to out/ for Firebase Hosting
pnpm --filter hacklytics2027 preview    # serves out/
pnpm --filter hacklytics2027 typecheck  # tsc --noEmit
```

- `astro check` is not used: it needs the TypeScript JavaScript API, and TypeScript 7 ships only the native compiler. `tsc --noEmit` covers `.ts` and `.tsx`, and the build checks `.astro` files.
- `vite` is listed here because `@astrojs/react` needs it as a peer. It comes from the shared catalog.
- Do not move back to Astro 6. GHSA-26w7-cxv4-gfx2 (AVIF RCE) affects every version below 7.2.8.

## Structure

| Path | Role |
| --- | --- |
| `src/event.config.ts` | The edition: `defineEvent` with dates, links and all page text. [Field reference](./event-kit.md#eventconfig) |
| `src/pages/index.astro` | Home: hero, then the kit's `HomeSections` with this site's art |
| `src/pages/404.astro` | 404 (`out/404.html`) |
| `src/layouts/Layout.astro` | The kit's layout plus CSS, font preloads and the menu and footer flower beds |
| `src/components/Hero.astro` | Hero. The countdown is an inline script and the garden a React island |
| `src/components/SectionArt.tsx` | The plants drawn into the kit's sections |
| `src/components/pixel/*` | Pixel sprites and flower beds. `GardenBeds.tsx` has the four React islands, `tints.ts` the flower colours |
| `src/scripts/bloom.ts` | Writes `data-bloom="on"` on the track row and schedule rail when they are in view |
| `src/styles/globals.css`, `fonts.generated.css`, `src/lib/fonts.generated.ts`, `public/fonts/` | Theme and fonts. The font files are committed output of `scripts/subset-fonts.py` |
| `public/sw.js` | Service worker |

The navbar, footer, theme toggle, MLH badge and the About, Tracks, Prizes, Schedule, Sponsors, Judges, Volunteers and FAQ sections are in `packages/event-kit` and render at build time.

## JavaScript and hydration

Everything renders to HTML at build time. Only the pieces below ship JavaScript.

| Piece | How it runs |
| --- | --- |
| Schedule day tabs | `packages/event-kit/src/scripts/schedule-days.ts`. Shows one day at a time: today's during the event, otherwise Friday. Without it every day shows |
| Footer call to action | Script in the kit's `Footer.astro`. Both versions are in the HTML: "Applications are open" with Apply, and, after `registration.closes`, "Applications are closed" with a schedule link |
| Tracks and schedule bloom | `src/scripts/bloom.ts`, when 35% is in view |
| Navbar (menu, hide on scroll, section links) | `packages/event-kit/src/scripts/navbar.ts` |
| Theme toggle | `packages/event-kit/src/scripts/theme-toggle.ts`. CSS picks the icon, so it is right on first paint |
| Theme without a flash | `is:inline` script in `<head>`. It must run before first paint |
| Countdown | Inline script after the hero markup, so the figures are filled before first paint. Counts to the start of hacking, then reads "Hacking has begun", and "Hacklytics 2027 has ended" after the event |
| Application deadline | Script in `Hero.astro` using `@query/event-kit/dates`. Shows the closing date and days left (days change at midnight in Atlanta), then "Applications closed" after `registration.closes` |
| Service worker | `packages/event-kit/src/scripts/service-worker.ts`. Production only, after `load` |
| Hero flower bed | React island, `client:idle` |
| Footer and 404 flower beds | React islands, `client:visible` |
| Menu flower bed | React island, `client:media="(max-width: 1023px)"`. The menu only opens below 1024px |
| Judge interest form | React island, `client:visible`, only while judge applications are open |

Rules for the flower beds:

- The beds take no props and must not import `event.config.ts`: an island that imports it bundles all the page text into the browser.
- Flowers use the portal's flower tints (`BLOOM_TINTS` from `@query/core`). Buttons, links and focus stay pink.
- No plant is grey, dormant or unopened. `apps/hacklytics-2027/src/components/pixel/__tests__/palettes.test.ts` fails if a petal or head colour is grey (HSL saturation under 0.15) or near-black (relative luminance under 0.02) in either theme.

React Compiler is off.

## Fonts

Instrument Sans and Silkscreen are subset by a script and committed, with no font loader.

Each font has a **core** file (ASCII, curly quotes, dashes, ellipsis, `©`, `·`), preloaded on every page, and an **extended** file (the rest of Latin-1 and Latin Extended-A) behind `unicode-range`. Both share a family name, so the browser treats them as one font.

```bash
pip install -r apps/hacklytics-2027/scripts/subset-fonts.requirements.txt
python apps/hacklytics-2027/scripts/subset-fonts.py          # rebuild the fonts
python apps/hacklytics-2027/scripts/subset-fonts.py --check  # after astro build
```

Run `--check` after text changes: it lists characters outside the core. Rerun the script to add a character to the core, after changing an axis or OpenType feature, or when the pinned upstream font moves.

Known limits:

- Kerning does not cross between the core and extended files, so accented words sit slightly wider.
- Keep the full `wght` 400-700 range, although the site uses 400 and 500. Narrowing it rounds the advances at 500 and moves glyphs.

## Driving the site from an agent

`scripts/capture-vision.mts` takes arguments and prints one JSON object. It clicks through the page, saves screenshots to `test-results/vision/`, and returns console errors and an accessibility tree. `--help` lists the steps.

```bash
pnpm --filter hacklytics2027 exec playwright install chromium   # once per machine

node apps/hacklytics-2027/scripts/capture-vision.mts --url http://localhost:3000 \
  'click:text=Schedule' shot:schedule full:page
```

Run it with `node`, not `pnpm vision`: pnpm prints a header on stdout that breaks the JSON. It exits 1 if a step fails.

## Apply buttons

`registration.url` in `src/event.config.ts` is the only application link. It points at `/hackathons/hacklytics-digital-bloom` on the portal. The header, mobile menu, hero, FAQ and footer all use it, so change it there only.

The header keeps a compact Apply button from 356px wide. Below that, Apply is in the menu.

After `registration.closes`, the script in the kit's `Footer.astro` renames the header, menu and hero buttons (marked `data-apply`) to "Hacker portal". The header one is then hidden below 640px.

The Volunteers section links "Apply to volunteer" to the same address plus `/volunteer`. The footer links **Hacker portal** (`links.hackerPortal`) and **Judge Hacklytics** (`links.judgeSignIn`). The kit derives these from `links.portal`.

`registration.closes` sets the deadline (January 20, 2027, 11:59 PM Eastern). The same instant is written in `apps/web/components/DeadlineBar.tsx`, so change both.

## Judge interest form

Judge applications for 2027 are closed: `judges.applicationsClosed` is set in `src/event.config.ts`, so the Judges section is one line and draws neither the Apply button nor this form. The site is static and does not read the portal's switch, so change both to reopen.

With the flag unset, `JudgeInterestForm` (`packages/event-kit/src/components/JudgeInterestForm.tsx`) appears below the Judges section. It collects name, email, company, title, expertise, LinkedIn and a note, with no account, and posts JSON to `{links.portal}/api/judge-interest`. On `localhost` it posts to `links.devPortal` (`http://localhost:3001`), so dev never touches the real list.

The portal route forwards to the Go service (`POST /forms/judge-interest`), so both must be deployed. Go allows only this site's origins, rate limits per IP and checks a hidden honeypot field ([Judge portal](../features/judge-portal.md#judge-interest-leads)). Organizers read the list at `/admin/judging/interest`.

## Deploy

Firebase Hosting target `hacklytics`, public dir `apps/hacklytics-2027/out` (`firebase.json`).

In `.github/workflows/ci.yml`, the `build` job builds the sites and uploads this one as `hacklytics-out`. After `verify` passes:

- `preview-hacklytics` deploys it to channel `pr-N` on pull requests that change web files (not from forks or Dependabot).
- `deploy-hacklytics` deploys it live on `main` when the site's files changed.

Caching (`firebase.json`): `/_astro/` is `max-age=31536000, immutable`; fonts and images are `max-age=86400, stale-while-revalidate=604800`; `/` and HTML files are `max-age=0, must-revalidate`. The service worker serves `/_astro/` cache-first.

Images are plain `<img>` tags over files in `public/`, with no image pipeline.

## Assets

MLH trust badge sources are in `apps/hacklytics-2027/mlh-trust-badges/` (SVG and `.ai`). The folder is outside `public/`, so nothing in it ships.
