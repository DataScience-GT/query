import { describe, expect, it } from "vitest";

import type { ClubProjectCard } from "../club-projects";
import {
  byDisplayOrder,
  groupClubProjects,
  httpsUrl,
  JOIN_HREF,
  joinHref,
  joinLabel,
  STATUS_LABELS,
} from "../club-projects";

const card = (overrides: Partial<ClubProjectCard>): ClubProjectCard => ({
  id: "id",
  slug: "slug",
  name: "Project",
  status: "active",
  leadName: null,
  summary: "Summary",
  tech: [],
  repoUrl: null,
  joinUrl: null,
  capacityNote: null,
  term: "Fall 2026",
  initiativeId: null,
  sortOrder: 0,
  ...overrides,
});

describe("groupClubProjects", () => {
  it("keeps past projects out of the current roster", () => {
    const { current, past } = groupClubProjects([
      card({ id: "a", name: "Active", status: "active" }),
      card({ id: "b", name: "Old", status: "past" }),
      card({ id: "c", name: "Reviving", status: "revived" }),
      card({ id: "d", name: "Unclaimed", status: "needs_lead" }),
    ]);

    expect(current.map((p) => p.id)).toEqual(["a", "c", "d"]);
    expect(past.map((p) => p.id)).toEqual(["b"]);
  });

  it("orders by sortOrder, then name", () => {
    const projects = [
      card({ id: "z", name: "Zebra", sortOrder: 10 }),
      card({ id: "a", name: "Apple", sortOrder: 10 }),
      card({ id: "f", name: "First", sortOrder: 5 }),
    ];

    expect(groupClubProjects(projects).current.map((p) => p.id)).toEqual([
      "f",
      "a",
      "z",
    ]);
  });

  it("sorts deterministically when called twice on the same data", () => {
    const projects = [
      card({ id: "b", name: "B", sortOrder: 1 }),
      card({ id: "a", name: "A", sortOrder: 1 }),
    ];

    const first = groupClubProjects([...projects]).current.map((p) => p.id);
    const second = groupClubProjects([...projects]).current.map((p) => p.id);
    expect(first).toEqual(second);
  });

  it("returns empty groups for an empty roster", () => {
    expect(groupClubProjects([])).toEqual({ current: [], past: [] });
  });
});

describe("byDisplayOrder", () => {
  it("breaks sortOrder ties on name", () => {
    expect(
      byDisplayOrder(
        card({ name: "A", sortOrder: 1 }),
        card({ name: "B", sortOrder: 1 }),
      ),
    ).toBeLessThan(0);
  });
});

describe("httpsUrl", () => {
  it("answers the parsed address of an https link", () => {
    expect(httpsUrl("HTTPS://GitHub.com/dsgt")?.href).toBe(
      "https://github.com/dsgt",
    );
  });

  it.each([
    "http://github.com/dsgt",
    "javascript:alert(1)",
    "not a url",
    "",
    null,
    undefined,
  ])("refuses %s", (url) => {
    expect(httpsUrl(url)).toBeNull();
  });
});

describe("joinHref", () => {
  it("sends a project with an initiative into the portal", () => {
    expect(joinHref(card({ initiativeId: "abc" }))).toBe(JOIN_HREF);
  });

  it("prefers the portal when there is also an outside link", () => {
    expect(
      joinHref(
        card({ initiativeId: "abc", joinUrl: "https://dsgt-arc.org/join" }),
      ),
    ).toBe(JOIN_HREF);
  });

  it("keeps Lead this project in the portal, where leading is proposed", () => {
    expect(
      joinHref(
        card({ status: "needs_lead", joinUrl: "https://dsgt-arc.org/join" }),
      ),
    ).toBe(JOIN_HREF);
  });

  it("links a project that recruits on its own site there", () => {
    const arc = card({ joinUrl: "https://dsgt-arc.org/join" });
    expect(joinHref(arc)).toBe("https://dsgt-arc.org/join");
  });

  it.each([
    "https://forms.gle/Lgoia8m3sAP9XgpB9",
    "https://docs.google.com/forms/d/e/abc/viewform",
    "https://FORMS.GLE/abc",
    "https://forms.gle./abc",
    "https://goo.gl/forms/abc",
    "http://dsgt-arc.org/join",
    "javascript:alert(1)",
    "not a url",
  ])("sends %s to the portal instead", (joinUrl) => {
    const project = card({ joinUrl });
    expect(joinHref(project)).toBe(JOIN_HREF);
  });

  it("never leaves a card without somewhere to go", () => {
    expect(joinHref(card({}))).toBe(JOIN_HREF);
  });
});

describe("joinLabel", () => {
  it("asks for a lead when the project has none", () => {
    expect(joinLabel(card({ status: "needs_lead" }))).toBe("Lead this project");
  });

  it("says apply otherwise", () => {
    expect(joinLabel(card({}))).toBe("Apply to join");
  });
});

describe("status presentation", () => {
  it("labels every status", () => {
    for (const status of Object.keys(STATUS_LABELS)) {
      expect(STATUS_LABELS[status as keyof typeof STATUS_LABELS]).toBeTruthy();
    }
  });
});
