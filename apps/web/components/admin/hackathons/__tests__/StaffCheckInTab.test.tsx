// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";

import { judgePassPayload, volunteerPassPayload } from "../points/pass";
import { StaffCheckInTab } from "../StaffCheckInTab";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const HACKATHON = "6f1c2a9e-3b7d-4e21-9a55-0c8d7e4b2f10";
const PARTICIPANT = "1b2c3d4e-5f60-4718-8a9b-0c1d2e3f4a5b";
const JUDGE = "2c3d4e5f-6071-4829-8b0c-1d2e3f4a5b6c";
const APPLICATION = "3d4e5f60-7182-493a-8c1d-2e3f4a5b6c7d";

const state = vi.hoisted(() => ({
  isAdmin: true,
  readOnly: false,
  shift: undefined as unknown,
  matches: [] as unknown[],
  search: vi.fn(),
  scanJudge: vi.fn(),
  scanVolunteer: vi.fn(),
  checkInByUser: vi.fn(),
  invalidate: vi.fn(),
  // What the stand-in camera reads when it is pointed at a pass.
  raw: "",
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => state.readOnly,
  useIsAdmin: () => state.isAdmin,
}));

// Typing settles at once, so a search needs no timers.
vi.mock("@/components/admin/hackathons/points/use-debounced", () => ({
  useDebounced: <T,>(value: T) => value,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (
    method: { localName: string },
    input: unknown,
    options: { enabled?: boolean },
  ) => {
    if (method.localName === "myShift") {
      return { data: state.shift, isPending: state.shift === undefined };
    }
    state.search(input, options);
    return {
      data: options.enabled === false ? undefined : { items: state.matches },
      isLoading: false,
      isError: false,
      error: null,
    };
  },
  useMutation: (method: { localName: string }) => ({
    mutateAsync: (input: unknown) => {
      switch (method.localName) {
        case "scanJudgePass":
          return state.scanJudge(input);
        case "scanVolunteerPass":
          return state.scanVolunteer(input);
        default:
          return state.checkInByUser(input);
      }
    },
  }),
}));

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: state.invalidate }),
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

const checkedInShift = {
  gated: false,
  approved: false,
  checkedIn: true,
};

/** What the server throws for a second check-in of the same person. */
const conflict = (message: string) =>
  new ConnectError(message, Code.AlreadyExists);

let mounted: { root: ReturnType<typeof createRoot>; el: HTMLElement }[] = [];
function render() {
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  mounted.push({ root, el });
  act(() => root.render(<StaffCheckInTab hackathonId={HACKATHON} />));
  const press = async (label: string, exact = false) => {
    await act(async () =>
      [...el.querySelectorAll("button")]
        .find((b) =>
          exact ? b.textContent === label : b.textContent?.includes(label),
        )
        ?.click(),
    );
  };
  // Opens the camera and reads one pass.
  const scan = async (raw: string) => {
    state.raw = raw;
    await press("Scan pass", true);
    await press("read");
  };
  const alert = () => el.querySelector('[role="alertdialog"]')?.textContent;
  return { el, press, scan, alert };
}

