import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { JudgingAdminService } from "@query/contract/gen/query/v1/judging_admin_pb";
import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import { JudgingHackerService } from "@query/contract/gen/query/v1/judging_hacker_pb";
import { JudgingResultsService } from "@query/contract/gen/query/v1/judging_results_pb";
import { JudgingScheduleService } from "@query/contract/gen/query/v1/judging_schedule_pb";
import { DangerZone } from "../DangerZone";
import type { Overview } from "../shared";

// Rendered to markup with the Connect hooks stubbed, as in EntriesList.test.tsx:
// a mutation's onSuccess is read off the options its hook was given and called
// directly.

Object.assign(globalThis, { React });

type MutationOptions = { onSuccess?: (result: unknown) => void };

const mocks = vi.hoisted(() => ({
  invalidateQueries: vi.fn(),
  options: {} as Record<string, MutationOptions>,
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useMutation: (method: { localName: string }, options: MutationOptions) => {
    mocks.options[method.localName] = options;
    return {
      isPending: false,
      error: null,
      mutate: () => undefined,
      reset: () => undefined,
    };
  },
}));

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: mocks.invalidateQueries }),
}));

const overview = {
  hackathon: { name: "Spring Build" },
  schedule: undefined,
  counts: {
    evaluations: { total: 0, drafts: 0 },
    rooms: { active: 0, archived: 0 },
  },
} as unknown as Overview;

// Every count a summary line reads, so each onSuccess can build its text.
const result = {
  evaluations: 0,
  drafts: 0,
  placements: 0,
  claimLinks: 0,
  unclaimedMembers: 0,
  rooms: 0,
  announcements: 0,
  entries: 0,
  challenges: 0,
  groups: 0,
  rubricItems: 0,
  judges: 0,
  scheduleDropped: false,
};

const succeed = (name: string) => {
  renderToStaticMarkup(
    <DangerZone
      hackathonId="11111111-1111-4111-8111-111111111111"
      overview={overview}
    />,
  );
  mocks.options[name]?.onSuccess?.(result);
};

type Invalidation = {
  queryKey?: readonly unknown[];
  predicate?: (query: { queryKey: readonly unknown[] }) => boolean;
};

const invalidations = () =>
  mocks.invalidateQueries.mock.calls.map(([filter]) => filter as Invalidation);
const judging = () => invalidations().filter((call) => call.predicate);
const results = () => invalidations().filter((call) => call.queryKey);

beforeEach(() => {
  mocks.invalidateQueries.mockClear();
  mocks.options = {};
});

describe("DangerZone public results", () => {
  it.each(["dropEvaluations", "resetProjects", "resetAll"])(
    "refetches the public results after %s",
    (name) => {
      succeed(name);

      expect(judging()).toHaveLength(1);
      expect(results()).toEqual([
        {
          queryKey: createConnectQueryKey({
            schema: HackathonContentService.method.getResults,
            cardinality: undefined,
          }),
        },
      ]);
    },
  );

  it.each(["resetLaunch", "dropRooms", "resetSetup"])(
    "leaves the public results alone after %s",
    (name) => {
      succeed(name);

      expect(judging()).toHaveLength(1);
      expect(results()).toEqual([]);
    },
  );
});

describe("DangerZone judging refresh", () => {
  it("refetches every judging query, whichever service holds it, and nothing else", () => {
    succeed("dropEvaluations");
    const predicate = judging()[0]?.predicate;
    expect(predicate).toBeDefined();

    for (const service of [
      JudgingAdminService,
      JudgingDeskService,
      JudgingHackerService,
      JudgingResultsService,
      JudgingScheduleService,
    ]) {
      for (const method of Object.values(service.method)) {
        const queryKey = createConnectQueryKey({
          schema: method,
          cardinality: undefined,
        });
        expect(predicate?.({ queryKey }), method.name).toBe(true);
      }
    }

    const publicResults = createConnectQueryKey({
      schema: HackathonContentService.method.getResults,
      cardinality: undefined,
    });
    expect(predicate?.({ queryKey: publicResults })).toBe(false);
    expect(predicate?.({ queryKey: ["unrelated"] })).toBe(false);
  });
});
