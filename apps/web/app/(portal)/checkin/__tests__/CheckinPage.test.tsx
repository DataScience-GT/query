// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import CheckinPage from "../CheckinPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const CODE = "3f2b8a1e-5c7d-4e90-8b21-6a4d9c0e1f37";
const HACKATHON_LINK =
  "https://portal.example/hackathons/hacklytics-2027/checkin?code=ABC123";

const state = vi.hoisted(() => ({
  status: "authenticated",
  refusal: null as string | null,
  checkInWithCode: vi.fn(),
}));

vi.mock("next-auth/react", () => ({
  useSession: () => ({ status: state.status }),
}));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: vi.fn(), push: vi.fn() }),
}));
vi.mock("next/link", () => ({
  default: ({
    href,
    children,
    className,
  }: {
    href: string;
    children: React.ReactNode;
    className?: string;
  }) => (
    <a href={href} className={className}>
      {children}
    </a>
  ),
}));
vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));
vi.mock("@/components/portal/EventCheckIn", () => ({
  useEventCheckIn: () => ({
    openScanner: () => {},
    scannerOpen: false,
    isChecking: false,
    modals: null,
    checkInWithCode: state.checkInWithCode,
  }),
}));

let host: HTMLDivElement;
let root: Root;

const render = (code: string) =>
  act(() => root.render(<CheckinPage code={code} />));
const checkInButton = () =>
  [...host.querySelectorAll("button")].find(
    (button) => button.textContent === "Check in",
  );

beforeEach(() => {
  state.status = "authenticated";
  state.checkInWithCode.mockReset();
  state.checkInWithCode.mockReturnValue(null);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("CheckinPage", () => {
  it("only asks for confirmation when the link opens: nobody is checked in on load", () => {
    render(CODE);

    expect(checkInButton()).toBeDefined();
    expect(host.textContent).toContain("Check in only if you are at the event");
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });

  it("checks in once, when the member taps Check in", () => {
    render(CODE);
    act(() => checkInButton()?.click());

    expect(state.checkInWithCode).toHaveBeenCalledTimes(1);
    expect(state.checkInWithCode).toHaveBeenCalledWith(CODE);
  });

  it("shows why a check-in was refused", () => {
    state.checkInWithCode.mockReturnValue("Event is full");
    render(CODE);
    act(() => checkInButton()?.click());

    expect(host.textContent).toContain("Event is full");
  });

  it("refuses a hackathon link with a pointer, no button and no check-in", () => {
    render(HACKATHON_LINK);

    expect(checkInButton()).toBeUndefined();
    expect(host.textContent).toContain(
      "This is a hackathon code. Use the hackathon's check-in page.",
    );
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });

  it("refuses a value that is not a club code", () => {
    render("ABC123");

    expect(checkInButton()).toBeUndefined();
    expect(host.textContent).toContain("not a club event code");
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });

  it("shows no button to somebody who is not signed in yet", () => {
    state.status = "unauthenticated";
    render(CODE);

    expect(checkInButton()).toBeUndefined();
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });
});
