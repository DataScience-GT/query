// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import CheckInPage from "../CheckInPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const mocks = vi.hoisted(() => ({
  search: "",
  hackathon: { id: "h1", name: "Hacklytics 2027" } as unknown,
  summary: undefined as unknown,
  summaryLoading: false,
  mutation: {
    error: null as unknown,
    mutate: undefined as unknown as ReturnType<typeof vi.fn>,
  },
}));

vi.mock("next-auth/react", () => ({
  useSession: () => ({ status: "authenticated", data: {} }),
}));

vi.mock("next/navigation", () => ({
  useParams: () => ({ id: "hacklytics-2027" }),
  useSearchParams: () => new URLSearchParams(mocks.search),
}));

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

vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: vi.fn() }),
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) =>
    method.localName === "getById"
      ? { data: mocks.hackathon, isLoading: false }
      : { data: mocks.summary, isLoading: mocks.summaryLoading },
  useMutation: () => ({
    mutate: mocks.mutation.mutate,
    error: mocks.mutation.error,
  }),
}));

let root: Root;
let host: HTMLDivElement;

function mount() {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<CheckInPage />));
}

beforeEach(() => {
  mocks.search = "";
  mocks.summary = undefined;
  mocks.summaryLoading = false;
  mocks.mutation.error = null;
  mocks.mutation.mutate = vi.fn();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("event check-in page", () => {
  it("is named Hackathon check-in, with the edition as its kicker", () => {
    mount();
    expect(host.querySelector("h1")?.textContent).toBe("Hackathon check-in");
    expect(host.textContent).toContain("Hacklytics 2027");
    expect(host.textContent).not.toMatch(/club|membership/i);
  });

  it("checks in from the code in the link, without asking anyone to type", () => {
    mocks.search = "code=ABC123";
    mount();
    expect(mocks.mutation.mutate).toHaveBeenCalledWith({
      hackathonId: "h1",
      code: "ABC123",
    });
    expect(host.querySelector("input")).toBeNull();
  });

  it("tells someone who opened it without a code to scan the QR, with no field", () => {
    mount();
    expect(host.textContent).toContain("Scan the QR code");
    expect(host.querySelector("input")).toBeNull();
    expect(host.querySelector("form")).toBeNull();
    expect(mocks.mutation.mutate).not.toHaveBeenCalled();
  });

  it("asks for another scan, not another typed code, when a check-in is refused", () => {
    mocks.search = "code=ABC123";
    mocks.mutation.error = new ConnectError("", Code.InvalidArgument);
    mount();
    expect(host.textContent).toContain("Scan the QR code at the event again");
    expect(host.querySelector("input")).toBeNull();
    expect(host.textContent).not.toMatch(/type/i);
  });

  it("says what the server could not find", () => {
    mocks.search = "code=ABC123";
    mocks.mutation.error = new ConnectError(
      "You are not registered for this hackathon.",
      Code.NotFound,
    );
    mount();
    expect(host.textContent).toContain(
      "You are not registered for this hackathon.",
    );
  });

  it("does not ask for another scan when the connection drops", () => {
    mocks.search = "code=ABC123";
    mocks.mutation.error = new ConnectError(
      "Failed to fetch",
      Code.Unknown,
      undefined,
      undefined,
      new TypeError("Failed to fetch"),
    );
    mount();
    expect(host.textContent).toContain("No connection.");
    expect(host.textContent).not.toContain("Scan the QR");
  });

  it("asks for a wait and another scan when rate limited", () => {
    mocks.search = "code=ABC123";
    mocks.mutation.error = new ConnectError("", Code.ResourceExhausted);
    mount();
    expect(host.textContent).toContain("then scan the QR code again");
    expect(host.querySelector("input")).toBeNull();
  });

  it("waits for the arrival lookup before it shows a refusal", () => {
    mocks.search = "code=ABC123";
    mocks.mutation.error = new ConnectError(
      "Check in at the registration desk first.",
      Code.PermissionDenied,
    );
    mocks.summaryLoading = true;
    mount();
    expect(host.textContent).toContain("Checking you in");
    expect(host.textContent).not.toContain("registration desk");
    expect(host.textContent).not.toContain("Your points");
  });

  it("sends someone not yet through the door to their pass", () => {
    mocks.search = "code=ABC123";
    mocks.mutation.error = new ConnectError("", Code.PermissionDenied);
    mocks.summary = { checkedIn: false };
    mount();
    const pass = [...host.querySelectorAll("a")].find(
      (a) => a.textContent === "Show pass",
    );
    expect(pass?.getAttribute("href")).toBe("/hackathons/h1?tab=SCHEDULE");
    expect(host.querySelector("input")).toBeNull();
  });
});
