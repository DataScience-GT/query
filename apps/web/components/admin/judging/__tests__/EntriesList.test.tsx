import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { EntriesList } from "../EntriesList";

// Rendered to markup with the Connect hooks stubbed: the web app has no DOM test
// environment, so a mutation's onSuccess is read off the options each hook was
// given and called directly, rather than through a click.

// The root vitest config compiles JSX to React.createElement, and components
// written for Next's automatic runtime do not import React.
Object.assign(globalThis, { React });

type MutationOptions = { onSuccess?: () => void };

const mocks = vi.hoisted(() => ({
  invalidateQueries: vi.fn(),
  options: {} as Record<string, MutationOptions>,
  entry: {
    id: "entry-1",
    source: "portal",
    title: "Tidewater",
    submissionUrl: undefined,
    deletedAt: undefined,
    prizeIneligible: false,
    appointments: 0,
    completeEvaluations: 0,
    members: [],
    challenges: [],
    checkInFlags: [],
  },
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) =>
    method.localName === "listEntries"
      ? {
          data: {
            entries: [mocks.entry],
            total: 1,
            page: 1,
            pageSize: 50,
          },
          isLoading: false,
          isError: false,
          isPlaceholderData: false,
          error: null,
          refetch: () => undefined,
        }
      : { data: { challenges: [] } },
  useMutation: (method: { localName: string }, options: MutationOptions) => {
    mocks.options[method.localName] = options;
    return {
      isPending: false,
      variables: undefined,
      error: null,
      mutate: () => undefined,
    };
  },
}));

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: mocks.invalidateQueries }),
}));

type Invalidation = {
  queryKey?: readonly unknown[];
  predicate?: (query: { queryKey: readonly unknown[] }) => boolean;
};

const invalidations = () =>
  mocks.invalidateQueries.mock.calls.map(([filter]) => filter as Invalidation);
const judging = () => invalidations().filter((call) => call.predicate);
const results = () => invalidations().filter((call) => call.queryKey);

const succeed = (name: string) => {
  renderToStaticMarkup(
    <EntriesList hackathonId="11111111-1111-4111-8111-111111111111" />,
  );
  mocks.options[name]?.onSuccess?.();
};

beforeEach(() => {
  mocks.invalidateQueries.mockClear();
  mocks.options = {};
});

describe("EntriesList public results", () => {
  // Each of these changes what hackathon.getResults returns, and the portal
  // keeps that query fresh for minutes, so the public copy has to be dropped
  // along with the judging screens (as the Results tab does for eligibility).
  it.each(["setPrizeEligibility", "removeEntry", "restoreEntry"])(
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

  it.each(["setEntryChallenges", "dismissCheckInFlag"])(
    "leaves the public results alone after %s",
    (name) => {
      succeed(name);

      expect(judging()).toHaveLength(1);
      expect(results()).toEqual([]);
    },
  );
});
