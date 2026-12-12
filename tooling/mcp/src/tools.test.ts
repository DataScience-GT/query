import {
  copyFileSync,
  mkdirSync,
  mkdtempSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { describe, expect, it, vi } from "vitest";

import { checkArgs, dbRefusal, guardRefusal } from "./check.ts";
import { docsRead, docsSearch } from "./docs.ts";
import { fillPattern } from "./graph.ts";
import { isClientFile, routes } from "./routes.ts";
import { findClose, parseChain, ROOT, splitTop } from "./source.ts";
import { workspaces } from "./workspace.ts";

// The readers scan the whole repo; give them room when the suite is busy.
vi.setConfig({ testTimeout: 30_000 });

// These run the real readers against this repo, so each asserts on something
// that exists today. If one fails after a refactor, the reader and the repo
// disagree: fix whichever is wrong.

describe("scanner", () => {
  it("splits on top-level commas only, through strings and regexes", () => {
    const pieces = splitTop(
      'a: f(1, 2), b: "x, y", c: /[,\']/.test(z), d: `${1 + 2},`',
    );
    expect(pieces.map((p) => p.text.split(":")[0])).toEqual([
      "a",
      "b",
      "c",
      "d",
    ]);
  });

  it("matches brackets past an apostrophe inside a regex literal", () => {
    const text = `x(/[a']/, ")")`;
    expect(findClose(text, 1)).toBe(text.length - 1);
  });

  it("reads a call chain", () => {
    const chain = parseChain(
      "isAdmin.input(z.object({})).use(audit).mutation(async () => 1)",
    );
    expect(chain.head).toBe("isAdmin");
    expect(chain.calls.map((c) => c.name)).toEqual([
      "input",
      "use",
      "mutation",
    ]);
  });
});

describe("workspace", () => {
  it("lists packages with internal dependencies in both directions", () => {
    const all = workspaces();
    const auth = all.find((ws) => ws.name === "@query/auth");
    expect(auth?.path).toBe("packages/auth");
    expect(auth?.dependsOn).toContain("@query/core");
    const core = all.find((ws) => ws.name === "@query/core");
    expect(core?.dependedOnBy).toContain("@query/auth");
    expect(all.map((ws) => ws.path)).toContain("tooling/mcp");
  });
});

describe("docs", () => {
  it("finds the contributing guide and reads it", () => {
    expect(docsSearch("branching dev main")).toContain("docs/contributing.md");
    expect(docsRead("docs/contributing.md")).toContain("# Contributing");
  });

  it("rejects paths outside the repo and files outside the docs set", () => {
    expect(() => docsRead("../package.json")).toThrow(/outside the repository/);
    expect(() => docsRead("docs/../../etc/passwd")).toThrow(
      /outside the repository/,
    );
    // Absolute paths outside the repo, written for the platform running this.
    const absolute =
      process.platform === "win32" ? "C:\\Windows\\win.ini" : "/etc/hosts";
    expect(() => docsRead(absolute)).toThrow(/outside the repository/);
    expect(() => docsRead(resolve(ROOT, "..", "outside.md"))).toThrow(
      /outside the repository/,
    );
    expect(() => docsRead("package.json")).toThrow(/Not a documentation file/);
  });
});

describe("routes", () => {
  const all = routes();
  const find = (url: string) => all.find((r) => r.url === url);

  it("puts portal and auth pages in their route groups", () => {
    expect(find("/dashboard")?.group).toBe("(portal)");
    expect(find("/login")?.group).toBe("(auth)");
    expect(find("/")?.group).toBe("(none)");
  });

  it("reports route handlers with their methods and dynamic segments", () => {
    const ping = find("/api/ping")?.files[0];
    expect(ping?.kind).toBe("route");
    expect(ping?.methods).toContain("GET");
    expect(find("/hackathons/[id]")).toBeDefined();
  });

  it("tells client pages from server pages", () => {
    expect(
      find("/dashboard")?.files.find((f) => f.kind === "page")?.client,
    ).toBe(false);
    expect(
      all.some((r) => r.files.some((f) => f.kind === "page" && f.client)),
    ).toBe(true);
    expect(isClientFile('// c\n/* d */\n"use client";\nimport x')).toBe(true);
    expect(isClientFile('import x\n"use client"')).toBe(false);
  });
});

describe("run_check", () => {
  it("accepts only the four tasks and real workspace names", () => {
    expect(checkArgs("lint", "@query/auth")).toEqual([
      "turbo",
      "run",
      "lint",
      "--filter=@query/auth",
    ]);
    expect(() => checkArgs("deploy")).toThrow(/Unknown task/);
    expect(() => checkArgs("lint", "web && calc")).toThrow(/Unknown workspace/);
  });

  it("refuses test and build against a remote database, allows local or unset", () => {
    const neon = {
      DATABASE_URL: "postgres://u:p@ep-x.us-east-2.aws.neon.tech/db",
    };
    expect(dbRefusal("test", neon)).toMatch(/neon\.tech/);
    expect(
      dbRefusal("build", {
        TEST_DATABASE_URL: "postgres://u:p@db.example.com/x",
      }),
    ).toMatch(/not a local/);
    expect(dbRefusal("test", { DATABASE_URL: "not a url" })).toMatch(
      /unparseable/,
    );
    expect(
      dbRefusal("test", { DATABASE_URL: "postgres://u:p@localhost:5432/pgx" }),
    ).toBeNull();
    expect(
      dbRefusal("test", { DATABASE_URL: "postgres://u:p@[::1]:5432/pgx" }),
    ).toBeNull();
    for (const host of ["db", "postgres"])
      expect(
        dbRefusal("test", { DATABASE_URL: `postgres://u:p@${host}:5432/app` }),
      ).toBeNull();
    expect(dbRefusal("test", {})).toBeNull();
    expect(dbRefusal("lint", neon)).toBeNull();
  });
});

describe("export patterns", () => {
  it("substitutes every star in a target, as Node does", () => {
    expect(fillPattern("./src/*/*.ts", "x")).toBe("./src/x/x.ts");
  });
});

describe("run_check local-services guard", () => {
  // A copy of the guard rooted in a temp folder, so its env files are ours and
  // the real .env files are never read or written.
  const sandbox = (files: Record<string, string>) => {
    const dir = mkdtempSync(join(tmpdir(), "mcp-guard-"));
    mkdirSync(join(dir, "tooling/scripts/src"), { recursive: true });
    const guard = join(dir, "tooling/scripts/src/guard-local.ts");
    copyFileSync(resolve(ROOT, "tooling/scripts/src/guard-local.ts"), guard);
    for (const [name, text] of Object.entries(files)) {
      mkdirSync(join(dir, name, ".."), { recursive: true });
      writeFileSync(join(dir, name), text);
    }
    return { dir, guard };
  };
  const clean = { PATH: process.env.PATH, SystemRoot: process.env.SystemRoot };
  const remote =
    "DATABASE_URL=postgres://u:p@ep-x.us-east-2.aws.neon.tech/db\n";

  it("refuses a remote URL that only an env file holds", () => {
    for (const file of [
      ".env",
      "sites/mainweb/.env",
      "sites/mainweb/.env.local",
    ]) {
      const { dir, guard } = sandbox({ [file]: remote });
      try {
        expect(guardRefusal("test", clean, guard)).toMatch(/neon.tech/);
        expect(guardRefusal("build", clean, guard)).toMatch(
          /Refusing to run build/,
        );
        expect(guardRefusal("lint", clean, guard)).toBeNull();
      } finally {
        rmSync(dir, { recursive: true, force: true });
      }
    }
  });

  it("allows a local URL in an env file", () => {
    const { dir, guard } = sandbox({
      ".env": "DATABASE_URL=postgres://u:p@localhost:5434/neondb\n",
    });
    try {
      expect(guardRefusal("test", clean, guard)).toBeNull();
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});
