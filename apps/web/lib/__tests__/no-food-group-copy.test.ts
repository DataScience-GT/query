import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

// Hackers know their flower as a "bloom". "Food group" is the internal name and
// stays in identifiers (foodGroup, food_group), never in copy they can read.
const ROOT = fileURLToPath(new URL("../../../..", import.meta.url));
const HACKER_FACING = [
  "apps/web/components/hackathon",
  "apps/web/components/volunteer",
  "apps/web/components/admin/hackathons/VolunteersTab.tsx",
  "apps/web/lib/volunteer-blocks.ts",
  "apps/web/lib/volunteer-csv.ts",
  "packages/event-kit/src/components/VolunteersSection.tsx",
  "apps/web/app/(portal)/hackathons",
  "apps/web/app/(portal)/hacklytics",
  "apps/web/app/(portal)/dashboard",
  "apps/web/lib/hackathon-next-step.ts",
  "packages/auth/src/email.ts",
  "tooling/scripts/src/discord-register-metadata.ts",
];
// A space or hyphen between the words, so foodGroup and food_group pass.
const PHRASE = /food[ -]+group/i;

const sourcesIn = (path: string): string[] =>
  statSync(join(ROOT, path)).isFile()
    ? [path]
    : readdirSync(join(ROOT, path), { recursive: true, encoding: "utf8" })
        .filter((f) => /\.tsx?$/.test(f) && !f.includes(".test."))
        .map((f) => join(path, f));

const withoutComments = (source: string) =>
  source.replace(/\/\*[\s\S]*?\*\//g, "").replace(/(^|\s)\/\/.*$/gm, "$1");

describe("hacker-facing copy", () => {
  it("scans real files in every listed place", () => {
    for (const path of HACKER_FACING) expect(sourcesIn(path), path).not.toEqual([]);
  });

  it('never says "food group"', () => {
    const hits = HACKER_FACING.flatMap(sourcesIn).flatMap((file) =>
      withoutComments(readFileSync(join(ROOT, file), "utf8"))
        .split("\n")
        .filter((line) => PHRASE.test(line))
        .map((line) => `${file}: ${line.trim()}`),
    );
    expect(hits).toEqual([]);
  });
});
