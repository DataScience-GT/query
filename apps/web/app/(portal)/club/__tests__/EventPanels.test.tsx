import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { UpNextPanel } from "../EventPanels";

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

describe("UpNextPanel", () => {
  it("writes the event's name, day and place as text", () => {
    const html = renderToStaticMarkup(
      <UpNextPanel
        next={{
          id: "e1",
          title: "Kickoff",
          date: "2027-01-01T16:51:00Z",
          place: "Tech Green",
        }}
      />,
    );

    expect(html).toContain(">Kickoff</h3>");
    expect(html).toContain("Friday, January 1, 11:51 AM");
    expect(html).toContain(">Tech Green</p>");
  });
});
