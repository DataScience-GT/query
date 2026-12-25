# Starting a new Hacklytics edition

This command makes a working `apps/hacklytics-<year>` on the [event kit](./event-kit.md) and wires its deploy:

```bash
pnpm turbo gen hacklytics
```

The generator is `turbo/generators/hacklytics/`, with templates in `turbo/generators/templates/hacklytics/`. It needs no database.

## The prompts

| Prompt | Answer | Checked |
| --- | --- | --- |
| Year | Four digits, default latest edition plus one | Greater than every existing `apps/hacklytics-<year>` |
| Theme name | Free text, such as `Digital Bloom` | 1 to 60 characters |
| Start date | `YYYY-MM-DD`, the day check-in opens | A real date in that year |
| End date | `YYYY-MM-DD`, the day the weekend closes | A real date, and the weekend runs in order with the latest edition's times |

A bad answer is refused before any file changes. `turbo gen` still exits with code 0, so read its output.

The prompts need a terminal, so piped input does not work. In scripts, or when an agent runs it, pass the answers in prompt order:

```bash
pnpm turbo gen hacklytics --args 2028 "Digital Bloom" 2028-02-25 2028-02-27
```

## What it copies

Brand, venue, links, contact, organizer, time zone, price, clock times and Firebase target all come from the latest edition. It loads that edition's `src/event.config.ts` through the kit and carries every field over, including fields the kit adds later.

| What the new edition gets | Where it comes from |
| --- | --- |
| `brand`, `timeZone`, `venue`, `organizer`, `contactEmail`, `links`, `registration` (URL, label, availability, price, currency), `theme.storageKey`, `theme.ground`, and any other core field the answers do not set | The latest config, unchanged |
| A value the latest config imports from a package, today from `@query/core` | The same import, and the new `package.json` depends on that package |
| `seo.tagline`, `keywords`, `url`, `image`, `twitter` | The latest config. The four description fields are new `TODO` text |
| Clock times | The time of day and day offset of `start`, `end` and `hacking`, applied to your dates in the config's time zone |
| `registration.validFrom` | Same month, day and time, moved by the years between editions |
| Files a site must serve from `public/` | The quoted root paths in the kit's components |
| `package.json` | The latest one, renamed, without the `vision` script and `playwright` |
| `src/styles/globals.css`, fonts, `turbo.json` | The latest ones. `globals.css` keeps the imports, the font `@theme` and the night and day properties, without the art |
| Firebase target, site directories, artifact names, CI job names | Read from `firebase.json`, `.firebaserc` and `ci.yml` |

ISO strings get the zone's offset for that date (`-05:00` in February, `-04:00` in late March). A clock time the zone skips is refused.

Check `registration.url`, `registration.validFrom` and `links.mlh` before launch: they belong to one season and are copied as they were. The header of the new `event.config.ts` lists everything carried over.

New text is left as `TODO` lines in `event.config.ts`. They satisfy the non-empty lists, so the site builds before you edit them.

## What it makes

```
apps/hacklytics-<year>/
  package.json
  astro.config.mjs  tsconfig.json  turbo.json  oxlint.config.mts  .gitignore  README.md
  src/event.config.ts     your dates and theme, carried fields, TODO text
  src/layouts/Layout.astro  src/pages/index.astro  src/pages/404.astro
  src/styles/globals.css  the theme
  src/styles/fonts.generated.css  src/lib/fonts.generated.ts  public/fonts/
  public/                 favicon.ico, apple-icon.png, mlh-trust-badge.svg, sw.js, the share image
```

`index.astro` is a placeholder hero and `HomeSections`, and `404.astro` is a plain 404. No art is made. The schedule starts with four rows: check-in opens, hacking begins, hacking ends, closing ceremony.

## What it changes outside the site

The Firebase target `hacklytics` serves the latest edition. Each older edition gets its own target, named after the live target and its year, and becomes an archive.

| File | Change |
| --- | --- |
| `firebase.json` | The live entry's `public` moves to the new site's `out/`. The previous edition gets a copy of the old live entry, placed after it, with target `hacklytics<previous year>` |
| `.firebaserc` | The archive target maps to the Hosting site id `hacklytics<previous year>-archive` |
| `.github/workflows/ci.yml` | The artifact path moves to the new site's `out/`. If `ci.yml` has `preview-hacklytics<year>` and `deploy-hacklytics<year>` archive jobs, the previous edition gets a copy of the newest pair. It has none today |
| `pnpm-lock.yaml` | `pnpm install` adds the new workspace |

The live Hosting site keeps its id, so the custom domain does not move.

Each edit does nothing if it is already there. If a run stops partway, run it again. Commit the lockfile with the site, because CI installs with `--frozen-lockfile`.

## Steps you do by hand

**Add the new site to the CI path filters.** The generator does not. In `.github/workflows/ci.yml`, in the `changes` job, add `apps/hacklytics-<year>/*` next to `apps/hacklytics-2027/*` in both lists: `hacklytics_file` and the web filter. Without this, a change to only the new site is not built or deployed.

**Create the Hosting site for the archive.** The generator prints the id:

1. In the Firebase console, open the project the generator names, then Hosting, then Add another site.
2. Use the id `hacklytics<previous year>-archive`, or put the id of an existing site in `.firebaserc` under `hacklytics<previous year>`.

**Deploy the archive once.** CI does not deploy archives, although the generator's closing note mentions a deploy job. Release it before the new edition goes live on `main`:

```bash
pnpm turbo run build --filter=hacklytics<previous year>
firebase deploy --only hosting:hacklytics<previous year>
```

## What to edit next

1. `src/event.config.ts`: search for `TODO` and check the carried fields ([Field reference](./event-kit.md#eventconfig)).
2. `src/styles/globals.css`: choose the palette. `--ground` must equal `theme.ground` for each scheme.
3. `public/`: replace the share image and `mlh-trust-badge.svg`, which names MLH's season.
4. `src/pages/index.astro`: add a hero, and art through the kit's slots if you want it ([Slots and art](./event-kit.md#slots-and-art)).

Then run it:

```bash
pnpm --filter hacklytics<year> dev
pnpm turbo run lint typecheck build --filter=hacklytics<year>
```

## Docs to update by hand

- `docs/operations/deployment.md` and `docs/operations/ci-cd.md`: targets, artifacts and jobs by year.
- The Deploy section of `docs/apps/hacklytics-<previous year>.md`.
- The `app` row in `docs/architecture.md` and the Sites table in `docs/README.md`.

## If it stops or refuses

| What you see | What to do |
| --- | --- |
| `<year> must be greater than the latest edition` | A directory for that year or a later one exists. To redo a run that stopped after creating the site, delete the site directory and restore `firebase.json`, `.firebaserc`, `ci.yml` and `pnpm-lock.yaml` with `git checkout` |
| `With the latest edition's times, the weekend would not run in order` | Pick a later end date: hacking must begin and end inside the weekend |
| `firebase.json has no hosting entry ... under apps/hacklytics-<year>/` | The live entry does not serve the latest edition's directory. Fix `firebase.json` first |

## Known limits

- The theme starts as a copy of the latest one. If the new edition drops a font, delete its files from `public/fonts/` and its rules from `fonts.generated.css`.
- Only named package imports stay as imports. A value from `import * as`, a default import or a relative import is copied as its string.
- `sw.js` is copied with only its first comment line renamed.
- `scripts/subset-fonts.py` and the `vision` script are not copied. The font files are.
