import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import ClubProjectsSection from "../ClubProjectsSection";

Object.assign(globalThis, { React });

const row = (name: string, more: object) => ({
  id: name,
  name,
  status: "active",
  term: "Spring 2027",
  isPublished: true,
  listed: false,
  ...more,
});

vi.mock("next-auth/react", () => ({
  useSession: () => ({ data: { user: {} }, status: "authenticated" }),
}));
vi.mock("next/link", () => ({
  default: ({
    href,
    children,
  }: {
    href: string;
    children: React.ReactNode;
  }) => <a href={href}>{children}</a>,
}));
vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("@connectrpc/connect-query", () => ({
  useQuery: () => ({
    data: {
      term: "2027-spring",
      open: false,
      items: [
        row("Alpha", { term: "Fall 2026", listed: true }),
        row("Bravo", { isPublished: false }),
        row("Charlie", {}),
        row("Delta", { term: "Spring 2026" }),
      ],
    },
    error: null,
  }),
}));

describe("ClubProjectsSection", () => {
  it("says for each row whether the website lists it, and if not why", () => {
    const rows = renderToStaticMarkup(<ClubProjectsSection />)
      .split("<li")
      .slice(1);

    expect(rows).toHaveLength(4);
    expect(rows[0]).toContain(">Shown<");
    expect(rows[1]).toContain(">Hidden<");
    expect(rows[2]).toContain(">Hidden until Spring 2027 opens<");
    expect(rows[3]).toContain(">Hidden, Spring 2026 was not opened<");
  });
});
