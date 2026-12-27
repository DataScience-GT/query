import type { ClubProjectCard } from "@/lib/club-projects";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import ProjectTable from "../ProjectTable";

Object.assign(globalThis, { React });

vi.mock("next/link", () => ({
  default: ({
    href,
    children,
  }: {
    href: string;
    children: React.ReactNode;
  }) => <a href={href}>{children}</a>,
}));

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

const projects = [
  card({ id: "a", name: "Alpha", repoUrl: "https://github.com/dsgt/alpha" }),
  card({ id: "b", name: "Bravo", capacityNote: "Recruiting 4-6 members" }),
  card({ id: "c", name: "Charlie", status: "needs_lead" }),
];

const render = (open: boolean) =>
  renderToStaticMarkup(<ProjectTable projects={projects} open={open} />);

describe("ProjectTable", () => {
  it("offers a way in and leads with who is recruiting while open", () => {
    const html = render(true);

    expect(html).toContain("Apply to join");
    expect(html).toContain("Lead this project");
    expect(html).toContain("Recruiting 4-6 members");
    expect(html.indexOf("Bravo")).toBeLessThan(html.indexOf("Alpha"));
  });

  it("keeps only the repo links while closed, in the given order", () => {
    const html = render(false);

    expect(html).not.toContain("Apply to join");
    expect(html).not.toContain("Lead this project");
    expect(html).not.toContain("Recruiting");
    expect(html).toContain('href="https://github.com/dsgt/alpha"');
    expect(html.indexOf("Alpha")).toBeLessThan(html.indexOf("Bravo"));
  });
});
