/**
 * Rewrites tRPC client code to connect-query, using the paths in
 * packages/contract/trpc-map:
 *
 *   node tooling/scripts/src/trpc-to-connect.ts [--dry-run] [--verbose] <path>...
 *
 * Each path is a file or a folder of .ts and .tsx files. It rewrites
 *
 *   trpc.a.b.useQuery, useSuspenseQuery, useMutation   to the connect-query hooks
 *   trpc.useUtils() with invalidate, reset, setData,
 *     fetch                                            to useQueryClient()
 *   RouterOutputs[..] and RouterInputs[..]             to the generated types
 *   trpcErrorMessage(e, fallback), e.data?.code == ".." to errorText and Code
 *
 * and fixes the imports. Where it cannot decide it leaves the code as it is and
 * adds a `// TODO(connect): <reason>` line above the statement, so
 * `rg 'TODO\(connect\)'` finds it. Anything else that still names `trpc`
 * (useInfiniteQuery, a server caller) it leaves unmarked: the
 * report counts those lines. Run prettier on the result, since the new code is
 * not wrapped to 80 columns. A second run changes nothing.
 *
 * It does not change what the data looks like: a timestamp is a Timestamp, a null
 * is absent, an array is `data.items`. The typecheck points at those lines.
 */
import {
  existsSync,
  readdirSync,
  readFileSync,
  statSync,
  writeFileSync,
} from "node:fs";
import path from "node:path";
import { parse } from "@babel/parser";

type Node = {
  type: string;
  start: number;
  end: number;
  loc: { start: { line: number } };
  // oxlint-disable-next-line typescript/no-explicit-any
  [key: string]: any;
};

// --- the contract ------------------------------------------------------------

/** One entry of packages/contract/trpc-map: where a tRPC procedure went. */
interface Route {
  file: string;
  service: string;
  method: string;
}

/** What a generated `_pb.ts` file says about its services and messages. */
interface Generated {
  /** service, then method key, to the names of its request and response types. */
  methods: Map<string, Map<string, { input: string; output: string }>>;
  /** message type to its field names. */
  fields: Map<string, string[]>;
}

export interface Contract {
  routes: Map<string, Route>;
  /** The generated file, or undefined while `buf generate` has not made it. */
  generated(file: string): Generated | undefined;
}

const SKIP_KEYS = new Set([
  "loc",
  "extra",
  "range",
  "leadingComments",
  "trailingComments",
  "innerComments",
]);

const parseSource = (source: string, jsx: boolean): Node =>
  parse(source, {
    sourceType: "module",
    plugins: jsx ? ["typescript", "jsx"] : ["typescript"],
  }).program as unknown as Node;

function readGenerated(source: string): Generated {
  const out: Generated = { methods: new Map(), fields: new Map() };
  const schemaOf = (t: Node | undefined): string =>
    t?.exprName?.name?.replace(/Schema$/, "") ?? "";
  for (const stmt of parseSource(source, false).body as Node[]) {
    const decl = stmt.declaration as Node | undefined;
    if (decl?.type === "TSTypeAliasDeclaration") {
      // `export type X = Message<"..."> & { field: ...; }`
      const members: Node[] = decl.typeAnnotation.types?.[1]?.members ?? [];
      out.fields.set(
        decl.id.name,
        members.map((m) => m.key.name),
      );
    } else if (decl?.type === "VariableDeclaration") {
      // `export const S: GenService<{ method: { input: typeof ...Schema; ... } }>`
      const id = decl.declarations[0].id as Node;
      const generic = id.typeAnnotation?.typeAnnotation;
      const service: Node | undefined = (
        generic?.typeArguments ?? generic?.typeParameters
      )?.params[0];
      if (generic?.typeName?.name !== "GenService" || !service) continue;
      const methods = new Map<string, { input: string; output: string }>();
      for (const m of service.members as Node[]) {
        const body: Node[] = m.typeAnnotation.typeAnnotation.members;
        const side = (key: string) =>
          schemaOf(
            body.find((b) => b.key.name === key)?.typeAnnotation.typeAnnotation,
          );
        methods.set(m.key.name, {
          input: side("input"),
          output: side("output"),
        });
      }
      out.methods.set(id.name, methods);
    }
  }
  return out;
}

/** Reads `<contractDir>/trpc-map/*.json`. Generated files are read when asked for. */
export function loadContract(contractDir: string): Contract {
  const routes = new Map<string, Route>();
  const mapDir = path.join(contractDir, "trpc-map");
  for (const name of existsSync(mapDir) ? readdirSync(mapDir).sort() : []) {
    if (!name.endsWith(".json")) continue;
    const map = JSON.parse(readFileSync(path.join(mapDir, name), "utf8"));
    for (const [procedure, route] of Object.entries<Route>(map))
      routes.set(procedure, route);
  }
  const cache = new Map<string, Generated | undefined>();
  return {
    routes,
    generated(file) {
      if (!cache.has(file)) {
        const full = path.join(contractDir, "src/gen", `${file}.ts`);
        cache.set(
          file,
          existsSync(full)
            ? readGenerated(readFileSync(full, "utf8"))
            : undefined,
        );
      }
      return cache.get(file);
    },
  };
}

