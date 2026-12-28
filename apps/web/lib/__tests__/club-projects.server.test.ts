import { beforeEach, describe, expect, it, vi } from "vitest";

import { loadClubProjects } from "../club-projects.server";

const state = vi.hoisted(() => ({
  response: {} as { items: object[]; term: string; open: boolean },
}));

vi.mock("@/lib/rpc/public", () => ({
  publicClient: () => ({ clubProjects: async () => state.response }),
  lastGood: (_key: string, read: () => unknown) => read(),
  unreachable: (_error: unknown, _what: string, fallback: unknown) => fallback,
}));

const item = (repoUrl?: string) => ({
  id: "id",
  slug: "slug",
  name: "Project",
  status: "active",
  summary: "Summary",
  tech: [],
  repoUrl,
  sortOrder: 0,
});

beforeEach(() => {
  state.response = { items: [], term: "2027-spring", open: false };
});

describe("loadClubProjects", () => {
  it("says which semester is coming and whether it is open", async () => {
    expect(await loadClubProjects()).toEqual({
      projects: [],
      term: "2027-spring",
      open: false,
    });
  });

  it("treats a backend without seasons as open", async () => {
    state.response = { items: [], term: "", open: false };

    expect((await loadClubProjects()).open).toBe(true);
  });

  it("passes on only an https repo link", async () => {
    state.response.items = [
      item("https://github.com/dsgt/query"),
      item("javascript:alert(1)"),
      item(),
    ];

    const { projects } = await loadClubProjects();

    expect(projects.map((project) => project.repoUrl)).toEqual([
      "https://github.com/dsgt/query",
      null,
      null,
    ]);
  });
});
