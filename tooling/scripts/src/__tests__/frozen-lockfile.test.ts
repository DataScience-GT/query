import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

const repo = path.resolve(import.meta.dirname, "../../../..");

function read(rel: string) {
  return readFileSync(path.join(repo, rel), "utf8");
}

const disabledFrozenLockfileSetting =
  /^\s*["']?frozenLockfile["']?\s*:\s*(?:(?:!!bool)\s*)?["']?(?:false|no|off|n)["']?(?:\s|#|$)/im;

describe("frozen lockfile installs", () => {
  it("keeps CI installs frozen and does not disable workspace freezing", () => {
    // App Hosting's pnpm buildpack runs `pnpm install` with CI=true and no
    // flag, so a workspace frozenLockfile: false would rewrite a drifted
    // lockfile before buildCommand. Local installs stay unfrozen because
    // pnpm's default outside CI is false.
    expect(read("pnpm-workspace.yaml")).not.toMatch(
      disabledFrozenLockfileSetting,
    );
    expect(read("apphosting.yaml")).toMatch(
      /buildCommand: pnpm install --frozen-lockfile\b/,
    );
    expect(read(".github/workflows/codeql.yml")).toMatch(
      /run: pnpm install --frozen-lockfile\b/,
    );
    expect(read("apphosting.yaml")).not.toMatch(/pnpm install --no-frozen-lockfile/);
    expect(read(".github/workflows/codeql.yml")).not.toMatch(
      /pnpm install --no-frozen-lockfile/,
    );
    expect(read("turbo/generators/config.ts")).toMatch(
      /pnpm install --no-frozen-lockfile/,
    );

    for (const disabledSetting of [
      "frozenLockfile: false",
      "frozenLockfile: False # comment",
      'frozenLockfile: "false"',
      "frozenLockfile: no",
      "frozenLockfile: off",
      "frozenLockfile: n",
      '"frozenLockfile": false',
      "frozenLockfile: !!bool false",
    ]) {
      expect(disabledFrozenLockfileSetting.test(disabledSetting)).toBe(true);
    }
  });
});