// --- one file ----------------------------------------------------------------

export interface Todo {
  line: number;
  /** `unmapped` is a procedure with no map entry. `manual` is anything else. */
  kind: "unmapped" | "manual";
  reason: string;
}

export interface Result {
  output: string;
  /** Rewrites by kind: hook, utils, type, error. */
  rewrites: Record<string, number>;
  todos: Todo[];
  /** Lines of the output that still name tRPC, its types or the old backend. */
  leftovers: { line: number; text: string }[];
}

interface Spec {
  imported: string;
  local: string;
  removed?: boolean;
}

interface Import {
  /** Null for an import the rewrite adds. */
  node: Node | null;
  source: string;
  type: boolean;
  specs: Spec[];
  /** Has a default or namespace specifier, so it is left as written. */
  opaque: boolean;
  dirty: boolean;
}

const CONNECT_QUERY = "@connectrpc/connect-query";
const REACT_QUERY = "@tanstack/react-query";
const HOOKS = new Set(["useQuery", "useSuspenseQuery", "useMutation"]);
/** `utils.<path>.<op>` calls that match queries by key, and the QueryClient method. */
const FILTER_OPS: Record<string, string> = {
  invalidate: "invalidateQueries",
  reset: "resetQueries",
};
/** The tRPC error codes the plan maps, and the Connect `Code` member of each. */
const ERROR_CODES: Record<string, string> = {
  UNAUTHORIZED: "Unauthenticated",
  FORBIDDEN: "PermissionDenied",
  NOT_FOUND: "NotFound",
  BAD_REQUEST: "InvalidArgument",
  CONFLICT: "AlreadyExists",
  PRECONDITION_FAILED: "FailedPrecondition",
  TOO_MANY_REQUESTS: "ResourceExhausted",
  PAYLOAD_TOO_LARGE: "ResourceExhausted",
  INTERNAL_SERVER_ERROR: "Internal",
};
const FUNCTIONS = new Set([
  "FunctionDeclaration",
  "FunctionExpression",
  "ArrowFunctionExpression",
  "ObjectMethod",
  "ClassMethod",
]);
const LEFTOVER =
  /\btrpc|RouterOutputs|RouterInputs|from "@query\/(?:api|db)"|PrefetchedPage/;
const isMember = (n: Node) => /MemberExpression$/.test(n.type);
const isUndefined = (n: Node) =>
  n.type === "Identifier" && n.name === "undefined";

