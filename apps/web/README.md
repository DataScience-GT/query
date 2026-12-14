# Main website (`web`)

Public DS@GT site and the authenticated portal (Next.js App Router on port 3001).

**Full reference:** [docs/apps/web.md](../../docs/apps/web.md)

```bash
pnpm --filter web dev      # http://localhost:3001
pnpm --filter web build
pnpm --filter web lint
pnpm --filter web typecheck
```

The portal is the `(portal)` route group in this app, not a separate workspace. Connect RPC (`/api/rpc`, forwarded to the Go service), NextAuth, and the Stripe webhook (forwarded to Go) all live here.
