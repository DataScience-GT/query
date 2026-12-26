# Event kit (`@query/event-kit`)

Path: `packages/event-kit`. The package ships source with no build step, and each Astro site compiles it. Layer tag `ui`.

It holds what every Hacklytics event site shares: page shell, navbar, footer, content sections and structural CSS. A site supplies one config, one theme and its own art. The reference site is `apps/hacklytics-2027`.

## What the kit owns and what a site owns

| The kit owns | A site owns |
| --- | --- |
| `defineEvent`, the `EventConfig` types, and date labels computed from ISO strings in the config's `timeZone` | `src/event.config.ts`: dates, links and text |
| `Layout.astro`: `<head>`, meta and social tags, the JSON-LD Event, the no-flash theme script, navbar and footer | `src/styles/globals.css`: palette, two font families, the art's CSS |
| `Navbar`, `Footer`, `MlhBadge`, `ThemeToggle` and their scripts | The hero, the 404 body and anything only one edition has |
| The sections `Theme`, `About`, `Tracks`, `PrizeAndSpeaker`, `Schedule`, `Judges`, `Volunteers`, `Sponsors`, `FAQ` and the `JudgeInterestForm` island, composed by `HomeSections.astro` | The art drawn into the sections |
| `styles.css`: layout measure, section titles, buttons, links, badge, theme toggle icons, Tailwind color tokens | `public/`: favicons, share image, MLH badge, fonts, `sw.js` |
| `data-bloom` and `data-bloom-watch` markers on the track row and schedule rail | `src/scripts/bloom.ts`, which flips them when the row is in view |

## Layout of the package

| Path | Import | What |
| --- | --- | --- |
| `src/config.ts` | `@query/event-kit` | `defineEvent` and the types |
| `src/dates.ts` | `@query/event-kit/dates` | Date labels, day columns, rail positions, day counts, the deadline and which schedule day to open on |
| `src/components/*.astro`, `*.tsx` | `@query/event-kit/components/<File>` | Layout, navigation and sections |
| `src/styles/kit.css` | `@query/event-kit/styles.css` | Structural CSS and color tokens |
| `src/scripts/*.ts` | Bundled by the components | Navbar, theme toggle, service worker, schedule day tabs |
| `src/tabs.ts` | Internal | Which tab an arrow, Home or End key moves to |
| `src/nav.ts` | Internal | Section ids and labels for the navbar and footer |

Do not add a `sideEffects` field to `package.json`. The components load their scripts with a bare `import "../scripts/navbar"`, and `sideEffects: false` lets the bundler drop it. The navbar and theme toggle then die with no error.

## Using the kit in a site

For a new edition, run `pnpm turbo gen hacklytics`. It does the steps below and wires the deploy ([Starting a new edition](./new-edition.md)).

1. `package.json`: depend on `"@query/event-kit": "workspace:*"`.
2. `src/event.config.ts`: `export default defineEvent({...})`.
3. `src/styles/globals.css`: import Tailwind, then the kit CSS, then define the palette.

   ```css
   @import "tailwindcss";
   @import "@query/event-kit/styles.css";
   ```

4. `src/layouts/Layout.astro`: wrap the kit layout and add the site's CSS, font preloads and art.

   ```astro
   <EventLayout event={event} home={home} fontPreloads={FONT_PRELOADS}>
     <slot name="head" slot="head" />
     <Fragment slot="menu-art"><MenuBed client:media="(max-width: 1023px)" /></Fragment>
     {home && <Fragment slot="footer-art">...</Fragment>}
     <slot />
   </EventLayout>
   ```

5. `src/pages/index.astro`: the hero, then `<HomeSections event={event} art={art} />`.

The hero and the 404 page place `MlhBadge` themselves.

### Slots and art

The kit never imports a site's art. A site passes it in two ways:

- **Astro slots on `Layout`.** `head` for extra `<head>` tags, `menu-art` at the foot of the mobile menu, `footer-art` to close the home page, and the default slot for the page. Hydrated islands go in a slot like any other child.
- **React components on `HomeSections`.** `art` takes `theme`, `track` (gets `{ track, index }`), `railStart`, `railEnd`, `judges`, `volunteers` and `sponsors`. Each renders at build time. A section without art keeps the same layout with an empty cell.

The schedule shows one day at a time as tabs. `scripts/schedule-days.ts` builds an ARIA tablist (arrow keys, Home, End) that opens on today during the event and on the first day otherwise. Without JavaScript every day shows.

Boxes that hold art set `--bed: 1`, doubled from `sm` or `md`, so sprites scale in whole pixels. Art reads `var(--bed, 1)`.

Islands must not import the config. `event.config.ts` holds all the page text, and an island that imports it ships that text to every visitor. Pass islands the values they need as props.