export function convert(
  source: string,
  file: string,
  contract: Contract,
): Result {
  const program = parseSource(source, !/\.(?:ts|mts|cts)$/.test(file));
  const rewrites: Record<string, number> = {};
  const todos: Todo[] = [];
  const edits: { start: number; end: number; text: string }[] = [];
  const edit = (start: number, end: number, text: string) =>
    edits.push({ start, end, text });
  const count = (kind: string) => (rewrites[kind] = (rewrites[kind] ?? 0) + 1);

  // One walk gives every node, in source order, with its parent.
  const all: { node: Node; parent: Node | null; key: string }[] = [];
  const parents = new Map<Node, Node>();
  const walk = (value: unknown, parent: Node | null, key: string) => {
    if (!value || typeof value !== "object") return;
    if (Array.isArray(value)) {
      for (const item of value) walk(item, parent, key);
      return;
    }
    const node = value as Node;
    if (typeof node.type !== "string") return;
    all.push({ node, parent, key });
    if (parent) parents.set(node, parent);
    for (const k of Object.keys(node))
      if (!SKIP_KEYS.has(k)) walk(node[k], node, k);
  };
  walk(program, null, "");

  const text = (n: Node) => source.slice(n.start, n.end);
  const fnOf = (n: Node): Node | null => {
    for (let p = parents.get(n); p; p = parents.get(p))
      if (FUNCTIONS.has(p.type)) return p;
    return null;
  };
  /** A read of `name`: not a property name, an object key or an import. */
  const refs = (name: string) =>
    all
      .filter(({ node, parent, key }) => {
        if (node.type !== "Identifier" || node.name !== name || !parent)
          return false;
        if (isMember(parent) && key === "property" && !parent.computed)
          return false;
        if (key === "key" && !parent.computed) return false;
        return !/^Import.*Specifier$/.test(parent.type);
      })
      .map((e) => e.node);

  // --- names the file already uses, by the function that declares them ---
  const bindings: { name: string; scope: Node | null }[] = [];
  const bind = (pattern: Node | null | undefined, scope: Node | null) => {
    if (!pattern) return;
    if (pattern.type === "Identifier")
      bindings.push({ name: pattern.name, scope });
    else if (pattern.type === "ObjectPattern")
      for (const p of pattern.properties as Node[])
        bind(p.type === "RestElement" ? p.argument : p.value, scope);
    else if (pattern.type === "ArrayPattern")
      for (const e of pattern.elements as (Node | null)[]) bind(e, scope);
    else if (pattern.type === "AssignmentPattern") bind(pattern.left, scope);
    else if (pattern.type === "RestElement") bind(pattern.argument, scope);
  };
  for (const { node } of all) {
    if (node.type === "VariableDeclarator") bind(node.id, fnOf(node));
    else if (FUNCTIONS.has(node.type)) {
      for (const p of node.params as Node[]) bind(p, node);
      if (node.type === "FunctionDeclaration") bind(node.id, fnOf(node));
    } else if (/^(?:ClassDeclaration|TSTypeAliasDeclaration)$/.test(node.type))
      bind(node.id, fnOf(node));
    else if (/^Import.*Specifier$/.test(node.type)) bind(node.local, null);
  }
  const inFile = (name: string) => bindings.some((b) => b.name === name);
  /** Whether `name` is declared at the top of the file or inside `fn`. */
  const taken = (fn: Node, name: string) =>
    bindings.some(
      (b) =>
        b.name === name &&
        (b.scope === null ||
          (b.scope.start >= fn.start && b.scope.end <= fn.end)),
    );

  // --- imports: read once, edited by name, written back at the end ---
  const imports: Import[] = [];
  for (const stmt of program.body as Node[]) {
    if (stmt.type !== "ImportDeclaration") continue;
    const specs = stmt.specifiers as Node[];
    imports.push({
      node: stmt,
      source: stmt.source.value,
      type: stmt.importKind === "type",
      opaque: specs.some(
        (s) => s.type !== "ImportSpecifier" || s.importKind === "type",
      ),
      dirty: false,
      specs: specs
        .filter((s) => s.type === "ImportSpecifier")
        .map((s) => ({
          imported: s.imported.name ?? s.imported.value,
          local: s.local.name,
        })),
    });
  }
  const importedAs = (match: (source: string) => boolean, name: string) =>
    imports
      .filter((i) => match(i.source))
      .flatMap((i) => i.specs)
      .filter((s) => s.imported === name && !s.removed)
      .map((s) => s.local);
  /** The local name of `name` from `module`, adding the import if it is missing. */
  const use = (module: string, name: string, type = false): string => {
    const have = importedAs((s) => s === module, name)[0];
    if (have) return have;
    const local = inFile(name) ? `${name}Connect` : name;
    bindings.push({ name: local, scope: null });
    let into = imports.find(
      (i) => i.source === module && !i.opaque && i.type === type,
    );
    if (!into) {
      into = {
        node: null,
        source: module,
        type,
        specs: [],
        opaque: false,
        dirty: true,
      };
      imports.push(into);
    }
    into.specs.push({ imported: name, local });
    into.dirty = true;
    return local;
  };
  /** Takes `local` out of its import when every read of it was rewritten. */
  const dropImport = (local: string, done: Set<Node>) => {
    if (!refs(local).every((r) => done.has(r))) return;
    for (const i of imports)
      for (const s of i.specs)
        if (s.local === local && !i.opaque) {
          s.removed = true;
          i.dirty = true;
        }
  };

  // --- TODO markers, one line above the statement ---
  const statementOf = (n: Node): Node => {
    let cur = n;
    for (;;) {
      const p = parents.get(cur);
      if (
        !p ||
        /^(?:Program|BlockStatement|TSModuleBlock|StaticBlock|SwitchCase)$/.test(
          p.type,
        )
      )
        return cur;
      cur = p;
    }
  };
  const marked = new Set<string>();
  const todo = (n: Node, reason: string, kind: Todo["kind"] = "manual") => {
    const stmt = statementOf(n);
    if (marked.has(`${stmt.start}:${reason}`)) return;
    marked.add(`${stmt.start}:${reason}`);
    todos.push({ line: n.loc.start.line, kind, reason });
    const marker = `// TODO(connect): ${reason}`;
    const lineStart = source.lastIndexOf("\n", stmt.start - 1) + 1;
    const indent = source.slice(lineStart, stmt.start);
    const above = source.slice(0, lineStart).split("\n").at(-2)?.trim();
    if (above === marker) return; // an earlier run left it
    if (indent.trim() === "")
      edit(lineStart, lineStart, `${indent}${marker}\n`);
    else {
      const inline = `/* TODO(connect): ${reason} */ `;
      if (!source.slice(0, stmt.start).endsWith(inline))
        edit(stmt.start, stmt.start, inline);
    }
  };

  // --- routes ---
  /** `a.b.c` as `{ root: a, props: [b, c] }`, or null for any other expression. */
  const chain = (n: Node): { root: Node; props: string[] } | null => {
    const props: string[] = [];
    let cur = n;
    while (cur.type === "MemberExpression" && !cur.computed) {
      if (cur.property.type !== "Identifier") return null;
      props.unshift(cur.property.name);
      cur = cur.object;
    }
    return cur.type === "Identifier" && props.length
      ? { root: cur, props }
      : null;
  };
  const route = (procedure: string, at: Node): Route | null => {
    const found = contract.routes.get(procedure);
    if (!found) todo(at, `no tRPC map entry for ${procedure}`, "unmapped");
    return found ?? null;
  };
  const genModule = (r: Route) => `@query/contract/gen/${r.file}`;
  /** `UserService.method.me`, with the service imported. */
  const methodOf = (r: Route) =>
    `${use(genModule(r), r.service)}.method.${r.method}`;

  const trpcNames = importedAs((s) => /(?:^|\/)trpc$/.test(s), "trpc");
  const done = new Set<Node>();

  // --- hooks: trpc.a.b.useQuery(input, options) ---
  for (const { node: call } of all) {
    const c = call.type === "CallExpression" ? chain(call.callee) : null;
    if (!c || !trpcNames.includes(c.root.name)) continue;
    const hook = c.props.at(-1) ?? "";
    if (!HOOKS.has(hook) || c.props.length < 2) continue;
    const r = route(c.props.slice(0, -1).join("."), call);
    if (!r) continue;
    if (call.typeArguments ?? call.typeParameters) {
      todo(call, `${hook} has type arguments, which connect-query infers`);
      continue;
    }
    const open = source.indexOf("(", call.callee.end);
    const first = call.arguments[0] as Node | undefined;
    const gap = first ? source.slice(open + 1, first.start) : "";
    edit(call.callee.start, call.callee.end, use(CONNECT_QUERY, hook));
    // The method goes first, on its own line when the call already spans lines.
    edit(
      open + 1,
      open + 1,
      !first
        ? methodOf(r)
        : gap !== "" && gap.trim() === ""
          ? `${gap}${methodOf(r)},`
          : `${methodOf(r)}, `,
    );
    if (
      hook === "useSuspenseQuery" &&
      parents.get(call)?.id?.type === "ArrayPattern"
    )
      todo(call, "useSuspenseQuery returns the query, not [data, query]");
    done.add(c.root);
    count("hook");
  }

  // --- utils: const utils = trpc.useUtils(), then utils.a.b.invalidate(input) ---
  /** The function's own `const x = hook()`, or a name for a new one. */
  const hookConst = (fn: Node, module: string, hook: string, base: string) => {
    const local = importedAs((s) => s === module, hook)[0];
    for (const s of (fn.body?.body ?? []) as Node[]) {
      const d: Node | undefined =
        s.type === "VariableDeclaration" ? s.declarations[0] : undefined;
      if (
        local &&
        d?.init?.callee?.name === local &&
        d.id.type === "Identifier"
      )
        return { name: d.id.name as string, found: true };
    }
    let name = base;
    while (taken(fn, name))
      name = `connect${name[0].toUpperCase()}${name.slice(1)}`;
    return { name, found: false };
  };
  /** The route a `utils.<procedure>` names, or the service when it names a whole router. */
  const target = (
    procedure: string,
    at: Node,
  ): { schema: string; leaf: boolean } | null => {
    const r = contract.routes.get(procedure);
    if (r) return { schema: methodOf(r), leaf: true };
    const under = [...contract.routes].filter(([p]) =>
      p.startsWith(`${procedure}.`),
    );
    if (!under.length) {
      route(procedure, at);
      return null;
    }
    const sample = under[0][1];
    const same = (x: Route) =>
      x.file === sample.file && x.service === sample.service;
    const whole =
      [...contract.routes.values()].filter(same).length === under.length;
    if (under.every(([, x]) => same(x)) && whole)
      return { schema: use(genModule(sample), sample.service), leaf: false };
    todo(at, `utils.${procedure} spans more than one service`);
    return null;
  };

  const prop = (key: string, value: string) =>
    key === value ? key : `${key}: ${value}`;
  for (const { node: declarator } of all) {
    const init = declarator.init as Node | undefined;
    if (
      declarator.type !== "VariableDeclarator" ||
      init?.type !== "CallExpression"
    )
      continue;
    const c = chain(init.callee);
    if (!c || !trpcNames.includes(c.root.name)) continue;
    if (c.props.length !== 1 || !/^use(?:Utils|Context)$/.test(c.props[0]))
      continue;
    const decl = parents.get(declarator) as Node;
    const fn = fnOf(declarator);
    if (
      declarator.id.type !== "Identifier" ||
      decl.declarations.length !== 1 ||
      !fn
    ) {
      todo(init, "useUtils() is not a plain `const utils = trpc.useUtils()`");
      continue;
    }
    const utils = declarator.id.name as string;
    const client = hookConst(fn, REACT_QUERY, "useQueryClient", "queryClient");
    const transport = hookConst(fn, CONNECT_QUERY, "useTransport", "transport");
    let needsTransport = false;
    let used = 0;
    let left = 0;

    for (const ref of refs(utils)) {
      if (ref === declarator.id || ref.start < fn.start || ref.start >= fn.end)
        continue;
      // The chain from `utils` to its call: utils.a.b.invalidate(args)
      let top: Node = ref;
      const props: string[] = [];
      for (
        let p = parents.get(top);
        p && isMember(p) && p.object === top;
        p = parents.get(top)
      ) {
        if (p.computed || p.property.type !== "Identifier") break;
        props.push(p.property.name);
        top = p;
      }
      const op = props.at(-1) ?? "";
      const call = parents.get(top) as Node;
      const isCall = call?.type === "CallExpression" && call.callee === top;
      const args: Node[] = isCall ? call.arguments : [];
      const wanted = FILTER_OPS[op] || op === "fetch" || op === "setData";
      // undefined: not a call this rewrites. null: `target` has left a marker.
      const goal =
        isCall && wanted
          ? target(props.slice(0, -1).join("."), top)
          : undefined;

      /** [text with no arguments, head, tail, mid]: the arguments keep their own text. */
      const shape = (): [string, string, string, string?] | null => {
        if (!goal || (!goal.leaf && (args.length || !FILTER_OPS[op])))
          return null;
        const m = goal.schema;
        const T = transport.name;
        const keyFn = () => use(CONNECT_QUERY, "createConnectQueryKey");
        if (FILTER_OPS[op] && args.length <= 1) {
          const head = `${client.name}.${FILTER_OPS[op]}({ queryKey: ${keyFn()}({ schema: ${m}`;
          const tail = ", cardinality: undefined }) })";
          return [`${head}${tail}`, `${head}, input: `, tail];
        }
        const withTransport = `${prop("transport", T)}`;
        if (op === "setData" && args.length === 2) {
          const head = `${client.name}.setQueryData(${keyFn()}({ schema: ${m}, input: `;
          needsTransport = true;
          return [
            "",
            head,
            ")",
            `, ${withTransport}, cardinality: "finite" }), `,
          ];
        }
        if (op === "fetch" && args.length <= 2) {
          const options = `${use(CONNECT_QUERY, "createQueryOptions")}(${m}`;
          const opts = `{ ${withTransport} }`;
          const fetch = `${client.name}.fetchQuery`;
          needsTransport = true;
          return args.length === 2
            ? ["", `${fetch}({ ...${options}, `, " })", `, ${opts}), ...`]
            : [
                `${fetch}(${options}, undefined, ${opts}))`,
                `${fetch}(${options}, `,
                `, ${opts}))`,
              ];
        }
        return null;
      };
      const plan = shape();
      if (!plan) {
        left++;
        const name = `${utils}${props.length ? `.${props.join(".")}` : ""}`;
        if (goal === undefined) todo(top, `${name} has no rewrite`);
        else if (goal)
          todo(top, `${name} is called in a shape that has no rewrite`);
        continue;
      }
      const [none, head, tail, mid] = plan;
      const [a, b] = args;
      if (!a) edit(top.start, call.end, none);
      else {
        // A hook that read no input keyed its query with an empty message.
        const empty = isUndefined(a) && op === "setData";
        edit(top.start, empty ? a.end : a.start, empty ? `${head}{}` : head);
        if (b && mid !== undefined) edit(a.end, b.start, mid);
        edit((b ?? a).end, call.end, tail);
      }
      used++;
      count("utils");
    }

    // Take `utils` out unless something still reads it.
    const lineStart = source.lastIndexOf("\n", decl.start - 1) + 1;
    const indent = source.slice(lineStart, decl.start);
    const lines: string[] = [];
    if (used && !client.found)
      lines.push(
        `const ${client.name} = ${use(REACT_QUERY, "useQueryClient")}();`,
      );
    if (needsTransport && !transport.found)
      lines.push(
        `const ${transport.name} = ${use(CONNECT_QUERY, "useTransport")}();`,
      );
    if (left) {
      if (lines.length)
        edit(decl.end, decl.end, `\n${indent}${lines.join(`\n${indent}`)}`);
    } else {
      done.add(c.root);
      if (lines.length) edit(decl.start, decl.end, lines.join(`\n${indent}`));
      else
        edit(
          lineStart,
          source[decl.end] === "\n" ? decl.end + 1 : decl.end,
          "",
        );
    }
  }
  for (const { node: call, parent } of all) {
    // trpc.useUtils() that is not the initializer of a const, such as trpc.useUtils().a.invalidate()
    const c = call.type === "CallExpression" ? chain(call.callee) : null;
    if (
      c &&
      trpcNames.includes(c.root.name) &&
      /^use(?:Utils|Context)$/.test(c.props.join(".")) &&
      parent?.type !== "VariableDeclarator"
    )
      todo(call, "useUtils() is not a plain `const utils = trpc.useUtils()`");
  }
  for (const local of trpcNames) dropImport(local, done);

  // --- types: RouterOutputs["a"]["b"][number] ---
  const typeKinds = new Map<string, "output" | "input">([
    ...importedAs(() => true, "RouterOutputs").map(
      (n) => [n, "output"] as const,
    ),
    ...importedAs(() => true, "RouterInputs").map((n) => [n, "input"] as const),
  ]);
  const typeRefs = new Set<Node>();
  for (const { node, parent } of all) {
    if (node.type !== "TSIndexedAccessType") continue;
    if (parent?.type === "TSIndexedAccessType" && parent.objectType === node)
      continue;
    const levels: Node[] = [];
    let root = node;
    while (root.type === "TSIndexedAccessType") {
      levels.unshift(root);
      root = root.objectType;
    }
    const kind =
      root.type === "TSTypeReference"
        ? typeKinds.get(root.typeName?.name)
        : undefined;
    if (!kind) continue;
    // string index types name the path; `[number]` and anything else end it
    const parts = levels.map((l) =>
      l.indexType.type === "TSLiteralType" &&
      l.indexType.literal.type === "StringLiteral"
        ? (l.indexType.literal.value as string)
        : null,
    );
    const named = parts.findIndex((p) => p === null);
    const path = parts.slice(0, named === -1 ? undefined : named);
    let k = path.findIndex((_, i) =>
      contract.routes.has(path.slice(0, i + 1).join(".")),
    );
    if (k === -1) {
      const name = path.join(".");
      const router = [...contract.routes.keys()].some((p) =>
        p.startsWith(`${name}.`),
      );
      if (router || !name)
        todo(node, "this type is a whole router, not one procedure");
      else todo(node, `no tRPC map entry for ${name}`, "unmapped");
      continue;
    }
    k++;
    const r = contract.routes.get(path.slice(0, k).join(".")) as Route;
    const g = contract.generated(r.file);
    const m = g?.methods.get(r.service)?.get(r.method);
    if (!g || !m) {
      todo(
        node,
        `${r.file} has no ${r.service}.${r.method} yet; run buf generate`,
      );
      continue;
    }
    const rest = parts.slice(k);
    let replacement: string;
    if (kind === "input") {
      const shape = use("@bufbuild/protobuf", "MessageInitShape", true);
      replacement = `${shape}<typeof ${use(genModule(r), `${m.input}Schema`, true)}>`;
    } else {
      replacement = use(genModule(r), m.output, true);
      const fields = g.fields.get(m.output) ?? [];
      const wrapper =
        fields.length === 1 && /^(?:items|value)$/.test(fields[0])
          ? fields[0]
          : null;
      if (wrapper && rest.length > 0 && rest[0] === null)
        replacement += `["${wrapper}"]`;
      else if (wrapper && rest.length === 0)
        todo(
          node,
          `the response wraps its ${wrapper === "items" ? "array" : "value"} in \`${wrapper}\`, so a bare type may need ["${wrapper}"]`,
        );
    }
    edit(root.start, levels[k - 1].end, replacement);
    typeRefs.add(root.typeName);
    count("type");
  }
  for (const local of typeKinds.keys()) dropImport(local, typeRefs);

  // --- errors: trpcErrorMessage(e, fallback) and e.data?.code === "CODE" ---
  const simple = (n: Node): boolean =>
    !n.extra?.parenthesized &&
    (n.type === "Identifier" ||
      n.type === "ThisExpression" ||
      (isMember(n) && !n.computed && simple(n.object)));
  const messageCalls = new Set<Node>();
  for (const { node: call, parent } of all) {
    if (call.type !== "CallExpression" || call.callee.type !== "Identifier")
      continue;
    if (
      !importedAs(
        (s) => /(?:^|\/)trpc-error$/.test(s),
        "trpcErrorMessage",
      ).includes(call.callee.name)
    )
      continue;
    const [a, b] = call.arguments as Node[];
    if (
      call.arguments.length !== 2 ||
      !simple(a) ||
      b.type === "SpreadElement"
    ) {
      todo(call, "trpcErrorMessage has an unusual call shape");
      continue;
    }
    const text2 = use("@/lib/rpc/errors", "errorText");
    // An onError handler's own argument is never null: the fallback then needs no guard.
    const handler = fnOf(call);
    const given =
      a.type === "Identifier" &&
      handler?.params[0]?.name === a.name &&
      parents.get(handler as Node)?.key?.name === "onError";
    const wrap = /^(?:Logical|Binary|Unary|Await|TSAs|Member)/.test(
      parent?.type ?? "",
    );
    const fallback =
      /^(?:StringLiteral|TemplateLiteral|Identifier|MemberExpression|CallExpression)$/.test(
        b.type,
      );
    edit(call.start, a.start, `${wrap ? "(" : ""}${given ? `${text2}(` : "("}`);
    edit(
      a.end,
      b.start,
      given
        ? `) || ${fallback ? "" : "("}`
        : ` ? ${text2}(${text(a)}) : "") || ${fallback ? "" : "("}`,
    );
    edit(b.end, call.end, `${fallback ? "" : ")"}${wrap ? ")" : ""}`);
    messageCalls.add(call.callee);
    count("error");
  }
  for (const local of importedAs(
    (s) => /(?:^|\/)trpc-error$/.test(s),
    "trpcErrorMessage",
  ))
    dropImport(local, messageCalls);

  // e.data?.code: tRPC put the code in `data`, Connect puts it on the error.
  const isCodeRead = (n: Node) =>
    isMember(n) &&
    !n.computed &&
    n.property.name === "code" &&
    isMember(n.object) &&
    !n.object.computed &&
    n.object.property.name === "data";
  const codeReads = new Set(all.map((e) => e.node).filter(isCodeRead));
  for (const { node: cmp } of all) {
    if (cmp.type !== "BinaryExpression" || !/^[!=]==?$/.test(cmp.operator))
      continue;
    const [read, lit] = codeReads.has(cmp.left)
      ? [cmp.left, cmp.right]
      : [cmp.right, cmp.left];
    if (!codeReads.has(read) || lit.type !== "StringLiteral") continue;
    codeReads.delete(read);
    const data = read.object as Node;
    const member = ERROR_CODES[lit.value];
    if (!member || !simple(data.object)) {
      todo(
        cmp,
        member
          ? "the tRPC error code is read from a complex expression"
          : `the tRPC code ${lit.value} has no Connect code in the plan`,
      );
      continue;
    }
    edit(data.object.end, read.end, data.optional ? "?.code" : ".code");
    edit(lit.start, lit.end, `${use("@connectrpc/connect", "Code")}.${member}`);
    count("error");
  }
  for (const read of codeReads)
    if (/(?:^|\.)(?:e|err|error)$|Error$/.test(text(read.object.object)))
      todo(
        read,
        "a tRPC error code is read here; a Connect error has `code`, a number of `Code`",
      );

  // --- imports back to text ---
  const importText = (i: Import) =>
    `import ${i.type ? "type " : ""}{ ${i.specs
      .filter((s) => !s.removed)
      .map((s) =>
        s.imported === s.local ? s.imported : `${s.imported} as ${s.local}`,
      )
      .join(", ")} } from "${i.source}";`;
  const gone = (i: Import) => i.dirty && i.specs.every((s) => s.removed);
  const added: string[] = [];
  for (const i of imports) {
    if (!i.dirty) continue;
    if (!i.node) added.push(importText(i));
    else if (!gone(i)) edit(i.node.start, i.node.end, importText(i));
    else
      edit(
        i.node.start,
        source[i.node.end] === "\n" ? i.node.end + 1 : i.node.end,
        "",
      );
  }
  if (added.length) {
    // After the last import that stays; if none stays, where the first one was.
    const kept = imports.filter((i) => i.node && !gone(i)).at(-1)?.node;
    const first = imports.find((i) => i.node)?.node;
    const text = added.join("\n");
    if (kept) edit(kept.end, kept.end, `\n${text}`);
    else if (first) edit(first.start, first.start, `${text}\n`);
    else {
      const end = program.directives?.at(-1)?.end;
      edit(end ?? 0, end ?? 0, end ? `\n${text}` : `${text}\n`);
    }
  }

  // --- apply: forward, insertions before a replacement that starts at the same place ---
  edits.sort(
    (x, y) => x.start - y.start || x.end - x.start - (y.end - y.start),
  );
  let output = "";
  let at = 0;
  for (const e of edits) {
    if (e.start < at)
      throw new Error(`${file}: two rewrites overlap at offset ${e.start}`);
    output += source.slice(at, e.start) + e.text;
    at = e.end;
  }
  output += source.slice(at);

  const leftovers = output
    .split("\n")
    .map((line, i) => ({ line: i + 1, text: line.trim() }))
    .filter(
      (l) => LEFTOVER.test(l.text) && !l.text.startsWith("// TODO(connect)"),
    );
  todos.sort((a, b) => a.line - b.line);
  return { output, rewrites, todos, leftovers };
}

// --- the command ---------------------------------------------------------------

const SKIPPED_DIRS = new Set(["node_modules", ".next", ".turbo", ".git"]);

function sourceFiles(target: string): string[] {
  if (statSync(target).isFile()) return [target];
  return readdirSync(target)
    .sort()
    .flatMap((name) => {
      const full = path.join(target, name);
      if (SKIPPED_DIRS.has(name)) return [];
      if (statSync(full).isDirectory()) return sourceFiles(full);
      return /\.tsx?$/.test(name) && !name.endsWith(".d.ts") ? [full] : [];
    });
}

interface Summary {
  read: number;
  changed: string[];
  failed: string[];
  rewrites: Record<string, number>;
  todos: (Todo & { file: string })[];
  leftovers: { file: string; line: number; text: string }[];
}

export function report(s: Summary, dryRun: boolean, verbose: boolean): string {
  const unmapped = s.todos.filter((t) => t.kind === "unmapped");
  const manual = s.todos.filter((t) => t.kind === "manual");
  const procedures = new Map<string, number>();
  for (const t of unmapped) {
    const name = t.reason.replace(/^no tRPC map entry for /, "");
    procedures.set(name, (procedures.get(name) ?? 0) + 1);
  }
  const routers = new Map<string, number>();
  for (const [name, uses] of procedures) {
    const top = name.split(".")[0];
    routers.set(top, (routers.get(top) ?? 0) + uses);
  }
  const rewritten = Object.entries(s.rewrites)
    .map(([k, n]) => `${k} ${n}`)
    .join(", ");
  const files = new Set(s.leftovers.map((l) => l.file));
  const lines = [
    `${s.read} files read, ${s.changed.length} ${dryRun ? "would change" : "changed"}, ${s.failed.length} failed to parse`,
    `rewrites: ${rewritten || "none"}`,
    `unmapped (no trpc-map entry): ${unmapped.length} uses of ${procedures.size} procedures${
      routers.size
        ? ` (${[...routers].map(([r, n]) => `${r} ${n}`).join(", ")})`
        : ""
    }`,
    `cannot decide: ${manual.length}`,
    ...manual.map((t) => `  ${t.file}:${t.line} ${t.reason}`),
    `still naming tRPC, its types or the old backend (not marked): ${s.leftovers.length} lines in ${files.size} files`,
    ...s.failed.map((f) => `failed: ${f}`),
  ];
  if (verbose) {
    lines.push(...unmapped.map((t) => `  ${t.file}:${t.line} ${t.reason}`));
    lines.push(...s.leftovers.map((l) => `  ${l.file}:${l.line} ${l.text}`));
  }
  return lines.join("\n");
}

if (import.meta.main) {
  const args = process.argv.slice(2);
  const targets = args.filter((a) => !a.startsWith("--"));
  if (!targets.length) {
    console.error(
      "usage: trpc-to-connect.ts [--dry-run] [--verbose] <path>...",
    );
    process.exit(2);
  }
  const dryRun = args.includes("--dry-run");
  const root = path.resolve(import.meta.dirname, "../../..");
  const contract = loadContract(path.join(root, "packages/contract"));
  const summary: Summary = {
    read: 0,
    changed: [],
    failed: [],
    rewrites: {},
    todos: [],
    leftovers: [],
  };
  for (const file of targets.flatMap(sourceFiles)) {
    const name = path.relative(process.cwd(), file);
    const before = readFileSync(file, "utf8");
    summary.read++;
    let result: Result;
    try {
      result = convert(before, file, contract);
    } catch (error) {
      summary.failed.push(
        `${name}: ${(error as Error).message.split("\n")[0]}`,
      );
      continue;
    }
    for (const [kind, n] of Object.entries(result.rewrites))
      summary.rewrites[kind] = (summary.rewrites[kind] ?? 0) + n;
    summary.todos.push(...result.todos.map((t) => ({ ...t, file: name })));
    summary.leftovers.push(
      ...result.leftovers.map((l) => ({ ...l, file: name })),
    );
    if (result.output === before) continue;
    summary.changed.push(name);
    if (!dryRun) writeFileSync(file, result.output);
  }
  console.log(report(summary, dryRun, args.includes("--verbose")));
  process.exitCode = summary.failed.length ? 1 : 0;
}
