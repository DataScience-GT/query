// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { parseScannedCode } from "../club-checkin-code";
import { useEventQR } from "../EventQR";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const CODE = "3f2b8a1e-5c7d-4e90-8b21-6a4d9c0e1f37";

const encode = vi.hoisted(() => ({
  toDataURL: vi.fn(
    async (_text: string, _options: unknown) => "data:image/png",
  ),
}));

vi.mock("qrcode", () => ({ default: { toDataURL: encode.toDataURL } }));
vi.mock("@connectrpc/connect-query", () => ({
  useMutation: () => ({ mutate: vi.fn(), isPending: false }),
  createConnectQueryKey: () => ["key"],
}));
vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => ({ invalidateQueries: vi.fn() }),
}));
vi.mock("@query/contract/gen/query/v1/bootcamp_pb", () => ({
  BootcampService: { method: { attendance: {} } },
}));
vi.mock("@query/contract/gen/query/v1/club_event_pb", () => ({
  ClubEventService: { method: { regenerateQR: {}, listAll: {} } },
}));
// The modal's own markup is not under test: it reports what it was handed.
vi.mock("@/components/portal/QRCodeModal", () => ({
  QRCodeModal: ({
    event,
    qrCodeDataURL,
  }: {
    event: { title: string };
    qrCodeDataURL: string;
  }) =>
    React.createElement(
      "p",
      { "data-testid": "modal" },
      `${event.title}|${qrCodeDataURL}`,
    ),
}));

const EVENT = {
  id: "event-1",
  title: "Spring Social",
  qrCode: CODE,
  checkInEnabled: true,
  currentCheckIns: 0,
  maxCheckIns: null,
};

let latest: ReturnType<typeof useEventQR>;
// Hands the hook's value to the test through a callback, rather than writing
// to a variable from inside the component.
function Harness({
  onHook,
}: {
  onHook: (hook: ReturnType<typeof useEventQR>) => void;
}) {
  const hook = useEventQR();
  onHook(hook);
  return React.createElement(React.Fragment, null, hook.modal);
}

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  encode.toDataURL.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() =>
    root.render(
      React.createElement(Harness, {
        onHook: (hook) => {
          latest = hook;
        },
      }),
    ),
  );
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("useEventQR", () => {
  it("encodes the check-in link, so a phone camera opens the portal", async () => {
    await act(async () => {
      await latest.show(EVENT);
    });

    expect(encode.toDataURL).toHaveBeenCalledTimes(1);
    const [text] = encode.toDataURL.mock.calls[0] ?? [];
    expect(text).toBe(`${window.location.origin}/checkin?code=${CODE}`);
    // The link is one the scanner reads back as the same club code.
    expect(parseScannedCode(String(text))).toEqual({
      kind: "club",
      code: CODE,
    });
  });
});