beforeEach(() => {
  state.isAdmin = true;
  state.readOnly = false;
  state.shift = checkedInShift;
  state.matches = [];
  state.search.mockReset();
  state.invalidate.mockReset();
  state.scanJudge.mockReset().mockResolvedValue({ name: "Ada Judge" });
  state.scanVolunteer.mockReset().mockResolvedValue({ name: "Vic Volunteer" });
  state.checkInByUser.mockReset().mockResolvedValue({ name: "Sid Staff" });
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

describe("StaffCheckInTab scanning", () => {
  it("checks a judge in from their pass and says so", async () => {
    const { el, scan } = render();
    await scan(judgePassPayload(HACKATHON, JUDGE));
    // A pass read by the camera is audited as a scan.
    expect(state.scanJudge).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      judgeId: JUDGE,
      method: "scan",
    });
    expect(el.textContent).toContain("Ada Judge");
    expect(el.textContent).toContain("Judge checked in");
    expect(state.scanVolunteer).not.toHaveBeenCalled();
  });

  it("checks a volunteer in from their pass, when an admin scans it", async () => {
    const { el, scan } = render();
    await scan(volunteerPassPayload(HACKATHON, APPLICATION));
    expect(state.scanVolunteer).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      applicationId: APPLICATION,
      method: "scan",
    });
    expect(el.textContent).toContain("Vic Volunteer");
    expect(el.textContent).toContain("Volunteer checked in");
    expect(state.scanJudge).not.toHaveBeenCalled();
  });

  it("works judges alone for a checked-in volunteer, without asking the server about volunteers", async () => {
    state.isAdmin = false;
    const { el, scan } = render();
    expect(el.textContent).toContain("An admin has to scan volunteers.");

    await scan(judgePassPayload(HACKATHON, JUDGE));
    expect(state.scanJudge).toHaveBeenCalledTimes(1);

    const second = render();
    await second.scan(volunteerPassPayload(HACKATHON, APPLICATION));
    expect(second.alert()).toContain("Only an admin can check a volunteer in");
    expect(state.scanVolunteer).not.toHaveBeenCalled();
  });

  it("sends a hacker pass to the hacker desk without asking the server", async () => {
    const { scan, alert } = render();
    await scan(
      JSON.stringify({
        type: "CHECK_IN",
        hackathonId: HACKATHON,
        participantId: PARTICIPANT,
      }),
    );
    expect(alert()).toBe(
      "This is a hacker pass. Check hackers in on the hacker desk.",
    );
    expect(state.scanJudge).not.toHaveBeenCalled();
    expect(state.scanVolunteer).not.toHaveBeenCalled();
  });

  it("shows a second check-in as already checked in, not as a failure", async () => {
    state.scanJudge.mockRejectedValue(
      conflict("Ada Judge is already checked in."),
    );
    const { el, scan, alert } = render();
    await scan(judgePassPayload(HACKATHON, JUDGE));
    expect(el.querySelector('[role="status"]')?.textContent).toContain(
      "Ada Judge is already checked in.",
    );
    expect(alert()).toBeUndefined();
  });

  it("shows any other refusal in the dialog", async () => {
    state.scanJudge.mockRejectedValue(
      new ConnectError(
        "Ada Judge is not an approved judge for this hackathon.",
        Code.FailedPrecondition,
      ),
    );
    const { scan, alert } = render();
    await scan(judgePassPayload(HACKATHON, JUDGE));
    expect(alert()).toBe(
      "Ada Judge is not an approved judge for this hackathon.",
    );
  });

  it("turns away a pass from another edition and anything that is not a pass", async () => {
    const other = "00000000-0000-4000-8000-000000000000";
    for (const [raw, message] of [
      [judgePassPayload(other, JUDGE), "different hackathon"],
      [volunteerPassPayload(other, APPLICATION), "different hackathon"],
      ["https://example.com", "not a hackathon pass"],
    ] as const) {
      const { scan, alert } = render();
      await scan(raw);
      expect(alert()).toContain(message);
    }
    expect(state.scanJudge).not.toHaveBeenCalled();
    expect(state.scanVolunteer).not.toHaveBeenCalled();
  });
});

