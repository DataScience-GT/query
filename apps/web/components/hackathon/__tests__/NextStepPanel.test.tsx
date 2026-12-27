// @vitest-environment jsdom
import type { HackathonNextStep } from "@/lib/hackathon-next-step";
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { NextStepPanel } from "../NextStepPanel";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

vi.mock("next/link", () => ({
  default: ({
    href,
    className,
    children,
  }: {
    href: string;
    className?: string;
    children: React.ReactNode;
  }) => (
    <a href={href} className={className}>
      {children}
    </a>
  ),
}));

let root: Root;
let host: HTMLDivElement;

function mount(node: React.ReactElement) {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(node));
}

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const PASS: HackathonNextStep = {
  step: "pass",
  label: "Show pass",
  detail: "Have it scanned at the door.",
  href: "/hackathons/x?tab=SCHEDULE",
};
const WAIT: HackathonNextStep = {
  step: "judging",
  label: "Judging time not posted yet",
  detail: "It shows on the Judging tab.",
  href: "/hackathons/x?tab=JUDGING",
  passive: true,
};

describe("NextStepPanel", () => {
  it("says what to do and offers one link for it", () => {
    mount(<NextStepPanel step={PASS} />);
    expect(host.textContent).toContain("Next step");
    expect(host.textContent).toContain("Have it scanned at the door.");
    const buttons = host.querySelectorAll("a");
    expect(buttons).toHaveLength(1);
    expect(buttons[0]?.textContent).toBe("Show pass");
    expect(buttons[0]?.getAttribute("href")).toBe("/hackathons/x?tab=SCHEDULE");
  });

  it("draws a waiting step as a line: no panel, no button", () => {
    mount(<NextStepPanel step={WAIT} />);
    expect(host.querySelector("section")).toBeNull();
    expect(host.querySelector("a")).toBeNull();
    expect(host.textContent).toContain("Judging time not posted yet");
    expect(host.textContent).toContain("It shows on the Judging tab.");
    expect(host.textContent).not.toContain("Next step");
  });

  it("draws nothing where the status chip already says it all", () => {
    mount(
      <NextStepPanel step={{ step: "review", href: "/x", passive: true }} />,
    );
    expect(host.innerHTML).toBe("");
  });

  it("keeps the pass in view beside a waiting step", () => {
    mount(<NextStepPanel step={WAIT} pass={<div data-testid="pass" />} />);
    expect(host.querySelector('[data-testid="pass"]')).not.toBeNull();
  });
});
