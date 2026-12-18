import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { BackLink } from "../BackLink";
import { PageHeader } from "../PageHeader";
import { PageLoading } from "../PageLoading";
import { QRFrame } from "../QRFrame";

// The root vitest config compiles JSX to React.createElement, and components
// written for Next's automatic runtime do not import React.
Object.assign(globalThis, { React });

vi.mock("next/link", () => ({
  default: ({
    href,
    className,
    children,
  }: {
    href: string;
    className?: string;
    children: React.ReactNode;
  }) => React.createElement("a", { href, className }, children),
}));

describe("BackLink", () => {
  it("draws an arrow and the label in a 44px link", () => {
    const html = renderToStaticMarkup(
      <BackLink href="/hackathons" label="Hackathons" />,
    );
    expect(html).toContain('href="/hackathons"');
    expect(html).toContain("Hackathons");
    expect(html).toContain("\u2190");
    expect(html).toContain("min-h-11");
  });
});

describe("PageHeader", () => {
  it("renders the title as the one h1, in the member size by default", () => {
    const html = renderToStaticMarkup(<PageHeader title="Club projects" />);
    expect(html.match(/<h1/g)).toHaveLength(1);
    expect(html).toMatch(/<h1[^>]*text-\[56px\][^>]*>Club projects<\/h1>/);
    expect(html).not.toContain("<p");
    expect(html).not.toContain("\u2190");
  });

  it("uses the admin size for the admin variant", () => {
    const html = renderToStaticMarkup(
      <PageHeader title="Members" variant="admin" />,
    );
    expect(html).toMatch(/<h1[^>]*text-\[32px\][^>]*>Members<\/h1>/);
    expect(html).not.toContain("text-[56px]");
  });

  it("puts the back link, kicker, dek and actions around the title", () => {
    const html = renderToStaticMarkup(
      <PageHeader
        title="Judging"
        kicker="Live now"
        dek="Rooms open at noon."
        actions={<button type="button">Open rooms</button>}
        back={{ href: "/admin/hackathons", label: "Hackathons" }}
      />,
    );
    expect(html).toContain('href="/admin/hackathons"');
    expect(html).toContain("Live now");
    expect(html).toContain("Rooms open at noon.");
    expect(html).toContain("<button");
    expect(html.indexOf("Hackathons")).toBeLessThan(html.indexOf("Live now"));
    expect(html.indexOf("Live now")).toBeLessThan(html.indexOf("<h1"));
    expect(html.indexOf("<h1")).toBeLessThan(html.indexOf("Rooms open"));
  });
});

describe("PageLoading", () => {
  it("announces itself and uses the member container by default", () => {
    const html = renderToStaticMarkup(<PageLoading />);
    expect(html).toContain('role="status"');
    expect(html).toContain('aria-label="Loading"');
    expect(html).toContain("max-w-5xl");
  });

  it("uses the wider admin container for admin pages", () => {
    expect(renderToStaticMarkup(<PageLoading variant="admin" />)).toContain(
      "max-w-7xl",
    );
  });
});

describe("QRFrame", () => {
  it("is a white tile that hugs the code", () => {
    const html = renderToStaticMarkup(
      <QRFrame>
        <svg />
      </QRFrame>,
    );
    expect(html).toContain("bg-[#ffffff]");
    expect(html).toContain("w-fit");
    expect(html).toContain("p-4");
    expect(html).toContain("<svg");
  });

  it("scales its quiet zone with size and can fill its parent", () => {
    const small = renderToStaticMarkup(<QRFrame size="sm">x</QRFrame>);
    expect(small).toContain("p-3");
    const large = renderToStaticMarkup(
      <QRFrame size="lg" fit={false} className="mx-auto max-w-[272px]">
        x
      </QRFrame>,
    );
    expect(large).toContain("clamp(");
    expect(large).not.toContain("w-fit");
    expect(large).toContain("mx-auto max-w-[272px]");
  });
});