describe("StaffCheckInTab finding by name", () => {
  const search = async (text: string) => {
    const view = render();
    await view.press("Find them by name");
    const field = view.el.querySelector<HTMLInputElement>(
      "#staff-check-in-search",
    );
    if (!field) throw new Error("no search field");
    await act(async () => {
      // React tracks the value through the native setter.
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )?.set?.call(field, text);
      field.dispatchEvent(new Event("input", { bubbles: true }));
    });
    return view;
  };

  it("asks for two letters before it searches", async () => {
    await search("a");
    expect(state.search).toHaveBeenLastCalledWith(
      { hackathonId: HACKATHON, query: "a" },
      expect.objectContaining({ enabled: false }),
    );
  });

  it("lists judges and volunteers with what they are and whether they are in", async () => {
    state.matches = [
      { id: "j1", kind: "judge", name: "Ada Judge", checkedIn: false },
      { id: "j2", kind: "judge", name: "Alan Judge", checkedIn: true },
      { id: "a1", kind: "volunteer", name: "Avi Volunteer", checkedIn: false },
    ];
    const { el } = await search("ad");
    const rows = [...el.querySelectorAll("li")];
    expect(rows.map((li) => li.textContent)).toEqual([
      "Ada JudgeJudgeCheck in",
      "Alan JudgeJudgeChecked in",
      "Avi VolunteerVolunteerCheck in",
    ]);
    // A person who is already in has nothing to tap.
    expect(rows[1]?.querySelector("button")).toBeNull();
  });

  it("checks a judge in by tapping their name, and a volunteer by theirs", async () => {
    state.matches = [
      { id: "j1", kind: "judge", name: "Ada Judge", checkedIn: false },
      { id: "a1", kind: "volunteer", name: "Avi Volunteer", checkedIn: false },
    ];
    const { el } = await search("ad");
    const tap = async (name: string) =>
      act(async () =>
        [...el.querySelectorAll<HTMLButtonElement>("li button")]
          .find((b) => b.textContent?.includes(name))
          ?.click(),
      );

    // A tapped name is audited as a manual check-in, not a scan.
    await tap("Ada Judge");
    expect(state.scanJudge).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      judgeId: "j1",
      method: "manual",
    });
    expect(el.textContent).toContain("Ada Judge is checked in.");
    expect(state.invalidate).toHaveBeenCalledWith({
      queryKey: createConnectQueryKey({
        schema: HackathonCheckInService.method.searchStaffCheckIn,
        input: { hackathonId: HACKATHON },
        cardinality: undefined,
      }),
    });

    await tap("Avi Volunteer");
    expect(state.scanVolunteer).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      applicationId: "a1",
      method: "manual",
    });
  });

  it("asks before approving a volunteer role with no application, then checks them in by account", async () => {
    state.matches = [
      {
        id: "user-9",
        kind: "staff",
        name: "Sid Staff",
        checkedIn: false,
        application: "none",
      },
    ];
    const { el, press } = await search("sid");
    const rows = () =>
      [...el.querySelectorAll("li")].map((li) => li.textContent);
    expect(rows()).toEqual(["Sid StaffVolunteer, has not appliedCheck in"]);

    // The first tap writes nothing.
    await act(async () =>
      el.querySelector<HTMLButtonElement>("li button")?.click(),
    );
    expect(state.checkInByUser).not.toHaveBeenCalled();
    expect(el.textContent).toContain(
      "Sid Staff holds the volunteer role but has not applied. Checking them in approves their application.",
    );

    await press("Cancel");
    expect(state.checkInByUser).not.toHaveBeenCalled();
    expect(el.textContent).not.toContain("Approve and check in");

    await act(async () =>
      el.querySelector<HTMLButtonElement>("li button")?.click(),
    );
    await press("Approve and check in");
    expect(state.checkInByUser).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      userId: "user-9",
    });
    expect(state.scanVolunteer).not.toHaveBeenCalled();
    expect(el.textContent).toContain("Sid Staff is checked in.");
  });

  it("shows the server's reason when a check-in is refused", async () => {
    state.matches = [
      { id: "j1", kind: "judge", name: "Ada Judge", checkedIn: false },
    ];
    state.scanJudge.mockRejectedValue(
      new ConnectError(
        "Ada Judge is already checked in.",
        Code.FailedPrecondition,
      ),
    );
    const { el } = await search("ada");
    await act(async () =>
      el.querySelector<HTMLButtonElement>("li button")?.click(),
    );
    expect(el.querySelector('[role="alert"]')?.textContent).toBe(
      "Ada Judge is already checked in.",
    );
  });

  it("holds the buttons for a bug tester", async () => {
    state.readOnly = true;
    state.matches = [
      { id: "j1", kind: "judge", name: "Ada Judge", checkedIn: false },
    ];
    const { el } = await search("ada");
    expect(el.querySelector<HTMLButtonElement>("li button")?.disabled).toBe(
      true,
    );
  });
});

describe("StaffCheckInTab for a volunteer who is not checked in", () => {
  it("says why and shows their own pass instead of the desk", () => {
    state.shift = {
      gated: true,
      applicationId: APPLICATION,
      approved: true,
      checkedIn: false,
    };
    const { el } = render();
    expect(el.textContent).toContain("You're not checked in yet");
    expect(el.querySelector('[role="img"]')?.getAttribute("aria-label")).toBe(
      "Your volunteer check-in pass",
    );
    expect(el.textContent).not.toContain("Scan pass");
  });
});

describe("StaffCheckInTab desk layout", () => {
  it("offers one big button and a quiet way to look people up, not two tabs", () => {
    const { el } = render();
    expect(el.querySelector('[role="tablist"]')).toBeNull();
    const buttons = [...el.querySelectorAll("button")].map(
      (b) => b.textContent,
    );
    expect(buttons).toEqual(["Scan pass", "No pass? Find them by name"]);
  });

  it("goes to the name search and back to scanning", async () => {
    const { el, press } = render();
    await press("Find them by name");
    expect(el.querySelector("#staff-check-in-search")).not.toBeNull();
    await press("Scan a pass instead");
    expect(el.querySelector("#staff-check-in-search")).toBeNull();
    expect(el.textContent).toContain("Scan pass");
  });

  it("switches the scan button off and says why for a bug tester", () => {
    state.readOnly = true;
    const { el } = render();
    const scan = el.querySelector("button");
    expect(scan?.getAttribute("aria-disabled")).toBe("true");
    expect(scan?.className).not.toContain("bg-accent");
    expect(el.textContent).toContain("Read-only");
  });
});
