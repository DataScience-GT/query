import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { RepoCheckSection } from "../RepoCheckSection";

// Rendered to markup with the Connect hooks stubbed, as EntriesList.test.tsx does.
Object.assign(globalThis, { React });

type MutationOptions = { onSuccess?: () => void };

const mocks = vi.hoisted(() => ({
  invalidateQueries: vi.fn(),
  options: {} as Record<string, MutationOptions>,
  flag: {
    entryId: "entry-1",
    title: "Tidewater",
    repoOwner: "team",
    repoName: "app",
    outcome: "late",
    pushedAt: "2026-02-08T13:00:00.000Z",
    lastOutcome: "unreadable",
    repos: [
      {
        owner: "team",
        repo: "app",
        outcome: "late",
        pushedAt: "2026-02-08T13:00:00.000Z",
        evidence: {
          commits: [
            {
              sha: "abcdef123456",
              message: "last minute fix",
              author: "Ada",
              committedAt: "1999-01-01T00:00:00Z",
              url: "https://github.com/team/app/commit/abcdef1",
            },
          ],
          pushes: [
            {
              at: "2026-02-08T13:00:00Z",
              ref: "refs/heads/dev",
              pusher: "ada",
            },
          ],
        },
      },
      { owner: "team", repo: "docs", outcome: "ok" },
    ],
    decision: "pending",
    removedEntry: false,
  } as Record<string, unknown>,
}));

const at = (iso: string) => timestampFromDate(new Date(iso));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: () => ({
    data: {
      enabled: true,
      graceMinutes: 15,
      lastRunAt: at("2026-02-08T14:00:00.000Z"),
      running: false,
      judgingOpen: true,
      hasToken: false,
      deadline: at("2026-02-08T12:00:00.000Z"),
      checked: 12,
      flagged: [{ ...mocks.flag, checkedAt: at("2026-02-08T14:00:00.000Z") }],
    },
    isLoading: false,
    isError: false,
    error: null,
    refetch: () => undefined,
  }),
  useMutation: (method: { localName: string }, options: MutationOptions) => {
    mocks.options[method.localName] = options;
    return { isPending: false, error: null, mutate: () => undefined };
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

const render = () =>
  renderToStaticMarkup(
    <RepoCheckSection hackathonId="11111111-1111-4111-8111-111111111111" />,
  );

beforeEach(() => {
  mocks.invalidateQueries.mockClear();
  mocks.options = {};
});

describe("RepoCheckSection", () => {
  it("lists a late project with its repo, times in Eastern and evidence", () => {
    const html = render();
    expect(html).toContain("Tidewater");
    expect(html).toContain("https://github.com/team/app");
    // Feb 8 13:00 UTC is 8:00 AM in New York; the deadline is 7:00 AM.
    expect(html).toContain("Last push Sun, Feb 8, 8:00 AM");
    expect(html).toContain("deadline Sun, Feb 8, 7:00 AM plus 15 minutes");
    expect(html).toContain("last minute fix");
    expect(html).toContain("Pushes to any branch count");
    expect(html).toContain("for context only");
    expect(html).toContain("https://github.com/team/docs");
    expect(html).toContain("Latest check: repo not readable");
    // The last run, 14:00 UTC, is 9:00 AM Eastern.
    expect(html).toContain("Last run Sun, Feb 8, 9:00 AM Eastern");
    expect(html).toContain("GitHub allows only 60 requests an hour");
    expect(html).toContain("Disqualify");
    expect(html).toContain("Clear");
    expect(html).not.toContain("Reinstate");
  });

  it("offers reinstating, not clearing, once disqualified", () => {
    mocks.flag.decision = "disqualified";
    mocks.flag.removedEntry = true;
    const html = render();
    expect(html).toContain("Reinstate");
    expect(html).not.toContain(">Disqualify<");
    expect(html).not.toContain(">Clear<");
    mocks.flag.decision = "pending";
    mocks.flag.removedEntry = false;
  });

  it.each(["decideRepoCheck", "reinstateRepoCheck"])(
    "refetches the public results after %s",
    (name) => {
      render();
      mocks.options[name]?.onSuccess?.();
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
});
