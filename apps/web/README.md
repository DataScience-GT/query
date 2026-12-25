# Main website (`web`)

The public DS@GT site and the signed-in portal: Next.js App Router on port 3001. The portal is the `(portal)` route group, and NextAuth and the Connect RPC proxy (`/api/rpc`, forwarded to the Go service) live here too.

[Full reference](../../docs/apps/web.md)

```bash
pnpm --filter web dev      # http://localhost:3001
pnpm --filter web build
pnpm --filter web lint
pnpm --filter web typecheck
```
