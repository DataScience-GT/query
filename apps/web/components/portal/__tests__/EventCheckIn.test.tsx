// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useEventCheckIn } from "../EventCheckIn";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const CODE = "3f2b8a1e-5c7d-4e90-8b21-6a4d9c0e1f37";
const HACKATHON_LINK =
  "https://portal.example/hackathons/hacklytics-2027/checkin?code=ABC123";

const checkIn = vi.hoisted(() => ({ mutate: vi.fn() }));
// What the stand-in scanner reports when its button is pressed.
const scan = vi.hoisted(() => ({ value: "" }));

vi.mock("@connectrpc/connect-query", () => ({
  useMutation: () => ({ mutate: checkIn.mutate, isPending: false }),
  createConnectQueryKey: () => ["key"],
  useTransport: () => ({}),
}));
vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => ({
    setQueryData: vi.fn(),
    invalidateQueries: vi.fn(),
  }),
}));
vi.mock("@/lib/rpc/errors", () => ({ errorText: () => "" }));
vi.mock("@query/contract/gen/query/v1/club_event_pb", () => ({
  ClubEventService: { method: { checkIn: {}, myStats: {}, myEvents: {} } },
  ClubEventServiceMyStatsResponseSchema: {},
}));
vi.mock("@bufbuild/protobuf", () => ({ create: () => ({}) }));
// The scanner's camera is not available here: a button stands in for a scan.
vi.mock("@/components/portal/QRScannerModal", () => ({
  QRScannerModal: ({
    onScan,
  }: {
    onScan: (codes: { rawValue: string }[]) => void;
  }) =>
    React.createElement(
      "button",
      {
        "data-testid": "scan",
        onClick: () => onScan([{ rawValue: scan.value }]),
      },
      "scanner",
    ),
}));
vi.mock("@/components/portal/ScanResultModal", () => ({
  ScanResultModal: ({
    success,
    message,
  }: {
    success: boolean;
    message: string;
  }) =>
    React.createElement(
      "p",
      { "data-testid": "result" },
      `${success ? "ok" : "fail"}: ${message}`,
    ),
}));

type CheckIn = ReturnType<typeof useEventCheckIn>;

// Hands the hook's current result to the test through a callback, so the
// component itself assigns nothing outside itself.
function Harness({ onResult }: { onResult: (result: CheckIn) => void }) {
  const result = useEventCheckIn();
  onResult(result);
  return React.createElement(React.Fragment, null, result.modals);
}

let latest: CheckIn;

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  checkIn.mutate.mockClear();
  scan.value = "";
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() =>
    root.render(
      React.createElement(Harness, {
        onResult: (result) => {
          latest = result;
        },
      }),
    ),
  );
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("useEventCheckIn", () => {
  it("checks in a bare club code", () => {
    expect(latest.checkInWithCode(CODE)).toBeNull();
    expect(checkIn.mutate).toHaveBeenCalledWith({ qrCode: CODE });
  });

  it("checks in the link a door QR encodes", () => {
    expect(
      latest.checkInWithCode(`https://portal.example/checkin?code=${CODE}`),
    ).toBeNull();
    expect(checkIn.mutate).toHaveBeenCalledWith({ qrCode: CODE });
  });

  it("refuses a hackathon link without checking anyone in", () => {
    expect(latest.checkInWithCode(HACKATHON_LINK)).toBe(
      "This is a hackathon code. Use the hackathon's check-in page.",
    );
    expect(checkIn.mutate).not.toHaveBeenCalled();
  });

  it("refuses anything that is not a club code", () => {
    expect(latest.checkInWithCode("ABC123")).toContain("not a club event code");
    expect(checkIn.mutate).not.toHaveBeenCalled();
  });

  it("tells somebody who scans a hackathon poster to use the hackathon page, and stays on the club page", () => {
    act(() => latest.openScanner());
    scan.value = HACKATHON_LINK;
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-testid=scan]")?.click();
    });

    expect(checkIn.mutate).not.toHaveBeenCalled();
    expect(host.querySelector("[data-testid=scan]")).toBeNull();
    expect(host.querySelector("[data-testid=result]")?.textContent).toBe(
      "fail: This is a hackathon code. Use the hackathon's check-in page.",
    );
  });

  it("checks in a scanned door QR", () => {
    act(() => latest.openScanner());
    scan.value = `https://portal.example/checkin?code=${CODE}`;
    act(() => {
      host.querySelector<HTMLButtonElement>("[data-testid=scan]")?.click();
    });

    expect(checkIn.mutate).toHaveBeenCalledWith({ qrCode: CODE });
  });
});
