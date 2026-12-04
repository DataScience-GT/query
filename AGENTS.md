# Agent notes

## ui-sdk (sites/mainweb)

Before using ui-sdk (`@ui-sdk/react`, `@ui-sdk/core`), follow the `ui-sdk` skill if it is installed, and read `sites/mainweb/node_modules/@ui-sdk/react/docs/llms.txt`. To build a new component, also search `sites/mainweb/node_modules/@ui-sdk/react/docs/core.md` by heading, and read `rendering.md` next to it.

Its styles load in `sites/mainweb/app/globals.css`: `@layer ui-sdk;` comes first, and `@ui-sdk/core/web.css` is imported into the `components` layer right after Tailwind, so Tailwind's base styles do not reset them.

The skill installs per machine and is not committed: from `sites/mainweb`, run `npx skills@latest add vercel-labs/ui --skill ui-sdk`.

## Knowledge graph

[graphify](https://github.com/safishamsi/graphify) builds a graph of the codebase: every file, symbol, and doc heading is a node, and imports, re-exports, calls, and containment are edges. Use it to orient before reading files, not instead of reading them.

The graph is never committed (`graphify-out/` is gitignored). Build it fresh when a task needs it, use it, then delete it. A fresh build is always current, so there is no staleness check.

### Build

`graphify` ships on PyPI as `graphifyy` (two y). If `graphify` is not on your PATH, install it with `uv tool install graphifyy` or `pip install graphifyy`.

From the repo root:

```
rm -rf graphify-out
graphify update .
```

This is AST-only and needs no API key. A cold build of the whole repo (about 1,000 files) takes 3 to 4 minutes, so run it in the background. It writes `graphify-out/graph.json` (the graph, over 5 MB: query it with the CLI, do not read it), `graphify-out/GRAPH_REPORT.md` (corpus size, god nodes, communities: start here), `graphify-out/manifest.json`, and `graphify-out/cache/`. `.graphifyignore` whitelists source files (`.ts`, `.tsx`, `.js`, `.json`, `.sql`, and similar) and `.gitignore` keeps build output, `node_modules/` and `.next/` out.

### Traverse

Run from the repo root.

| Question | Command |
| --- | --- |
| What is this symbol, and what touches it? | `graphify explain "warmPool"` |
| What breaks if I change it? | `graphify affected "protectedProcedure" --depth 3` |
| How do two things connect? | `graphify path "trpc.tsx" "trpc.ts"` |
| Where is anything about a topic? | `graphify query "stripe payments" --budget 1500` |

- `explain` and `affected` are the most reliable. They take a name exactly as it appears in the code.
- `query` matches node labels by keyword, so it favours doc headings; phrase it with names from the code (`checkin`, `reconcileMyPayments`), not prose.
- A warning that a match was ambiguous means several nodes share the name. Use a more specific one, such as the file name.

### Limits

- Edges come from static imports. Dynamic `import()`, tRPC calls from the client (`api.x.y.useQuery`), and Next.js route conventions do not show up as edges. "No path found" does not mean two things are unrelated.
- Aliases like `export const createTRPCRouter = t.router` and procedures defined as object properties inside a router (`reconcileMyPayments`) are not nodes. Use grep for those, or `explain` a top-level symbol in the same file (`graphify explain "stripeClients"` for `routers/stripe/client.ts`).
- `explain` finds symbols, not files. File names work with `affected` and `path`.
- Communities are numbered, not named. Naming them needs an LLM backend (`graphify label .`).
- Treat a graph answer as a pointer. Confirm with `grep` and by reading the file before editing.

### Clean up

When the task is done, delete it so it cannot go stale or reach a commit:

```
rm -rf graphify-out
```
