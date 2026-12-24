// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { afterEach, describe, expect, it, vi } from "vitest";

import { JudgesTab } from "../JudgesTab";

Object.assign(globalThis, { React });

// The Connect hooks are stubbed, as in DangerZone.test.tsx; only the clipboard
// button matters here.
(
  globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const state = vi.hoisted(() => ({
  judges: [] as unknown[],
  setCheckedIn: vi.fn(),
  setActive: vi.fn(),
  confirmDialog: vi.fn(),
  downloadBlob: vi.fn(),
}));

vi.mock("@query/ui/ConfirmDialog", () => ({
  confirmDialog: state.confirmDialog,
}));

vi.mock("@/components/admin/download-blob", () => ({
  downloadBlob: state.downloadBlob,
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
  usePortalContext: () => ({ data: { role: "admin" } }),
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: () => ({
    data: { items: state.judges },
    isLoading: false,
    isError: false,
    error: null,
    refetch: () => undefined,
  }),
  useMutation: (method: { localName: string }) => ({
    isPending: false,
    mutate: (input: unknown) => {
      if (method.localName === "setCheckedIn") state.setCheckedIn(input);
      if (method.localName === "setActive") state.setActive(input);
    },
  }),
}));

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => undefined }),
}));

afterEach(() => {
  state.judges = [];
  state.setCheckedIn.mockReset();
  state.setActive.mockReset();
  state.confirmDialog.mockReset();
  state.downloadBlob.mockReset();
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

async function openCopyButton() {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => root.render(<JudgesTab hackathonId="h1" hackathonName="Hacklytics 2027" />));
  const buttons = () => [...container.querySelectorAll("button")];
  const add = buttons().find((b) => b.textContent?.includes("Add"));
  if (!add) throw new Error("no Add judge button");
  await act(async () => add.click());
  const copy = buttons().find((b) =>
    b.textContent?.includes("Copy apply link"),
  );
  if (!copy) throw new Error("no Copy apply link button");
  return { container, copy };
}

describe("JudgesTab apply link", () => {
  it("shows the link instead of failing silently when the clipboard rejects", async () => {
    vi.stubGlobal("navigator", {
      clipboard: {
        writeText: vi.fn(() => Promise.reject(new Error("denied"))),
      },
    });
    const { container, copy } = await openCopyButton();

    await act(async () => copy.click());

    expect(container.textContent).toContain("Couldn't copy. The link is");
    expect(container.textContent).toContain("/judge/register?hackathonId=h1");
  });

  it("says Copied when the clipboard accepts", async () => {
    vi.stubGlobal("navigator", {
      clipboard: { writeText: vi.fn(() => Promise.resolve()) },
    });
    const { container, copy } = await openCopyButton();

    await act(async () => copy.click());

    expect(container.textContent).toContain("Copied");
    expect(container.textContent).not.toContain("Couldn't copy");
  });

  it("clears the copy failure once a later copy succeeds", async () => {
    const writeText = vi
      .fn()
      .mockImplementationOnce(() => Promise.reject(new Error("denied")))
      .mockImplementation(() => Promise.resolve());
    vi.stubGlobal("navigator", { clipboard: { writeText } });
    const { container, copy } = await openCopyButton();

    await act(async () => copy.click());
    expect(container.textContent).toContain("Couldn't copy");
    await act(async () => copy.click());

    expect(container.textContent).toContain("Copied");
    expect(container.textContent).not.toContain("Couldn't copy");
  });
});

const at = (iso: string) => timestampFromDate(new Date(iso));

const judge = (over: Record<string, unknown>) => ({
  id: "j",
  name: "Judge",
  dietaryRestrictions: [],
  isActive: false,
  createdAt: at("2026-11-01T12:00:00Z"),
  assignments: [],
  ...over,
});

async function renderRoster() {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => root.render(<JudgesTab hackathonId="h1" hackathonName="Hacklytics 2027" />));
  const button = (text: string) => {
    const found = [...container.querySelectorAll("button")].find(
      (b) => b.textContent?.trim() === text,
    );
    if (!found) throw new Error(`no ${text} button`);
    return found;
  };
  return { container, button };
}

