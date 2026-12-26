# Agent notes

## ui-sdk (apps/web)

Before using ui-sdk (`@ui-sdk/react`, `@ui-sdk/core`), follow the `ui-sdk` skill if it is installed, and read `apps/web/node_modules/@ui-sdk/react/docs/llms.txt`. To build a new component, also search `apps/web/node_modules/@ui-sdk/react/docs/core.md` by heading, and read `rendering.md` next to it.

In `apps/web/app/globals.css`, keep `@layer ui-sdk;` first and import `@ui-sdk/core/web.css` into the `components` layer right after Tailwind. Otherwise Tailwind's base styles reset ui-sdk's.

The skill installs per machine and is not committed. From `apps/web`, run `npx skills@latest add vercel-labs/ui --skill ui-sdk`.

## Knowledge graph

[graphify](https://github.com/safishamsi/graphify) builds a graph of the codebase. Files, symbols and doc headings are nodes; imports, re-exports, calls and containment are edges. Use it to find your way, then read the files.

Never commit the graph (`graphify-out/` is gitignored). Build it fresh when a task needs it, use it, then delete it.

### Build

The PyPI package is `graphifyy` (two y). If `graphify` is not on your PATH, install it with `uv tool install graphifyy` or `pip install graphifyy`.

From the repo root:

```
rm -rf graphify-out
graphify update .
```

It reads syntax trees only and needs no API key. A cold build takes a few minutes, so run it in the background. In `graphify-out/`:

- `GRAPH_REPORT.md`: corpus size, most connected nodes, communities. Start here.
- `graph.json`: the graph, several MB. Query it with the CLI; do not read it.
- `manifest.json` and `cache/`.

`.graphifyignore` includes only source files (`.ts`, `.tsx`, `.js`, `.json`, `.sql` and similar). `.gitignore` keeps build output, `node_modules/` and `.next/` out.

### Traverse

Run from the repo root.

| Question | Command |
| --- | --- |
| What is this symbol, and what touches it? | `graphify explain "prefetch"` |
| What breaks if I change it? | `graphify affected "callerOf" --depth 3` |
| How do two things connect? | `graphify path "forward.ts" "backend.ts"` |
| Where is anything about a topic? | `graphify query "bootcamp enrollment" --budget 1500` |

- `explain` and `affected` are the most reliable. Give them the name exactly as the code spells it.
- `query` matches node labels by keyword, so it favours doc headings. Phrase it with names from the code (`checkin`, `forward`).
- An ambiguous-match warning means several nodes share the name. Use a more specific one, such as the file name.

### Limits

- Edges come from static imports. Dynamic `import()`, client Connect calls (`useQuery(method)`) and Next.js route conventions are not edges, so "No path found" does not mean two things are unrelated.
- Aliases (`export const x = y`) and functions defined as object properties are not nodes. Use grep for those, or `explain` a top-level symbol in the same file.
- `explain` finds symbols, not files. File names work with `affected` and `path`.
- Communities are numbered, not named. Naming them needs an LLM backend (`graphify label .`).
- A graph answer is only a pointer. Confirm it with `grep` and by reading the file before editing.

### Clean up

When the task is done, delete the graph so it cannot go stale or reach a commit:

```
rm -rf graphify-out
```
