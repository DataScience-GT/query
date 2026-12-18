// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { judgePassPayload, volunteerPassPayload } from "../points/pass";
import { ScannerTab } from "../ScannerTab";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const HACKATHON = "6f1c2a9e-3b7d-4e21-9a55-0c8d7e4b2f10";
const PARTICIPANT = "1b2c3d4e-5f60-4718-8a9b-0c1d2e3f4a5b";
const JUDGE = "2c3d4e5f-6071-4829-8b0c-1d2e3f4a5b6c";
const APPLICATION = "3d4e5f60-7182-493a-8c1d-2e3f4a5b6c7d";

const state = vi.hoisted(() => ({
  shift: undefined as unknown,
  scanHacker: vi.fn(),
  noEvents: false,
  readOnly: false,
  isAdmin: true,
  attendees: [] as unknown[],
  // What the stand-in camera reads when it is pointed at a badge.
  raw: "",
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => state.readOnly,
  useIsAdmin: () => state.isAdmin,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) => {
    switch (method.localName) {
      case "getEvents":
        return {
          data: {
            items: state.noEvents
              ? []
              : [
                  {
                    id: "event-1",
                    name: "Lunch",
                    startTime: timestampFromDate(new Date(Date.now() - 60_000)),
                    endTime: timestampFromDate(
                      new Date(Date.now() + 3_600_000),
                    ),
                  },
                ],
          },
          isLoading: false,
          isError: false,
          refetch: () => undefined,
        };
      case "getEventAttendees":
        return {
          data: {
            attendees: state.attendees,
            matching: state.attendees.length,
          },
          isLoading: false,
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
    await press("Scan pass");
    await press("read");
  };
  return { el, scan };
}

beforeEach(() => {
  state.noEvents = false;
  state.readOnly = false;
  state.isAdmin = true;
  state.attendees = [];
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
    expect(el.querySelector('[role="img"]')?.getAttribute("aria-label")).toBe(
      "Your volunteer check-in pass",
    );
    expect(el.textContent).not.toContain("Scan pass");
  });

  it("opens the desk once they are checked in", () => {
    state.shift = { ...approvedShift, checkedIn: true };
    const { el } = render();
    expect(el.textContent).toContain("Scan pass");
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

  it("sends a judge or volunteer pass to their own desk without asking the server", async () => {
    for (const [raw, message] of [
      [
        judgePassPayload(HACKATHON, JUDGE),
        "This is a judge pass. Check judges and volunteers in on the judge and volunteer desk.",
      ],
      [
        volunteerPassPayload(HACKATHON, APPLICATION),
        "This is a volunteer pass. Check judges and volunteers in on the judge and volunteer desk.",
      ],
    ] as const) {
      const { el, scan } = render();
      await scan(raw);
      expect(el.querySelector('[role="alertdialog"]')?.textContent).toBe(
        message,
      );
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

describe("ScannerTab when nothing can be scanned yet", () => {
  const scanButton = (el: HTMLElement) =>
    [...el.querySelectorAll("button")].find((b) =>
      b.textContent?.includes("Scan pass"),
    );

  it("switches the button off and tells a volunteer what to do when no event is open", async () => {
    state.noEvents = true;
    const { el } = render();
    const button = scanButton(el);
    // aria-disabled, not :disabled, so a screen reader reads the reason with it.
    expect(button?.getAttribute("aria-disabled")).toBe("true");
    expect(button?.className).not.toContain("bg-accent");
    // An admin is the organizer, so they are not told to ask one.
    expect(el.textContent).toContain("This hackathon has no events yet.");
    expect(el.textContent).not.toContain("Ask an organizer");
    expect(button?.getAttribute("aria-describedby")).toBe(
      el.querySelector("p[id]")?.id,
    );
    // Nothing to choose, and no way to look people up without an event.
    expect(el.querySelector("#target-event")).toBeNull();
    expect(el.textContent).not.toContain("Find them by name");
    // The jargon the old hint used is gone.
    expect(el.textContent).not.toContain("Admin, Hackathons");
    // Events live in the hackathon admin page's Schedule tab.
    const add = [...el.querySelectorAll("a")].find(
      (link) => link.textContent === "Add an event in the Schedule tab",
    );
    expect(add?.getAttribute("href")).toMatch(
      /\/admin\/hackathons\/.+#schedule$/,
    );
  });

  it("tells a volunteer to ask an organizer to add an event", () => {
    state.noEvents = true;
    state.isAdmin = false;
    const { el } = render();
    expect(el.textContent).toContain(
      "This hackathon has no events yet. Ask an organizer to add one.",
    );
    // Only an admin can add one, so only they get the link.
    expect(el.querySelector('a[href$="#schedule"]')).toBeNull();
  });

  it("does not open the camera from the switched-off button", async () => {
    state.noEvents = true;
    const { el } = render();
    await act(async () => scanButton(el)?.click());
    expect(
      [...el.querySelectorAll("button")].some((b) => b.textContent === "read"),
    ).toBe(false);
  });

  it("says why a bug tester cannot scan", () => {
    state.readOnly = true;
    const { el } = render();
    expect(scanButton(el)?.getAttribute("aria-disabled")).toBe("true");
    expect(el.textContent).toContain("Read-only");
  });

  it("is a teal button that works once an event is chosen", () => {
    const { el } = render();
    const button = scanButton(el);
    expect(button?.getAttribute("aria-disabled")).toBeNull();
    expect(button?.className).toContain("bg-accent");
    expect(el.textContent).toContain("Find them by name");
  });
});

describe("ScannerTab roster", () => {
  it("names a poster QR check-in that way, with no typed-code wording", () => {
    state.attendees = [
      {
        id: "row-1",
        method: "code",
        checkedInAt: timestampFromDate(new Date()),
        participant: {
          id: PARTICIPANT,
          firstName: "Ada",
          lastName: "Lovelace",
        },
      },
      {
        id: "row-2",
        method: "scan",
        checkedInAt: timestampFromDate(new Date()),
        participant: { id: JUDGE, firstName: "Hedy", lastName: "Hacker" },
      },
    ];
    const { el } = render();
    expect(el.textContent).toContain("Poster QR");
    expect(el.textContent).toContain("Pass");
    expect(el.textContent).not.toContain("Event code");
  });
});