describe("JudgesTab review", () => {
  const waiting = judge({
    id: "w",
    name: "Waiting Wendy",
    company: "Acme Corp",
    phone: "555-0100",
    githubUrl: "https://github.com/wendy",
    linkedinUrl: "javascript:alert(1)",
    whyJudge: "I like demos",
    dietaryRestrictions: ["vegan", "nut-free"],
    assignments: [
      { hackathon: { id: "h1", name: "H" }, track: "Healthcare", isLead: true },
    ],
  });
  const approvedJudge = judge({
    id: "a",
    name: "Approved Andy",
    isActive: true,
  });

  it("hides the submitted details until Details is opened, then shows all of them", async () => {
    state.judges = [waiting];
    const { container, button } = await renderRoster();
    expect(container.textContent).not.toContain("Acme Corp");

    await act(async () => button("Details").click());

    const text = container.textContent ?? "";
    for (const expected of [
      "Acme Corp",
      "555-0100",
      "Healthcare",
      "I like demos",
      "vegan, nut-free",
      "https://github.com/wendy",
    ]) {
      expect(text).toContain(expected);
    }
    // Unsafe schemes render as text, never as a link.
    expect(container.querySelector('a[href^="javascript"]')).toBeNull();
    expect(container.querySelector('a[href="https://github.com/wendy"]')).not.toBeNull();
  });

  it.each([
    [true, "Attends in personYes"],
    [false, "Attends in personNo"],
    [undefined, "Attends in personNot asked"],
  ])("shows canAttendInPerson=%s in the details", async (answer, expected) => {
    state.judges = [judge({ id: "p", name: "Pat", canAttendInPerson: answer })];
    const { container, button } = await renderRoster();

    await act(async () => button("Details").click());

    expect(container.textContent).toContain(expected);
  });

  it("shows who is checked in, and checks a judge in or out by hand", async () => {
    const present = judge({
      id: "p",
      name: "Present Pia",
      isActive: true,
      checkedInAt: at("2026-11-01T14:00:00Z"),
    });
    state.judges = [waiting, approvedJudge, present];
    const { container } = await renderRoster();

    expect(container.textContent).toContain("2 approved · 1 checked in · 1 waiting");
    const row = (name: string) => {
      const found = [...container.querySelectorAll("li")].find((li) =>
        li.textContent?.includes(name),
      );
      if (!found) throw new Error(`no row for ${name}`);
      return found;
    };
    expect(row("Present Pia").textContent).toContain("Checked in");
    expect(row("Approved Andy").textContent).toContain("Not checked in");
    // A judge who has not been approved has nothing to check in to.
    expect(row("Waiting Wendy").textContent).not.toContain("checked in");
    expect(row("Waiting Wendy").textContent).not.toContain("Check in");

    const press = (name: string, label: string) =>
      act(async () =>
        [...row(name).querySelectorAll("button")]
          .find((b) => b.textContent === label)
          ?.click(),
      );
    await press("Approved Andy", "Check in");
    expect(state.setCheckedIn).toHaveBeenLastCalledWith({
      hackathonId: "h1",
      judgeId: "a",
      checkedIn: true,
    });
    await press("Present Pia", "Undo check-in");
    expect(state.setCheckedIn).toHaveBeenLastCalledWith({
      hackathonId: "h1",
      judgeId: "p",
      checkedIn: false,
    });
  });

  it("filters the roster by status", async () => {
    state.judges = [waiting, approvedJudge];
    const { container, button } = await renderRoster();
    expect(container.textContent).toContain("Waiting Wendy");
    expect(container.textContent).toContain("Approved Andy");

    await act(async () => button("Approved").click());
    expect(container.textContent).not.toContain("Waiting Wendy");
    expect(container.textContent).toContain("Approved Andy");

    await act(async () => button("Waiting").click());
    expect(container.textContent).toContain("Waiting Wendy");
    expect(container.textContent).not.toContain("Approved Andy");
  });
});

