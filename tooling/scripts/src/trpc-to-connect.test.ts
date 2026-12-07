import { execFileSync, spawnSync } from "node:child_process";
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterAll, describe, expect, it } from "vitest";

import type { Contract } from "./trpc-to-connect.ts";
import { convert, loadContract, report } from "./trpc-to-connect.ts";

// ports: none. The codemod is new; each case is one rewrite shape.

const root = path.resolve(import.meta.dirname, "../../..");
const script = path.join(import.meta.dirname, "trpc-to-connect.ts");

/** A map of procedure to [generated file, service, method], as the trpc-map files hold. */
const routesOf = (
  entries: Record<string, [file: string, service: string, method: string]>,
): Contract["routes"] =>
  new Map(
    Object.entries(entries).map(([procedure, [file, service, method]]) => [
      procedure,
      { file, service, method },
    ]),
  );

/**
 * The user service alone, so the cases hold whatever else packages/contract/trpc-map
 * maps by now: anything outside it is unmapped here. Its generated code is the real
 * user_pb that the typecheck cases compile against.
 */
const contract: Contract = {
  routes: routesOf({
    "user.me": ["query/v1/user_pb", "UserService", "me"],
    "user.getPortalContext": [
      "query/v1/user_pb",
      "UserService",
      "getPortalContext",
    ],
    "user.updateProfile": ["query/v1/user_pb", "UserService", "updateProfile"],
  }),
  generated: loadContract(path.join(root, "packages/contract")).generated,
};
const run = (source: string, file = "x.tsx", c: Contract = contract) =>
  convert(source, file, c);

/** A contract with two services, one of them in two files, and no generated code. */
const synthetic = (
  generated: Contract["generated"] = () => undefined,
): Contract => ({
  generated,
  routes: routesOf({
    "judging.admin.list": [
      "query/v1/judging_admin_pb",
      "JudgingAdminService",
      "list",
    ],
    "judging.admin.get": [
      "query/v1/judging_admin_pb",
      "JudgingAdminService",
      "get",
    ],
    "judging.desk.projects": [
      "query/v1/judging_desk_pb",
      "JudgingDeskService",
      "projects",
    ],
  }),
});

