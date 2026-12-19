// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import CheckinPage from "../CheckinPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const CODE = "3f2b8a1e-5c7d-4e90-8b21-6a4d9c0e1f37";
const HACKATHON_LINK =
  "https://portal.example/hackathons/hacklytics-2027/checkin?code=ABC123";

const EVENT = {
  id: "e1",
  name: "Spring Social",
  startsAt: new Date("2026-12-21T16:51:00Z"),
  location: "Tech Green",
};

const state = vi.hoisted(() => ({
  status: "authenticated",
  checkInWithCode: vi.fn(),
  refetch: vi.fn(),
  preview: {
    isPending: false,
    data: undefined as unknown,
    error: null as unknown,
  },
  // The preview query: its calls say what the page asked for.
  useQuery: vi.fn(),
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
vi.mock("@connectrpc/connect-query", () => ({
  useQuery: (...args: unknown[]) => state.useQuery(...args),
}));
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
const button = (name: string) =>
  [...host.querySelectorAll("button")].find(
    (candidate) => candidate.textContent === name,
  );
// What the page last asked the preview query for.
const lastAsked = () => {
  const [, input, options] = (state.useQuery.mock.calls.at(-1) ?? []) as [
    unknown,
    unknown,
    { enabled?: boolean } | undefined,
  ];
  return { input, enabled: options?.enabled };
};

beforeEach(() => {
  state.status = "authenticated";
  state.checkInWithCode.mockReset();
  state.checkInWithCode.mockReturnValue(null);
  state.refetch.mockReset();
  state.preview = { isPending: false, data: EVENT, error: null };
  state.useQuery.mockReset();
  state.useQuery.mockImplementation(() => ({
    ...state.preview,
    refetch: state.refetch,
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("CheckinPage", () => {
  it("names the event, when and where, and checks nobody in on load", () => {
    render(CODE);

    expect(host.textContent).toContain("Spring Social");
    expect(host.textContent).toContain("Mon, Dec 21, 11:51 AM");
    expect(host.textContent).toContain("Tech Green");
    expect(host.textContent).toContain("Check in only if you are at the event");
    expect(button("Check in")).toBeDefined();
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });

  it("asks the server about the code the link holds", () => {
    render(CODE);

    expect(lastAsked()).toEqual({ input: { qrCode: CODE }, enabled: true });
  });

  it("leaves out the place for a session that has none", () => {
    state.preview.data = { ...EVENT, location: undefined };
    render(CODE);

    expect(host.textContent).toContain("Spring Social");
    expect(host.textContent).not.toContain("Tech Green");
  });

  it("checks in once, when the member taps Check in", () => {
    render(CODE);
    act(() => button("Check in")?.click());

    expect(state.checkInWithCode).toHaveBeenCalledTimes(1);
    expect(state.checkInWithCode).toHaveBeenCalledWith(CODE);
  });

  it("shows why a check-in was refused", () => {
    state.checkInWithCode.mockReturnValue("Event is full");
    render(CODE);
    act(() => button("Check in")?.click());

    expect(host.textContent).toContain("Event is full");
  });

  it("shows the loading page, with no button, while the event loads", () => {
    state.preview = { isPending: true, data: undefined, error: null };
    render(CODE);

    expect(host.querySelector("[aria-label=Loading]")).not.toBeNull();
    expect(button("Check in")).toBeUndefined();
  });

  it.each([
    ["a code no event holds", Code.NotFound],
    ["a code the server calls malformed", Code.InvalidArgument],
  ])("refuses %s with the not-a-club-code message and no button", (_, code) => {
    state.preview = {
      isPending: false,
      data: undefined,
      error: new ConnectError("That QR is not for a club event.", code),
    };
    render(CODE);

    expect(host.textContent).toContain("not a club event code");
    expect(button("Check in")).toBeUndefined();
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });

  it("offers Try again, not a check-in, when the event cannot be read", () => {
    state.preview = {
      isPending: false,
      data: undefined,
      error: new ConnectError("backend down", Code.Unavailable),
    };
    render(CODE);

    expect(button("Check in")).toBeUndefined();
    act(() => button("Try again")?.click());
    expect(state.refetch).toHaveBeenCalledTimes(1);
  });

  it("refuses a hackathon link with a pointer, no button, and no lookup", () => {
    render(HACKATHON_LINK);

    expect(button("Check in")).toBeUndefined();
    expect(host.textContent).toContain(
      "This is a hackathon code. Use the hackathon's check-in page.",
    );
    expect(lastAsked().enabled).toBe(false);
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });

  it("refuses a value that is not a club code, with no lookup", () => {
    render("ABC123");

    expect(button("Check in")).toBeUndefined();
    expect(host.textContent).toContain("not a club event code");
    expect(lastAsked().enabled).toBe(false);
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });

  it("shows no button, and asks nothing, until the person is signed in", () => {
    state.status = "unauthenticated";
    render(CODE);

    expect(button("Check in")).toBeUndefined();
    expect(lastAsked().enabled).toBe(false);
    expect(state.checkInWithCode).not.toHaveBeenCalled();
  });
});
