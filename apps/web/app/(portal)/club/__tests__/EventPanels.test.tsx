import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { UpcomingPanel } from "../EventPanels";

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

describe("UpcomingPanel", () => {
  it("keeps the way to all events when nothing follows the next one", () => {
    const html = renderToStaticMarkup(<UpcomingPanel events={[]} />);

    expect(html).toContain('<a href="/events">All events</a>');
    expect(html).not.toContain("<li");
  });
});
