// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act, useState } from "react";
import { createAppQueryClient } from "@/lib/query-client";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import { TransportProvider } from "@connectrpc/connect-query";
import { QueryClientProvider } from "@tanstack/react-query";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";

import HackathonDetailPage from "../[id]/HackathonDetailPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

vi.mock("next-auth/react", () => ({
  useSession: () => ({ status: "authenticated", data: { user: {} } }),
}));

vi.mock("next/navigation", () => ({
  useParams: () => ({ id: "h1" }),
  useSearchParams: () => new URLSearchParams(window.location.search),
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

vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));
vi.mock("@/lib/use-next-step", () => ({
  useNextStep: () => ({ step: null, discord: undefined }),
}));
vi.mock("@/components/hackathon/ScheduleTab", () => ({
  ScheduleTab: () => <p>Schedule</p>,
}));

// Stands in for the overview and its form: what is typed lives only while this
// stays mounted.
vi.mock("@/components/hackathon/InfoTab", () => ({
  InfoTab: ({
    onFormOpenChange,
  }: {
    onFormOpenChange?: (open: boolean) => void;
  }) => {
    const [typed, setTyped] = useState("");
    return (
      <>
        <button type="button" onClick={() => onFormOpenChange?.(true)}>
          Open form
        </button>
        <button type="button" onClick={() => setTyped("my answer")}>
          Type
        </button>
        <output>{typed}</output>
      </>
    );
  },
}));

let failing = false;
const transport = createRouterTransport(({ service }) => {
  service(HackathonService, {
    getById: () => {
      if (failing) throw new ConnectError("Backend unavailable.", Code.Internal);
      return {
        id: "h1",
        name: "Test Hack",
        status: "open",
        startDate: { seconds: 4_000_000_000n },
        endDate: { seconds: 4_000_100_000n },
      };
    },
    myRegistrations: () => ({ items: [] }),
  });
});

let root: Root;
let host: HTMLDivElement;

async function mount() {
  const client = createAppQueryClient();
  client.setDefaultOptions({
    queries: { ...client.getDefaultOptions().queries, retry: false },
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await act(async () => {
    root.render(
      <QueryClientProvider client={client}>
        <TransportProvider transport={transport}>
          <HackathonDetailPage />
        </TransportProvider>
      </QueryClientProvider>,
    );
  });
  for (let i = 0; i < 100 && !host.querySelector("h1"); i++) {
    await act(() => new Promise<void>((r) => setTimeout(r, 20)));
  }
  return client;
}

async function press(text: string) {
  const found = [...host.querySelectorAll("button")].find(
    (b) => b.textContent === text,
  );
  if (!found) throw new Error(`no button "${text}"`);
  await act(async () => found.click());
}

afterEach(async () => {
  await act(async () => root.unmount());
  host.remove();
  failing = false;
  window.history.replaceState(null, "", "/");
});

describe("an open application form", () => {
  it("keeps what was typed across another tab", async () => {
    await mount();
    await press("Open form");
    await press("Type");
    await press("Schedule");
    expect(host.querySelector<HTMLElement>("#panel-INFO")?.hidden).toBe(true);
    await press("Overview");
    expect(host.querySelector<HTMLElement>("#panel-INFO")?.hidden).toBe(false);
    expect(host.querySelector("output")?.textContent).toBe("my answer");
  });

  it("stays up when a background refetch fails", async () => {
    const client = await mount();
    await press("Type");
    failing = true;
    await act(() => client.refetchQueries());
    // React Query reports the failure on a timer.
    await act(() => new Promise<void>((r) => setTimeout(r, 20)));
    expect(host.querySelector("h1")?.textContent).toBe("Test Hack");
    expect(host.querySelector("output")?.textContent).toBe("my answer");
  });
});
