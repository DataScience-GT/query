// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ScannerTab } from "../ScannerTab";
import {
  judgePassPayload,
  volunteerPassPayload,
} from "../points/pass";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const HACKATHON = "6f1c2a9e-3b7d-4e21-9a55-0c8d7e4b2f10";
const PARTICIPANT = "1b2c3d4e-5f60-4718-8a9b-0c1d2e3f4a5b";
const JUDGE = "2c3d4e5f-6071-4829-8b0c-1d2e3f4a5b6c";
const APPLICATION = "3d4e5f60-7182-493a-8c1d-2e3f4a5b6c7d";

const state = vi.hoisted(() => ({
  shift: undefined as unknown,
  scanHacker: vi.fn(),
  // What the stand-in camera reads when it is pointed at a badge.
  raw: "",
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
  useIsAdmin: () => true,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) => {
    switch (method.localName) {
      case "getEvents":
        return {
          data: {
            items: [
              {
                id: "event-1",
                name: "Lunch",
                startTime: timestampFromDate(new Date(Date.now() - 60_000)),
                endTime: timestampFromDate(new Date(Date.now() + 3_600_000)),
              },
            ],
          },
          isLoading: false,
          isError: false,
          refetch: () => undefined,
        };
      case "myShift":
        return { data: state.shift, isPending: state.shift === undefined };
      default:
        return { data: undefined, isLoading: false };
    }
  },
  useMutation: (method: { localName: string }) => ({
    isPending: false,
    mutate: () => undefined,
    mutateAsync: (input: unknown) =>
      method.localName === "scanParticipantPass"
        ? state.scanHacker(input)
        : undefined,
  }),
}));

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => undefined }),
}));

// The camera is a stand-in with one button: pressing it reads `state.raw`.
vi.mock("@/components/portal/QRScannerModal", () => ({
  QRScannerModal: ({
    onScan,
  }: {
    onScan: (codes: { rawValue: string }[]) => void;
  }) => (
    <button type="button" onClick={() => onScan([{ rawValue: state.raw }])}>
      read
    </button>
  ),
}));
vi.mock("@/components/portal/ScanResultModal", () => ({
  ScanResultModal: ({ message }: { message: string }) => (
    <p role="alertdialog">{message}</p>
  ),
}));
vi.mock("@/components/admin/hackathons/points/ManualCheckIn", () => ({
  ManualCheckIn: () => null,
}));

const approvedShift = {
  gated: true,
  applicationId: APPLICATION,
  approved: true,
  checkedIn: false,
};

let mounted: { root: ReturnType<typeof createRoot>; el: HTMLElement }[] = [];
function render() {
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  mounted.push({ root, el });
  act(() => root.render(<ScannerTab hackathonId={HACKATHON} />));
  const press = async (label: string) => {
    await act(async () =>
      [...el.querySelectorAll("button")]
        .find((b) => b.textContent?.includes(label))
        ?.click(),
    );
  };
  // Opens the camera and reads one badge.
  const scan = async (raw: string) => {
    state.raw = raw;
    await press("Scan badge");
    await press("read");
  };
  return { el, scan };
}

beforeEach(() => {
  state.shift = {
    gated: false,
    approved: false,
    checkedIn: true,
  };
  state.scanHacker.mockReset().mockResolvedValue({
    name: "Hedy Hacker",
    checkedIn: true,
    pointsAwarded: 10,
  });
  vi.spyOn(console, "error").mockImplementation(() => undefined);
});
afterEach(() => {
  for (const { root, el } of mounted) {
    act(() => root.unmount());
    el.remove();
  }
  mounted = [];
  vi.restoreAllMocks();
});

describe("ScannerTab for a volunteer who is not checked in", () => {
  it("says why the desk is locked and shows their own pass instead of the scanner", () => {
    state.shift = approvedShift;
    const { el } = render();
    expect(el.textContent).toContain("You're not checked in yet");
    expect(el.textContent).toContain("Show this pass to an organizer");
    expect(
      el.querySelector('[role="img"]')?.getAttribute("aria-label"),
    ).toBe("Your volunteer check-in pass");
    expect(el.textContent).not.toContain("Scan badge");
  });

  it("opens the desk once they are checked in", () => {
    state.shift = { ...approvedShift, checkedIn: true };
    const { el } = render();
    expect(el.textContent).toContain("Scan badge");
    expect(el.querySelector('[role="img"]')).toBeNull();
  });
});

describe("ScannerTab reading passes", () => {
  it("checks a hacker in to the chosen event, as before", async () => {
    const { el, scan } = render();
    await scan(
      JSON.stringify({
        type: "CHECK_IN",
        hackathonId: HACKATHON,
        participantId: PARTICIPANT,
      }),
    );
    expect(state.scanHacker).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      eventId: "event-1",
      participantId: PARTICIPANT,
    });
    expect(el.textContent).toContain("Hedy Hacker");
    expect(el.textContent).toContain("First arrival");
  });

  it("sends a judge or volunteer pass to Staff check-in without asking the server", async () => {
    for (const [raw, message] of [
      [judgePassPayload(HACKATHON, JUDGE), "This is a judge pass. Use Staff check-in."],
      [
        volunteerPassPayload(HACKATHON, APPLICATION),
        "This is a volunteer pass. Use Staff check-in.",
      ],
    ] as const) {
      const { el, scan } = render();
      await scan(raw);
      expect(el.querySelector('[role="alertdialog"]')?.textContent).toBe(message);
    }
    expect(state.scanHacker).not.toHaveBeenCalled();
  });

  it("turns away a pass from another edition and anything that is not a pass", async () => {
    const other = "00000000-0000-4000-8000-000000000000";
    for (const [raw, message] of [
      [
        JSON.stringify({
          type: "CHECK_IN",
          hackathonId: other,
          participantId: PARTICIPANT,
        }),
        "different hackathon",
      ],
      ["https://example.com", "not a hackathon pass"],
    ] as const) {
      const { el, scan } = render();
      await scan(raw);
      expect(el.querySelector('[role="alertdialog"]')?.textContent).toContain(
        message,
      );
    }
    expect(state.scanHacker).not.toHaveBeenCalled();
  });
});
