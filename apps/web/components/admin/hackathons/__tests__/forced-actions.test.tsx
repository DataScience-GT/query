// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { EventsTab } from "../EventsTab";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

// What the next delete is refused with, and what each one sent.
const server = vi.hoisted(() => ({
  code: 0,
  sent: [] as unknown[],
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("../points/EventCheckInControls", () => ({
  EventCheckInControls: () => null,
}));
vi.mock("@connectrpc/connect-query", async (importOriginal) => {
  const at = timestampFromDate(new Date("2099-01-01T12:00:00Z"));
  return {
    ...(await importOriginal<Record<string, unknown>>()),
    useQuery: () => ({
      data: {
        items: [
          {
            id: "e1",
            name: "Opening",
            type: "ceremony",
            location: "Hall",
            startTime: at,
            endTime: at,
            points: 0,
            attendeeCount: 0,
          },
        ],
      },
      isLoading: false,
    }),
    useMutation: (
      _method: unknown,
      options?: { onError?: (error: ConnectError) => void },
    ) => ({
      isPending: false,
      error: null,
      reset: () => {},
      mutate: (input: unknown) => {
        server.sent.push(input);
        options?.onError?.(new ConnectError("refused", server.code));
      },
    }),
  };
});
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => undefined }),
}));

let root: ReturnType<typeof createRoot> | undefined;
afterEach(() => {
  act(() => root?.unmount());
  document.body.innerHTML = "";
});

describe("deleting a schedule event", () => {
  it("forces only after the server refused over check-ins", () => {
    const host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    act(() => root?.render(<EventsTab hackathonId="h1" />));
    const press = (label: string) =>
      act(() =>
        [...host.querySelectorAll("button")]
          .find((b) => b.textContent?.trim() === label)
          ?.click(),
      );

    press("Delete");
    server.code = Code.Unavailable;
    press("Delete event");
    server.code = Code.AlreadyExists;
    press("Delete event");
    press("Delete anyway");

    expect(server.sent).toEqual([
      { eventId: "e1", force: false },
      { eventId: "e1", force: false },
      { eventId: "e1", force: true },
    ]);
  });
});