## Dates

`start` and `end` are ISO 8601 strings with an offset, such as `2027-02-26T17:00:00-05:00`. Everything else is derived from them in the venue's `timeZone`, an IANA name such as `America/New_York`. `2027-02-27T03:00:00Z` is `Feb 26` in New York and `Feb 27` in Tokyo.

| Derived | Example | Used by |
| --- | --- | --- |
| `name` | `Hacklytics 2027` | Title, meta, FAQ text |
| `headline` | `Hacklytics 2027: Digital Bloom` | Title, Open Graph, JSON-LD |
| `dates.short`, `dates.long` | `Feb 26–28, 2027`, `February 26–28, 2027` | Hero, text |
| `dates.startLabel`, `dates.endLabel` | `Feb 26`, `Feb 28` | Text |
| `dates.days` | `{ key: "Fri", name: "Friday", label: "Feb 26" }`, one per calendar day | Schedule columns |
| `hackHours` | `36` | Text, rail label |
| `schedule.rail` | `{ span: 72, from: 21, to: 57 }` | Rail positions |
| `startMs`, `endMs` | epoch milliseconds | Which schedule day to open on |
| `closes`, `closesMs` | `{ weekday: "Thu", label: "Jan 20", long: "January 20", year: 2027, time: "11:59 PM", zone: "EST" }` and epoch milliseconds. Only when `registration.closes` is set | Text, hero deadline |
| `links.portalInterest`, `.hackerPortal`, `.judgeSignIn`, `.judgeApply` | `hackerPortal` is `{portal}{portalPath}`. The others are `{portal}/login?callbackUrl=...` | Buttons, text |

`hackHours` is elapsed time and the rail is clock time. Across a daylight-saving change, a 9 PM to 9 AM window is 35 hours long and still ends at hour 57.