const SHAPES = [
  {
    name: "a query with no input, options and enabled",
    file: "query.tsx",
    typechecks: true,
    input: `import { trpc } from "@/lib/trpc";

export function Name({ ready }: { ready: boolean }) {
  const { data } = trpc.user.me.useQuery(undefined, { enabled: ready });
  const plain = trpc.user.getPortalContext.useQuery();
  return <span>{data?.name ?? plain.data?.role}</span>;
}
`,
    output: `import { useQuery } from "@connectrpc/connect-query";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

export function Name({ ready }: { ready: boolean }) {
  const { data } = useQuery(UserService.method.me, undefined, { enabled: ready });
  const plain = useQuery(UserService.method.getPortalContext);
  return <span>{data?.name ?? plain.data?.role}</span>;
}
`,
  },
  {
    name: "a mutation, and invalidate with and without input",
    file: "mutate.tsx",
    typechecks: true,
    input: `import { trpc } from "@/lib/trpc";

export function Save({ name }: { name: string }) {
  const utils = trpc.useUtils();
  const save = trpc.user.updateProfile.useMutation({
    onSuccess: () => utils.user.me.invalidate(),
  });
  const keep = () => utils.user.updateProfile.invalidate({ name });
  return (
    <button onClick={() => save.mutate({ name })} onBlur={keep}>
      Save
    </button>
  );
}
`,
    output: `import { useMutation, createConnectQueryKey } from "@connectrpc/connect-query";
import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { useQueryClient } from "@tanstack/react-query";

export function Save({ name }: { name: string }) {
  const queryClient = useQueryClient();
  const save = useMutation(UserService.method.updateProfile, {
    onSuccess: () => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: UserService.method.me, cardinality: undefined }) }),
  });
  const keep = () => queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: UserService.method.updateProfile, input: { name }, cardinality: undefined }) });
  return (
    <button onClick={() => save.mutate({ name })} onBlur={keep}>
      Save
    </button>
  );
}
`,
  },
  {
    name: "setData with an updater, setData with input and getData",
    file: "setdata.tsx",
    typechecks: true,
    input: `import { trpc } from "@/lib/trpc";

export function Rename() {
  const utils = trpc.useUtils();
  const rename = () => {
    utils.user.me.setData(undefined, (old) => old && { ...old, name: "New" });
    utils.user.updateProfile.setData({ name: "a" }, () => undefined);
  };
  return <button onClick={rename}>Rename</button>;
}
`,
    output: `import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { createConnectQueryKey, useTransport } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

export function Rename() {
  const queryClient = useQueryClient();
  const transport = useTransport();
  const rename = () => {
    queryClient.setQueryData(createConnectQueryKey({ schema: UserService.method.me, input: {}, transport, cardinality: "finite" }), (old) => old && { ...old, name: "New" });
    queryClient.setQueryData(createConnectQueryKey({ schema: UserService.method.updateProfile, input: { name: "a" }, transport, cardinality: "finite" }), () => undefined);
  };
  return <button onClick={rename}>Rename</button>;
}
`,
  },
  {
    name: "skipToken as the input, and reset",
    file: "skip.tsx",
    typechecks: true,
    input: `import { skipToken } from "@tanstack/react-query";
import { trpc } from "@/lib/trpc";

export function Maybe({ id }: { id?: string }) {
  const portal = trpc.user.getPortalContext.useQuery(id ? undefined : skipToken, {
    staleTime: 60_000,
  });
  const utils = trpc.useUtils();
  return <button onClick={() => utils.user.getPortalContext.reset()}>{portal.data?.role}</button>;
}
`,
    output: `import { skipToken, useQueryClient } from "@tanstack/react-query";
import { useQuery, createConnectQueryKey } from "@connectrpc/connect-query";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

export function Maybe({ id }: { id?: string }) {
  const portal = useQuery(UserService.method.getPortalContext, id ? undefined : skipToken, {
    staleTime: 60_000,
  });
  const queryClient = useQueryClient();
  return <button onClick={() => queryClient.resetQueries({ queryKey: createConnectQueryKey({ schema: UserService.method.getPortalContext, cardinality: undefined }) })}>{portal.data?.role}</button>;
}
`,
  },
  {
    name: "fetch and prefetch, with and without options",
    file: "fetch.tsx",
    typechecks: true,
    input: `import { trpc } from "@/lib/trpc";

export function Load() {
  const utils = trpc.useUtils();
  const load = async () => {
    const me = await utils.user.me.fetch();
    const again = await utils.user.me.fetch(undefined, { staleTime: 0 });
    return me.email + again.email;
  };
  return <button onClick={load}>Load</button>;
}
`,
    output: `import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { createQueryOptions, useTransport } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

export function Load() {
  const queryClient = useQueryClient();
  const transport = useTransport();
  const load = async () => {
    const me = await queryClient.fetchQuery(createQueryOptions(UserService.method.me, undefined, { transport }));
    const again = await queryClient.fetchQuery({ ...createQueryOptions(UserService.method.me, undefined, { transport }), ...{ staleTime: 0 } });
    return me.email + again.email;
  };
  return <button onClick={load}>Load</button>;
}
`,
  },
  {
    name: "RouterOutputs and RouterInputs",
    file: "types.ts",
    typechecks: true,
    input: `import type { RouterInputs, RouterOutputs } from "@query/api";

export type Me = RouterOutputs["user"]["me"];
export type Role = RouterOutputs["user"]["getPortalContext"]["role"];
export type ProfileName = RouterInputs["user"]["updateProfile"]["name"];
export type Profile = RouterInputs["user"]["updateProfile"];
`,
    output: `import type { UserServiceMeResponse, UserServiceGetPortalContextResponse, UserServiceUpdateProfileRequestSchema } from "@query/contract/gen/query/v1/user_pb";
import type { MessageInitShape } from "@bufbuild/protobuf";

export type Me = UserServiceMeResponse;
export type Role = UserServiceGetPortalContextResponse["role"];
export type ProfileName = MessageInitShape<typeof UserServiceUpdateProfileRequestSchema>["name"];
export type Profile = MessageInitShape<typeof UserServiceUpdateProfileRequestSchema>;
`,
  },
  {
    name: "trpcErrorMessage and error codes",
    file: "errors.tsx",
    typechecks: true,
    input: `import { trpc } from "@/lib/trpc";
import { trpcErrorMessage } from "@/lib/trpc-error";

export function Failing() {
  const save = trpc.user.updateProfile.useMutation({
    onError: (e) => console.log(trpcErrorMessage(e, "Could not save.")),
  });
  const conflict = save.error?.data?.code === "CONFLICT";
  return (
    <p>
      {trpcErrorMessage(save.error, "Try again.")} {String(conflict)}
    </p>
  );
}
`,
    output: `import { useMutation } from "@connectrpc/connect-query";
import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { errorText } from "@/lib/rpc/errors";
import { Code } from "@connectrpc/connect";

export function Failing() {
  const save = useMutation(UserService.method.updateProfile, {
    onError: (e) => console.log(errorText(e) || "Could not save."),
  });
  const conflict = save.error?.code === Code.AlreadyExists;
  return (
    <p>
      {(save.error ? errorText(save.error) : "") || "Try again."} {String(conflict)}
    </p>
  );
}
`,
  },
  {
    name: "a hook name the file already uses, and a query client it already has",
    file: "imports.tsx",
    typechecks: true,
    input: `import { useQuery, useQueryClient } from "@tanstack/react-query";
import { trpc } from "@/lib/trpc";

export function Both() {
  const queryClient = useQueryClient();
  const utils = trpc.useUtils();
  const mine = trpc.user.me.useQuery();
  const other = useQuery({ queryKey: ["other"], queryFn: async () => 1 });
  const refresh = () => {
    void utils.user.me.invalidate();
    void queryClient.clear();
  };
  return (
    <button onClick={refresh}>
      {mine.data?.id}
      {other.data}
    </button>
  );
}
`,
    output: `import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useQuery as useQueryConnect, createConnectQueryKey } from "@connectrpc/connect-query";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

export function Both() {
  const queryClient = useQueryClient();
  const mine = useQueryConnect(UserService.method.me);
  const other = useQuery({ queryKey: ["other"], queryFn: async () => 1 });
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: UserService.method.me, cardinality: undefined }) });
    void queryClient.clear();
  };
  return (
    <button onClick={refresh}>
      {mine.data?.id}
      {other.data}
    </button>
  );
}
`,
  },
  {
    name: "what it cannot decide",
    file: "marks.tsx",
    typechecks: false,
    input: `import { trpc } from "@/lib/trpc";

export function Marks() {
  const utils = trpc.useUtils();
  const unmapped = trpc.points.me.summary.useQuery();
  const [suspended] = trpc.user.me.useSuspenseQuery();
  const busy = utils.user.me.isFetching();
  const me = trpc.user.me.useQuery<number>();
  const f = () => { void 1; trpc.points.me.checkIn.useQuery(); };
  return <div>{String(busy)}{unmapped.data}{suspended.id}{me.data}</div>;
}
`,
    output: `import { trpc } from "@/lib/trpc";
import { useSuspenseQuery } from "@connectrpc/connect-query";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

export function Marks() {
  const utils = trpc.useUtils();
  // TODO(connect): no tRPC map entry for points.me.summary
  const unmapped = trpc.points.me.summary.useQuery();
  // TODO(connect): useSuspenseQuery returns the query, not [data, query]
  const [suspended] = useSuspenseQuery(UserService.method.me);
  // TODO(connect): utils.user.me.isFetching has no rewrite
  const busy = utils.user.me.isFetching();
  // TODO(connect): useQuery has type arguments, which connect-query infers
  const me = trpc.user.me.useQuery<number>();
  const f = () => { void 1; /* TODO(connect): no tRPC map entry for points.me.checkIn */ trpc.points.me.checkIn.useQuery(); };
  return <div>{String(busy)}{unmapped.data}{suspended.id}{me.data}</div>;
}
`,
  },
];

