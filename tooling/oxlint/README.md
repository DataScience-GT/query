# `@query/oxlint-config`

Shared oxlint configs. Each workspace's `oxlint.config.mts` imports them by package name and passes them to `extends`:

```ts
import { base, react } from "@query/oxlint-config";
import { defineConfig } from "oxlint";

export default defineConfig({ extends: [base, react] });
```

Import from the package entry (`index.js`), not the JSON files. Only this package depends on the `jsPlugins` such as `eslint-plugin-turbo`, and `index.js` resolves each one to an absolute path so any workspace can load it.

Keep the `.mts` extension: it stops Node from warning in packages without `"type": "module"`. A `.oxlintrc.json` can only `extends` by relative path, so workspaces use the TS form.

| File | Use |
| --- | --- |
| `base.json` | Shared TypeScript rules, type-aware rules on, warnings fail |
| `react.json` | React and React Compiler rules for apps |
| `next.json` | Next.js apps |
| `react-internal.json` | Packages such as `@query/ui` |

`correctness` is off and every rule is named in these files.

See [docs/tooling.md](../../docs/tooling.md).