A browser script can use `describeMoment` (an instant on the venue's clock), `calendarDaysUntil` (calendar days, so a clock change does not add or drop one) and `deadlineStatus` (open or closed, and days left).

## EventConfig

`defineEvent(input)` takes an `EventCore` plus a `content` function, and returns an `EventConfig`. `content` receives the derived values, so text can say `${dates.long}` without typing a date. Lists marked non-empty do not compile when empty.

**`EventCore`**

| Field | Type | Notes |
| --- | --- | --- |
| `brand` | string | The series: `Hacklytics`. Navbar logo, `og:site_name`, "Judge Hacklytics" |
| `year` | number | Must be the year of `start` in `timeZone` |
| `timeZone` | string | The venue's IANA time zone |
| `theme` | `{ name, storageKey, ground: { light, dark } }` | `ground` is the `#rrggbb` page color and must equal `--ground` in the theme CSS. `storageKey` is the localStorage key for the light or dark choice (letters, digits, `_ . : -`). Use one key for every edition on an origin so a visitor keeps their choice (2027: `hl-theme`) |
| `start`, `end` | ISO string | `end` after `start` |
| `hacking` | `{ start, end }` | ISO strings inside `start` to `end`. Positions the rail |
| `venue` | `{ name, address: { street, locality, region, postalCode, country } }` | JSON-LD place |
| `organizer` | `{ name }` | Footer copyright, `author`, JSON-LD organizer |
| `contactEmail` | string | Footer, form errors |
| `links` | `{ portal, portalPath, devPortal?, mlh, devpost?, codeOfConduct?, social[] }` | `portal`: an origin with no trailing slash. `portalPath`: the edition's portal page (`/hacklytics`), leading slash, no trailing one. `devPortal`: a local portal origin. On a loopback host the judge interest form posts there, so dev never touches the real list. `devpost` adds a footer link. `codeOfConduct`: `{ label, href }`, a footer link. `social`: `{ label, href }` in footer order |
| `registration` | `{ url, label, ariaLabel?, availability, validFrom, closes?, price, currency }` | One URL for every sign-up button and the JSON-LD offer. `closes`: when applications close, with an offset; without it no deadline shows. `availability`: `PreOrder`, `InStock` or `SoldOut`. `price`: decimal string. `currency`: ISO 4217 (`"0"` and `USD` for free) |

**`EventContent`**, returned by `content(derived)`

| Field | Type |
| --- | --- |
| `seo` | `{ tagline, description, shareDescription, summary, eventDescription, keywords[], url, image, twitter }` |
| `about` | `{ heading, body: Rich[], theme?: Rich[] }`. The first paragraph leads. `theme` draws a block under the hero titled with `theme.name`, only when set |
| `tracks` | `{ title, description }[]` |
| `prizes` | `{ intro, items: { label, detail }[] }` |
| `speakers` | `{ name, title?, company? }[]`. A Speakers block under the prizes when there are any |
| `schedule` | `{ intro, board: { when, event, accent? }[] }`. `when` starts with the day's three-letter weekday |
| `judges` | `{ body: Rich[], people: { name, title?, company? }[], applicationsClosed? }`. With `applicationsClosed`, a "maximum number of judges" note replaces the apply button and the interest form is not drawn |
| `volunteers` | Optional. `{ body: Rich[], cta?: { label, href } }`. A section after Judges (`#volunteers`, not in the nav). `cta` is one button with an absolute link |
| `sponsors` | `{ body: Rich[], tiers: { name, sponsors: { name, url?, logo? }[] }[] }`. Logos sit on a `--logo-tile` tile |
| `faqs` | `{ q, a: Rich }[]`, split into two columns at the halfway point |
| `footer` | `{ headline, note?, closed?: { headline, note?, cta: { text, href, external? } } }`. `closed` replaces the headline, note and Apply button once `registration.closes` passes, checked at build and again on page load. Needs `registration.closes` |

`Rich` is a string, or an array of strings and `{ text, href, external? }` links in reading order. Put the space beside a link inside the neighbouring string.

`defineEvent` throws, so the site build fails, when:

- a timestamp has no offset, or `end` is not after `start`
- `timeZone` is unknown, or `year` is not the year of `start` there
- the hacking window is outside the event, or ends before it starts
- a schedule row starts with a weekday the event does not run on
- two tracks, prizes or FAQs share a title, label or question
- `registration.price` is not a decimal, or `registration.currency` is not three letters
- `registration.closes` is not after `registration.validFrom`, or is after `start`
- `footer.closed` is set without `registration.closes`
- `links.portal`, `links.devPortal` or `seo.url` is not a bare origin
- `links.mlh`, `links.codeOfConduct.href`, `registration.url` or `volunteers.cta.href` is not an absolute URL
- `links.portalPath` is not a slash-led path, a `ground` color is not `#rrggbb`, `theme.storageKey` has other characters, or `contactEmail` is not an email address

## Theme contract

The site's theme CSS defines these names once for night and once for day, with the same selectors as 2027: `:root`, `:root[data-theme="light"]`, and `@media (prefers-color-scheme: light)` for `:root:not([data-theme="dark"])`.

| Custom property | Role |
| --- | --- |
| `--ground`, `--raised` | Page and form field backgrounds |
| `--ink`, `--ink-2`, `--ink-3` | Primary, body and meta text |
| `--rule`, `--line-border` | Hairline rules, control borders |
| `--bloom`, `--bloom-hover`, `--bloom-deep`, `--on-bloom`, `--on-bloom-deep` | The accent and the text on it. `--on-bloom-deep` is the pressed button's label, over `--bloom-deep` |
| `--sage` | Secondary accent, the rule under the art plots |
| `--logo-tile` | Tile behind sponsor logos. Keep it white in both themes: logos are drawn for white |
| `--badge-edge` | MLH badge edge on the light ground |
| `--navbar-height`, `--ease` | Fixed header height, the easing curve |

The site also maps `--font-display` (titles) and `--font-sans` (text) in its own `@theme inline`.

`kit.css` registers `@source "../"` so Tailwind scans the kit's components. Without it the kit's utilities are missing from the page.

## What the kit fixes

Changing any of these is a kit change, not a config change.

- **Files in the site's `public/`.** `favicon.ico`, `apple-icon.png`, `mlh-trust-badge.svg`, `sw.js`, and the file `seo.image` names.
- **Portal routes.** `/login?callbackUrl=`, `/judge`, `/judge/register` and `POST {portal}/api/judge-interest`.
- **Language and share image.** `lang="en"`, `og:locale` `en_US`, a 1200 by 630 share image.
- **Schema.org.** The JSON-LD describes an in-person event, so `venue` is required.
- **Kit text.** Button and form labels ("Apply to judge", "Hacker portal", "Devpost", "Keep me posted"), form placeholders, and section ids and labels in `nav.ts`.
- **Names and type.** `bloom` and `sage` name the accent roles, `data-bloom` marks animated art, and the display letter-spacing (`-0.125em`) suits a pixel face.

A site owns its art and CSS, hero, 404 and fonts. A site that needs another section order composes the section components itself instead of using `HomeSections`.

## Checking a kit change for visual differences

1. Build a site before the change and serve `out/` statically.
2. Capture full-page Playwright screenshots of `/` and `/404` at 375, 768 and 1280 px, light and dark. Use `reducedMotion: "reduce"`, wait for fonts and every island, and freeze the clock with `page.clock.setFixedTime` (the countdown reads it). Add the open mobile menu and an opened FAQ.
3. Rebuild after the change, capture the same set and compare with `pixelmatch` at threshold 0. Compare the JSON-LD string and the visible HTML text too.

The scripts for this are not committed.
