import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type * as ConnectQuery from "@connectrpc/connect-query";
import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { JudgingScheduleServiceAdviceSchema } from "@query/contract/gen/query/v1/judging_schedule_pb";
import { PlanAdvice } from "../PlanAdvice";

// Rendered to markup with the Connect hooks stubbed, as JudgesPanel.test.tsx
// does: these check what each advice shows and disables, not clicks.
Object.assign(globalThis, { React });

const mocks = vi.hoisted(() => ({
  readOnly: false,
  pending: false,
  error: null as ConnectError | null,
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => mocks.readOnly,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<typeof ConnectQuery>()),
  useMutation: () => ({
    isPending: mocks.pending,
    error: mocks.error,
    mutate: () => undefined,
  }),
}));

const advice = [
  {
    kind: "judges",
    message: "3 presentations would have no judge.",
  },
  {
    kind: "unusedTables",
    message: "16 tables won't be used with 4 table judges.",
    action: { type: "archiveTables", roomIds: ["a", "b"] },
  },
  {
    kind: "moreTables",
    message: "General finishes last.",
    action: {
      type: "addTables",
      challengeId: "c",
      buildingId: "b",
      count: 3,
    },
  },
  {
    kind: "sponsorRoom",
    message: "Sponsor Alpha decides when judging ends.",
    action: {
      type: "addRooms",
      rooms: [{ challengeId: "c", buildingId: "b", name: "Alpha 2" }],
    },
  },
].map((a) => create(JudgingScheduleServiceAdviceSchema, a));

const render = (list = advice) =>
  renderToStaticMarkup(
    <PlanAdvice hackathonId="h" advice={list} onChanged={() => undefined} />,
  );

beforeEach(() => {
  mocks.readOnly = false;
  mocks.pending = false;
  mocks.error = null;
});

describe("PlanAdvice", () => {
  it("shows nothing when there is no advice", () => {
    expect(render([])).toBe("");
  });

  it("gives each advice with an action a button that says what it does", () => {
    const html = render();
    expect(html).toContain("3 presentations would have no judge.");
    expect(html).toContain(">Archive 2 tables</button>");
    expect(html).toContain(">Add 3 tables</button>");
    expect(html).toContain(">Add room</button>");
    expect(html).toContain("It will be called Alpha 2.");
    expect(html.match(/<button/g)).toHaveLength(3);
  });

  it("disables the buttons while a change is pending or read-only", () => {
    mocks.pending = true;
    expect(render()).toContain("Working…");
    mocks.pending = false;
    mocks.readOnly = true;
    expect(render().match(/<button[^>]* disabled=""/g)).toHaveLength(3);
  });

  it("shows the error a change gave", () => {
    mocks.error = new ConnectError(
      "Table 4 has 1 scheduled presentation.",
      Code.FailedPrecondition,
    );
    const html = render();
    expect(html).toContain('role="alert"');
    expect(html).toContain("Table 4 has 1 scheduled presentation.");
  });
});