describe("JudgesTab spot", () => {
  it("shows each approved judge's answer and filters to those not accepted", async () => {
    state.judges = [
      judge({
        id: "y",
        name: "Accepted Ana",
        isActive: true,
        canAttendInPerson: true,
        spotAcceptedAt: at("2026-11-02T12:00:00Z"),
      }),
      judge({ id: "q", name: "Quiet Quinn", isActive: true }),
      judge({
        id: "n",
        name: "Declined Dee",
        isActive: true,
        canAttendInPerson: false,
      }),
    ];
    const { container, button } = await renderRoster();
    for (const expected of [
      "Spot accepted",
      "Spot not answered",
      "Spot declined",
    ]) {
      expect(container.textContent).toContain(expected);
    }

    await act(async () => button("Approved, not accepted (2)").click());

    expect(container.textContent).not.toContain("Accepted Ana");
    expect(container.textContent).toContain("Quiet Quinn");
    expect(container.textContent).toContain("Declined Dee");
  });

  it.each([
    [false, "can't attend"],
    [undefined, "haven't said"],
  ])(
    "asks before approving a judge whose in-person answer is %s",
    async (canAttendInPerson, message) => {
      state.judges = [judge({ canAttendInPerson })];
      const { button } = await renderRoster();

      state.confirmDialog.mockResolvedValueOnce(false);
      await act(async () => button("Approve").click());
      expect(state.confirmDialog).toHaveBeenLastCalledWith(
        expect.stringContaining(message),
      );
      expect(state.setActive).not.toHaveBeenCalled();

      state.confirmDialog.mockResolvedValueOnce(true);
      await act(async () => button("Approve").click());
      expect(state.setActive).toHaveBeenCalledWith({
        judgeId: "j",
        isActive: true,
      });
    },
  );
});

describe("JudgesTab CSV export", () => {
  it("downloads the judges the filter shows, one row each", async () => {
    state.judges = [
      judge({
        id: "w",
        name: "Wendy, PhD",
        email: "wendy@acme.com",
        company: "=Acme",
        canAttendInPerson: true,
        dietaryRestrictions: ["vegan", "nut-free"],
        assignments: [
          {
            hackathon: { id: "h1", name: "H" },
            track: "Healthcare",
            isLead: true,
          },
        ],
      }),
      judge({
        id: "a",
        name: "Approved Andy",
        isActive: true,
        checkedInAt: at("2026-11-01T14:00:00Z"),
      }),
    ];
    const { button } = await renderRoster();

    await act(async () => button("Waiting").click());
    await act(async () => button("Export CSV").click());

    expect(state.downloadBlob).toHaveBeenCalledTimes(1);
    const [blob, fileName] = state.downloadBlob.mock.calls[0] as [Blob, string];
    expect(fileName).toBe("hacklytics_2027_judges.csv");
    const [header, ...rows] = (await blob.text()).split("\n");
    expect(header).toBe(
      "Name,Email,Status,Checked in,Preferred track,Lead judge,Attends in person,Spot,Phone,Company,Title,Expertise,LinkedIn,GitHub,Previous judging experience,Why they want to judge,Dietary restrictions,Shirt size,Applied",
    );
    // Only Wendy is waiting. Commas are quoted, and a leading = cannot run as a formula.
    expect(rows).toEqual([
      '"Wendy, PhD",wendy@acme.com,Waiting,,Healthcare,Yes,Yes,,,\'=Acme,,,,,,,"vegan, nut-free",,2026-11-01T12:00:00.000Z',
    ]);
  });

  it("disables the export when no judge is shown", async () => {
    const { button } = await renderRoster();

    expect(button("Export CSV").disabled).toBe(true);
  });
});
