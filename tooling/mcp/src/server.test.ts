import { fileURLToPath } from "node:url";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StdioClientTransport } from "@modelcontextprotocol/sdk/client/stdio.js";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

// The first code-graph call in the server parses every file.
vi.setConfig({ testTimeout: 60_000 });

const server = fileURLToPath(new URL("./server.ts", import.meta.url));

let client: Client;

beforeAll(async () => {
  client = new Client({ name: "query-mcp-test", version: "0.0.0" });
  await client.connect(
    new StdioClientTransport({
      command: process.execPath,
      args: [server],
      // A neutral environment: this test must not see or need a database.
      env: {
        PATH: process.env.PATH ?? "",
        SystemRoot: process.env.SystemRoot ?? "",
      },
      stderr: "pipe",
    }),
  );
}, 30_000);

afterAll(async () => {
  await client?.close();
});

const text = (result: unknown) =>
  (result as { content: { text: string }[] }).content[0].text;

describe("query MCP server over stdio", () => {
  it("lists every tool", async () => {
    const { tools } = await client.listTools();
    expect(tools.map((t) => t.name).sort()).toEqual([
      "code_deps",
      "code_impact",
      "code_outline",
      "code_symbol",
      "conventions",
      "docs_read",
      "docs_search",
      "routes",
      "run_check",
      "workspace",
    ]);
  });

  it("answers workspace", async () => {
    const out = text(
      await client.callTool({ name: "workspace", arguments: {} }),
    );
    expect(out).toContain("@query/auth  packages/auth");
    expect(out).toContain("@query/mcp  tooling/mcp");
  });

  it("serves the conventions doc and refuses outside paths", async () => {
    expect(
      text(await client.callTool({ name: "conventions", arguments: {} })),
    ).toContain("## Branch flow");
    const escape = await client.callTool({
      name: "docs_read",
      arguments: { path: "../x" },
    });
    expect(escape.isError).toBe(true);
  });

  it("answers the code graph tools", async () => {
    const call = async (name: string, args: Record<string, unknown>) =>
      text(await client.callTool({ name, arguments: args }));
    expect(await call("code_symbol", { name: "RpcProvider" })).toContain(
      "sites/mainweb/lib/rpc/client.tsx",
    );
    expect(
      await call("code_outline", { path: "sites/mainweb/lib/rpc/client.tsx" }),
    ).toContain("export function RpcProvider");
    expect(
      await call("code_deps", {
        path: "sites/mainweb/lib/rpc/client.tsx",
        direction: "importers",
      }),
    ).toContain("<- sites/mainweb/app/(portal)/providers.tsx");
    expect(
      await call("code_impact", {
        target: "sites/mainweb/components/portal/EventCheckIn.tsx",
      }),
    ).toContain("/checkin");
    const bad = await client.callTool({
      name: "code_deps",
      arguments: { path: "sites/mainweb/lib/rpc/client.tsx", depth: 9 },
    });
    expect(bad.isError).toBe(true);
  }, 60_000);

  it("rejects a task outside the four", async () => {
    await expect(
      client.callTool({ name: "run_check", arguments: { task: "format" } }),
    ).resolves.toMatchObject({ isError: true });
  });
});
