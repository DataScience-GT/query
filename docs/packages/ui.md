# `@query/ui`

The design system for `apps/web`, in `packages/ui`. It ships source with no build step: `exports` point at `src/`, and `apps/web` compiles it through `transpilePackages`. The Hacklytics sites do not use it.

## Layout

| Path | Import | What |
| --- | --- | --- |
| `src/classes.ts` | `@query/ui/classes` | Tailwind class strings for the portal: headings, buttons, fields, tabs, chips, status |
| `src/theme.css` | `@query/ui/theme.css` | `@theme inline` colour mapping, the `--ui-*` neutral ramp (dark and `.light`), `--color-dsgt-teal`, and `@source` so Tailwind scans the package |
| `src/portal.css` | `@query/ui/portal.css` | Portal tokens (`:root`/`.dark`/`.light` variables), token utilities such as `.text-accent`, `.liquid-glass` surfaces |
| `src/<Name>.tsx` | `@query/ui/<Name>` | One primitive per file, no barrel |

Primitives: `Alert`, `Checkbox`, `ConfirmDialog`, `EmailLimitDialog`, `EmptyState`, `FormChipSelect`, `FormInput`, `FormTextarea`, `Modal`, `SearchableSelect`, `Skeleton`, `Spinner`, `StatTile`, `StepProgress`, `Switch`.

`apps/web` imports `theme.css` from `app/globals.css`, and `portal.css` from `app/(portal)/layout.tsx` and `app/(auth)/layout.tsx`.

These stay in `apps/web`:

- Site CSS in `app/(portal)/liquid-glass.css`: reset, scrollbars, light overrides, the `/hacklytics` theme.
- Wrappers that map the types in `lib/db-constants.ts` to labels.

## Adding a primitive

1. Add `src/<Name>.tsx`. Take icons and text as props, because the package has no icon dependency.
2. Add `"use client"` only if it uses hooks.
3. Use the class strings from `classes.ts`.
4. Add a test in `src/__tests__/<Name>.test.tsx`. The root `pnpm test` runs it.

## Scripts

```bash
pnpm --filter @query/ui typecheck
pnpm --filter @query/ui lint
```
