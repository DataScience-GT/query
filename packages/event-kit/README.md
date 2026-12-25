# `@query/event-kit`

The page shell, navbar, footer, content sections and structural CSS that every Hacklytics event site shares. An edition supplies one config, one theme and its own art. Part of the [query](https://github.com/DataScience-GT/query) monorepo.

It ships source with no build step: `.astro` and `.tsx` components and Tailwind CSS 4 styles that the Astro site compiles.

## Peer dependencies

Your site installs these.

| Package | Range |
| --- | --- |
| `astro` | `^7.4.7` |
| `react` | `^18.3.1 \|\| ^19.0.0` |
| `react-dom` | `^18.3.1 \|\| ^19.0.0` |
| `tailwindcss` | `^4.3.3` |

It also needs Astro's React integration (`@astrojs/react`) for the `.tsx` sections and Tailwind's Vite plugin (`@tailwindcss/vite`).

## Entries

| Import | What |
| --- | --- |
| `@query/event-kit` | `defineEvent` and the config types |
| `@query/event-kit/components/<File>` | `Layout.astro`, `HomeSections.astro`, `Navbar.astro`, `Footer.astro`, `MlhBadge.astro` and the section components |
| `@query/event-kit/dates` | Date formatting from the event's instants and time zone |
| `@query/event-kit/styles.css` | Structural CSS and the Tailwind color tokens. Import it after Tailwind |

```css
@import "tailwindcss";
@import "@query/event-kit/styles.css";
```

The site defines the palette custom properties and the two font families the components read. The [event kit docs](https://github.com/DataScience-GT/query/blob/main/docs/apps/event-kit.md) have the full contract, the `EventConfig` fields and how to set up an edition.

## License

Apache License 2.0. See [LICENSE](./LICENSE).