describe("rewrite shapes", () => {
  it.each(SHAPES)("$name", ({ file, input, output }) => {
    const result = run(input, file);
    expect(result.output).toBe(output);
    // A second run finds nothing left to do.
    const again = run(result.output, file);
    expect(again.output).toBe(result.output);
    expect(again.rewrites).toEqual({});
  });

  it("marks what it cannot decide, one line above the statement", () => {
    const { todos } = run(SHAPES.at(-1)?.input ?? "");
    expect(todos.map((t) => `${t.line} ${t.kind}: ${t.reason}`)).toEqual([
      "5 unmapped: no tRPC map entry for points.me.summary",
      "6 manual: useSuspenseQuery returns the query, not [data, query]",
      "7 manual: utils.user.me.isFetching has no rewrite",
      "8 manual: useQuery has type arguments, which connect-query infers",
      "9 unmapped: no tRPC map entry for points.me.checkIn",
    ]);
  });
});

describe("the output", () => {
  /** What tsrs says about the files, as a project that sees mainweb's packages. */
  const typecheck = (files: Record<string, string>) => {
    const dir = mkdtempSync(path.join(tmpdir(), "trpc-to-connect-"));
    try {
      for (const [name, text] of Object.entries(files))
        writeFileSync(path.join(dir, name), text);
      symlinkSync(
        path.join(root, "sites/mainweb/node_modules"),
        path.join(dir, "node_modules"),
      );
      writeFileSync(
        path.join(dir, "tsconfig.json"),
        JSON.stringify({
          compilerOptions: {
            target: "ES2023",
            lib: ["ES2023", "DOM"],
            module: "ESNext",
            moduleResolution: "Bundler",
            jsx: "react-jsx",
            strict: true,
            noEmit: true,
            skipLibCheck: true,
            types: [],
            paths: { "@/*": [path.join(root, "sites/mainweb/*")] },
          },
          include: ["*.ts", "*.tsx"],
        }),
      );
      const tsrs = path.join(import.meta.dirname, "../node_modules/.bin/tsrs");
      const run = spawnSync(tsrs, ["-p", dir], { encoding: "utf8" });
      return `${run.status} ${run.stdout}${run.stderr}`.trim();
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  };

  it("typechecks against the user.proto methods", () => {
    const files = SHAPES.filter((s) => s.typechecks).map((s) => [
      s.file,
      s.output,
    ]);
    expect(typecheck(Object.fromEntries(files))).toBe("0");
  }, 60_000);

  it("would fail on a method the proto does not have", () => {
    expect(
      typecheck({
        "bad.tsx": SHAPES[0].output.replace("method.me", "method.nope"),
      }),
    ).toContain("Property 'nope' does not exist");
  }, 60_000);
});

describe("services other than user", () => {
  it("invalidates every method of a service for a whole router", () => {
    const { output, todos } = run(
      `import { trpc } from "@/lib/trpc";
export function A() {
  const utils = trpc.useUtils();
  return () => utils.judging.admin.invalidate();
}
export function B() {
  const utils = trpc.useUtils();
  return () => utils.judging.invalidate();
}
`,
      "x.tsx",
      synthetic(),
    );
    expect(output).toContain(
      "queryClient.invalidateQueries({ queryKey: createConnectQueryKey({ schema: JudgingAdminService, cardinality: undefined }) })",
    );
    expect(todos.map((t) => t.reason)).toEqual([
      "utils.judging spans more than one service",
    ]);
    // B keeps its utils, since one call is left.
    expect(output).toContain("const utils = trpc.useUtils();");
  });

  const generated: Contract["generated"] = () => ({
    methods: new Map([
      [
        "JudgingAdminService",
        new Map([
          [
            "list",
            {
              input: "JudgingAdminListRequest",
              output: "JudgingAdminListResponse",
            },
          ],
          [
            "get",
            {
              input: "JudgingAdminGetRequest",
              output: "JudgingAdminGetResponse",
            },
          ],
        ]),
      ],
    ]),
    fields: new Map([
      ["JudgingAdminListResponse", ["items"]],
      ["JudgingAdminGetResponse", ["rooms", "total"]],
    ]),
  });

  it("reads an array output through `items`, and leaves an object's fields alone", () => {
    const { output, todos } = run(
      `import type { RouterOutputs } from "@query/api";
type Row = RouterOutputs["judging"]["admin"]["list"][number];
type Rooms = RouterOutputs["judging"]["admin"]["get"]["rooms"];
type Whole = RouterOutputs["judging"]["admin"]["list"];
`,
      "x.ts",
      synthetic(generated),
    );
    expect(output).toContain(
      'type Row = JudgingAdminListResponse["items"][number];',
    );
    expect(output).toContain('type Rooms = JudgingAdminGetResponse["rooms"];');
    // A bare array type could be the array or an object holding it.
    expect(output).toContain("type Whole = JudgingAdminListResponse;");
    expect(todos).toHaveLength(1);
    expect(todos[0].reason).toContain("wraps its array in `items`");
  });

  it("rewrites hooks before the generated code exists, and marks types", () => {
    const { output, todos } = run(
      `import type { RouterOutputs } from "@query/api";
import { trpc } from "@/lib/trpc";
type Row = RouterOutputs["judging"]["admin"]["list"][number];
export const q = () => trpc.judging.admin.list.useQuery({ id: 1 });
`,
      "x.tsx",
      synthetic(),
    );
    expect(output).toContain(
      "useQuery(JudgingAdminService.method.list, { id: 1 })",
    );
    expect(todos.map((t) => t.reason)).toEqual([
      "query/v1/judging_admin_pb has no JudgingAdminService.list yet; run buf generate",
    ]);
  });

  it("keeps the layout of a call that spans lines", () => {
    const { output } = run(
      `import { trpc } from "@/lib/trpc";
export const q = () =>
  trpc.judging.admin.get.useQuery(
    { id: 1 },
    { enabled: true },
  );
`,
      "x.tsx",
      synthetic(),
    );
    expect(output).toContain(
      "useQuery(\n    JudgingAdminService.method.get,\n    { id: 1 },\n    { enabled: true },\n  )",
    );
  });

  it("puts a marker in a comment when the statement shares its line", () => {
    const { output } = run(
      `import { trpc } from "@/lib/trpc";
export const f = () => { void 1; trpc.points.me.checkIn.useQuery(); };
`,
    );
    expect(output).toContain(
      "{ void 1; /* TODO(connect): no tRPC map entry for points.me.checkIn */ trpc.points.me.checkIn.useQuery(); }",
    );
  });
});

describe("the command", () => {
  const dir = mkdtempSync(path.join(tmpdir(), "trpc-to-connect-cli-"));
  afterAll(() => rmSync(dir, { recursive: true, force: true }));
  const source = SHAPES[0].input;
  const cli = (...args: string[]) =>
    execFileSync(process.execPath, [script, ...args], { encoding: "utf8" });

  it("reports on a dry run and changes nothing", () => {
    mkdirSync(path.join(dir, "nested"));
    writeFileSync(path.join(dir, "nested/a.tsx"), source);
    writeFileSync(
      path.join(dir, "b.tsx"),
      `import { trpc } from "@/lib/trpc";\nexport const q = () => trpc.fixture.unmapped.useQuery();\n`,
    );
    const out = cli("--dry-run", dir);
    expect(out).toContain("2 files read, 2 would change, 0 failed to parse");
    expect(out).toContain("rewrites: hook 2");
    expect(out).toContain(
      "unmapped (no trpc-map entry): 1 uses of 1 procedures (fixture 1)",
    );
    expect(readFileSync(path.join(dir, "nested/a.tsx"), "utf8")).toBe(source);
  });

  it("writes the files, and a second run changes nothing", () => {
    expect(cli(dir)).toContain("2 files read, 2 changed");
    expect(readFileSync(path.join(dir, "nested/a.tsx"), "utf8")).toBe(
      SHAPES[0].output,
    );
    expect(cli(dir)).toContain("2 files read, 0 changed");
  });

  it("names a file it cannot parse and exits 1", () => {
    writeFileSync(path.join(dir, "broken.ts"), "const = ;");
    expect(() => cli(dir)).toThrow();
  });

  it("formats a summary by what was rewritten and what is left", () => {
    expect(
      report(
        {
          read: 3,
          changed: ["a.tsx"],
          failed: [],
          rewrites: { hook: 4, utils: 1 },
          todos: [
            {
              file: "a.tsx",
              line: 7,
              kind: "manual",
              reason: "useInfiniteQuery has no rewrite",
            },
            {
              file: "a.tsx",
              line: 9,
              kind: "unmapped",
              reason: "no tRPC map entry for hackathon.list",
            },
          ],
          leftovers: [
            {
              file: "a.tsx",
              line: 1,
              text: 'import { trpc } from "@/lib/trpc";',
            },
          ],
        },
        true,
        false,
      ),
    ).toBe(
      [
        "3 files read, 1 would change, 0 failed to parse",
        "rewrites: hook 4, utils 1",
        "unmapped (no trpc-map entry): 1 uses of 1 procedures (hackathon 1)",
        "cannot decide: 1",
        "  a.tsx:7 useInfiniteQuery has no rewrite",
        "still naming tRPC, its types or the old backend (not marked): 1 lines in 1 files",
      ].join("\n"),
    );
  });
});
