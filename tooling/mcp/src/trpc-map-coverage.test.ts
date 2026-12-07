import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { procedures } from "./api.ts";
import { ROOT } from "./source.ts";
import { check, readMaps, readProtos } from "./trpc-map-coverage.ts";

const ROUTER = `
export const appRouter = createTRPCRouter({
  user: createTRPCRouter({
    me: protectedProcedure.query(() => 1),
    update: protectedProcedure.mutation(() => 1),
  }),
  ping: publicProcedure.query(() => 1),
});
`;

const PROTO = `
syntax = "proto3";
service UserService {
  // The scanner must not read this: rpc Ghost(A) returns (B) {}
  rpc Me(UserServiceMeRequest) returns (UserServiceMeResponse) {
    option idempotency_level = NO_SIDE_EFFECTS;
    option (query.v1.access) = ACCESS_SIGNED_IN;
  }
  rpc Update(UserServiceUpdateRequest) returns (UserServiceUpdateResponse) {
    option (query.v1.evicts) = "user:*";
  }
  rpc Ping(PingRequest) returns (PingResponse);
}
`;

const entry = (method: string) => ({
  file: "query/v1/user_pb",
  service: "UserService",
  method,
});

let dir: string;
const maps = (files: Record<string, unknown>) => {
  mkdirSync(join(dir, "trpc-map"), { recursive: true });
  for (const [name, body] of Object.entries(files))
    writeFileSync(join(dir, "trpc-map", name), JSON.stringify(body));
  return readMaps(join(dir, "trpc-map"));
};

const run = (files: Record<string, unknown>, proto = PROTO) => {
  mkdirSync(join(dir, "proto/query/v1"), { recursive: true });
  writeFileSync(join(dir, "proto/query/v1/user.proto"), proto);
  writeFileSync(join(dir, "root.ts"), ROUTER);
  return check(
    procedures(join(dir, "root.ts")),
    maps(files),
    readProtos(join(dir, "proto")),
  );
};

beforeEach(() => {
  dir = mkdtempSync(join(tmpdir(), "trpc-map-"));
});
afterEach(() => rmSync(dir, { recursive: true, force: true }));

describe("trpc-map coverage", () => {
  const all = {
    "user.json": {
      "user.me": entry("me"),
      "user.update": entry("update"),
      ping: entry("ping"),
    },
  };

  it("reads each procedure's method and its idempotency level", () => {
    // Ping is a query in a method with no body, so it is not NO_SIDE_EFFECTS.
    const report = run(all);
    expect(report.mapped).toBe(3);
    expect(report.unmapped).toEqual([]);
    expect(report.problems).toEqual([
      "ping is a tRPC query but UserService.Ping lacks NO_SIDE_EFFECTS",
    ]);
  });

  it("is clean once the query method is marked NO_SIDE_EFFECTS", () => {
    const report = run(
      all,
      PROTO.replace(
        "rpc Ping(PingRequest) returns (PingResponse);",
        "rpc Ping(PingRequest) returns (PingResponse) { option idempotency_level = NO_SIDE_EFFECTS; }",
      ),
    );
    expect(report).toMatchObject({
      mapped: 3,
      idempotencyOk: 3,
      queries: 2,
      mutations: 1,
      problems: [],
    });
  });

  it("refuses a mutation that is NO_SIDE_EFFECTS", () => {
    const report = run(
      all,
      PROTO.replace(
        "returns (UserServiceUpdateResponse) {",
        "returns (UserServiceUpdateResponse) { option idempotency_level = NO_SIDE_EFFECTS;",
      ),
    );
    expect(report.problems).toContain(
      "user.update is a tRPC mutation but UserService.Update is NO_SIDE_EFFECTS",
    );
  });

  it("lists procedures with no entry", () => {
    const report = run({ "user.json": { "user.me": entry("me") } });
    expect(report.unmapped).toEqual(["user.update", "ping"]);
    expect(report.mapped).toBe(1);
  });

  it("names a stale entry and a repeated one", () => {
    const report = run({
      "a.json": { "user.me": entry("me"), "gone.x": entry("me") },
      "b.json": { "user.me": entry("me") },
    });
    expect(report.problems).toEqual([
      'duplicate: "user.me" is in a.json and b.json',
      'stale: "gone.x" in a.json is not a procedure',
    ]);
  });

  it("names a method that two procedures share", () => {
    const report = run({
      "user.json": { "user.me": entry("me"), "user.update": entry("me") },
    });
    expect(report.problems).toContain(
      'UserService.Me is the method of both "user.me" and "user.update"',
    );
  });

  it("names an entry whose method no proto declares", () => {
    const report = run({
      "user.json": {
        "user.me": entry("ghost"),
        "user.update": entry("update"),
      },
    });
    expect(report.problems).toEqual([
      "user.me maps to UserService.ghost in query/v1/user_pb, which no proto declares",
    ]);
  });
});

describe("the real maps", () => {
  it("map each procedure they name to a method of the right kind", () => {
    const report = check(
      procedures(),
      readMaps(join(ROOT, "packages/contract/trpc-map")),
      readProtos(join(ROOT, "packages/contract/proto")),
    );
    expect(report.problems).toEqual([]);
    expect(report.mapped).toBeGreaterThan(0);
  });
});
