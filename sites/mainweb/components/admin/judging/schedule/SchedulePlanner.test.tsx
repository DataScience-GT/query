import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import { BackupNote } from "./SchedulePlanner";
import type { SolvedPreview } from "./format";

// Rendered to markup, as CpsatPanel.test.tsx does. The planner reaches the
// tRPC hooks only when it renders, so the module is stubbed to import.
Object.assign(globalThis, { React });

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("@/lib/trpc", () => ({ trpc: {} }));

type Backup = Extract<SolvedPreview, { solver: "cp-sat" }>;

const built = (over: Partial<Backup>) =>
  ({
    solver: "cp-sat",
    solverStatus: "feasible",
    judging: { judges: 3, presentations: 4, unassigned: 1, source: "cp-sat" },
    ...over,
  }) as Backup;

describe("BackupNote", () => {
  it("names the backup solver, how sure it is, and what it did for the judges", () => {
    const html = renderToStaticMarkup(<BackupNote result={built({})} />);
    expect(html).toContain("Built with the backup solver");
    expect(html).toContain("The built-in solver could not build a schedule");
    expect(html).toContain("It was the best found in the time limit.");
    expect(html).toContain("CP-SAT gave 3 of 4 presentations a judge, from 3 judges.");
  });

  it("says when CP-SAT proved the schedule cannot be beaten", () => {
    const html = renderToStaticMarkup(
      <BackupNote result={built({ solverStatus: "optimal" })} />,
    );
    expect(html).toContain("It proved no schedule does better.");
  });
});
