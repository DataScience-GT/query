// @vitest-environment jsdom
import type { HackathonNextStep } from "@/lib/hackathon-next-step";
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { NextStepButton, NextStepPanel } from "../NextStepPanel";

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

const TEAM: HackathonNextStep = {
  step: "team",
  label: "Find a team",
  href: "/hackathons/x?tab=TEAMS",
};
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
const DISCORD: HackathonNextStep = {
  step: "discord",
  label: "Join Discord",
  detail: "Get your flower role.",
  href: "/api/discord/connect?hackathon=h1&then=invite",
};

describe("NextStepPanel", () => {
  it("says what to do in a sentence and offers the one filled button for it", () => {
    mount(<NextStepPanel step={PASS} />);
    expect(host.textContent).toContain("Next step");
    expect(host.textContent).toContain("Have it scanned at the door.");
    const buttons = host.querySelectorAll("a");
    expect(buttons).toHaveLength(1);
    expect(buttons[0]?.textContent).toBe("Show pass");
    expect(buttons[0]?.getAttribute("href")).toBe("/hackathons/x?tab=SCHEDULE");
    expect(buttons[0]?.className).toContain("bg-accent");
  });

  it("does not say the action twice", () => {
    mount(<NextStepPanel step={TEAM} />);
    expect(host.textContent?.match(/Find a team/g)).toHaveLength(1);
  });

  it("draws the pass beside the step, after the text", () => {
    mount(
      <NextStepPanel step={PASS} pass={<div data-testid="pass">QR</div>} />,
    );
    const pass = host.querySelector('[data-testid="pass"]');
    expect(pass).not.toBeNull();
    expect(host.querySelector("section > div > div")?.nextElementSibling).toBe(
      pass,
    );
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

  it("sends the Discord step to the connect route as a plain anchor", () => {
    mount(<NextStepPanel step={DISCORD} />);
    expect(host.querySelector("a")?.getAttribute("href")).toBe(DISCORD.href);
  });

  it("is full width on a phone, so the thumb reaches it", () => {
    mount(<NextStepPanel step={PASS} />);
    const button = host.querySelector("a");
    expect(button?.className).toContain("w-full");
    expect(button?.className).toContain("min-h-11");
  });
});

describe("NextStepButton", () => {
  it("is the full-width filled button for a step with something to do", () => {
    mount(<NextStepButton step={TEAM} />);
    const anchor = host.querySelector("a");
    expect(anchor?.textContent).toBe("Find a team");
    expect(anchor?.getAttribute("href")).toBe("/hackathons/x?tab=TEAMS");
    expect(anchor?.className).toContain("bg-accent");
    expect(anchor?.className).toContain("w-full");
  });

  it("draws nothing for a step with nothing to act on", () => {
    mount(<NextStepButton step={WAIT} />);
    expect(host.innerHTML).toBe("");
  });
});
