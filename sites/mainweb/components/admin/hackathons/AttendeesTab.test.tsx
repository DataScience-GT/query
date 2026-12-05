// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { AttendeesTab } from "./AttendeesTab";

Object.assign(globalThis, { React });
(
  globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const state = vi.hoisted(() => ({
  status: "open",
  attendees: [] as unknown[],
  interest: [] as unknown[],
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("@/lib/use-is-client", () => ({ useIsClient: () => false }));
vi.mock("./RegistrationControls", () => ({ RegistrationControls: () => null }));
vi.mock("./AcceptanceWaves", () => ({ AcceptanceWaves: () => null }));
vi.mock("./AttendeeStats", () => ({ AttendeeStats: () => null }));
vi.mock("@/lib/trpc", () => {
  const mutation = () => ({
    useMutation: () => ({ isPending: false, mutate: () => undefined }),
  });
  const none = { invalidate: () => undefined };
  const query = (get: () => unknown) => ({
    useQuery: () => ({ data: get(), isLoading: false, isFetching: false }),
  });
  return {
    trpc: {
      useUtils: () => ({ hackathon: new Proxy({}, { get: () => none }) }),
      hackathon: {
        adminGetAttendees: query(() => ({
          attendees: state.attendees,
          matching: state.attendees.length,
        })),
        analytics: query(() => undefined),
        getById: query(() => ({ status: state.status })),
        listInterest: query(() => state.interest),
        adminApplicantSchools: query(() => []),
        updateParticipantStatus: mutation(),
        batchUpdateParticipantStatus: mutation(),
        sendMassAcceptanceEmails: mutation(),
      },
    },
  };
});

const applicant = (over: Record<string, unknown> = {}) => ({
  id: "p1",
  userId: "u1",
  user: { name: "Ada Lovelace", email: "ada@example.com", image: null },
  firstName: "Ada",
  lastName: "Lovelace",
  registrationStatus: "pending",
  registeredAt: "2026-11-01T12:00:00.000Z",
  school: null,
  major: null,
  levelOfStudy: null,
  graduationYear: null,
  age: null,
  gender: null,
  country: null,
  phone: null,
  emergencyContact: null,
  emergencyPhone: null,
  dietaryRestrictions: [],
  ...over,
});

let root: ReturnType<typeof createRoot> | undefined;
const mount = () => {
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => {
    root?.render(
      <AttendeesTab hackathonId="h1" hackathonName="Test" status="open" />,
    );
  });
  return host;
};
afterEach(() => {
  act(() => root?.unmount());
  document.body.innerHTML = "";
  state.status = "open";
});

// Both the phone cards and the table are in the DOM (CSS hides one), so every
// query names the view it means.
const cards = (host: HTMLElement) =>
  Array.from(host.querySelectorAll<HTMLElement>("ul > li")).filter((li) =>
    li.querySelector('button[aria-expanded]'),
  );
const rows = (host: HTMLElement) =>
  Array.from(host.querySelectorAll<HTMLElement>("table tbody > tr")).filter(
    (tr) => tr.querySelector('button[aria-expanded]'),
  );
const expandInTable = (host: HTMLElement) =>
  act(() =>
    host
      .querySelector<HTMLButtonElement>("table button[aria-expanded]")
      ?.click(),
  );
const actionLabels = (container: HTMLElement) =>
  Array.from(container.querySelectorAll("button"))
    .filter((b) => !b.hasAttribute("aria-expanded"))
    .map((b) => b.textContent?.trim());

describe("AttendeesTab expanded details", () => {
  it("leaves out education and age when they are blank", () => {
    state.attendees = [applicant()];
    const host = mount();
    expandInTable(host);
    const details = host.querySelector("table tbody tr:nth-child(2)");
    const text = details?.textContent ?? "";
    expect(text).toContain("Application details");
    expect(text).not.toContain("Education");
    expect(text).not.toContain("years old");
    expect(text).not.toContain("class of");
    expect(text).not.toContain("Emergency contact");
    expect(text).toContain("Not specified");
  });

  it("joins the parts that are present", () => {
    state.attendees = [
      applicant({ school: "Georgia Tech", age: 20, major: "CS" }),
    ];
    const host = mount();
    expandInTable(host);
    const text = host.querySelector("table tbody tr:nth-child(2)")?.textContent ?? "";
    expect(text).toContain("Georgia Tech");
    expect(text).not.toContain("Georgia Tech ·");
    expect(text).toContain("20 years old · Not specified");
  });
});

describe("AttendeesTab placeholders", () => {
  it("shows an em dash in the table and nothing on the card", () => {
    state.attendees = [applicant()];
    const host = mount();
    const cells = rows(host)[0]?.querySelectorAll("td");
    // School and major: one dash each.
    expect(cells?.[5]?.textContent).toBe("——");
    const card = cards(host)[0]?.textContent ?? "";
    expect(card).not.toContain("—");
    expect(card).not.toContain("N/A");
  });

  it("labels the email date on the card", () => {
    state.attendees = [
      applicant({
        registrationStatus: "approved",
        acceptanceEmailSentAt: "2026-11-02T12:00:00.000Z",
      }),
    ];
    const host = mount();
    expect(cards(host)[0]?.textContent).toContain("Emailed 11/2/2026");
  });
});

describe("AttendeesTab actions", () => {
  const cases: [string, Record<string, unknown>][] = [
    ["pending", {}],
    ["approved, not emailed", { registrationStatus: "approved" }],
    [
      "approved, emailed",
      {
        registrationStatus: "approved",
        acceptanceEmailSentAt: "2026-11-02T12:00:00.000Z",
      },
    ],
    ["waitlisted", { registrationStatus: "waitlisted" }],
    ["rejected", { registrationStatus: "rejected" }],
    ["checked in", { registrationStatus: "checked_in" }],
  ];
  it.each(cases)("%s: the card offers the table's buttons", (_name, over) => {
    state.attendees = [applicant(over)];
    const host = mount();
    const tableRow = rows(host)[0];
    const table = actionLabels(tableRow?.querySelector("td:last-child") as HTMLElement);
    const card = actionLabels(cards(host)[0] as HTMLElement);
    expect(table.length).toBeGreaterThan(0);
    expect(card).toEqual(table);
  });
});

describe("AttendeesTab selection", () => {
  it("ticks the same row from a card, and selects the page from the card list", () => {
    state.attendees = [
      applicant(),
      applicant({
        id: "p2",
        userId: "u2",
        user: { name: "Grace Hopper", email: "grace@example.com", image: null },
      }),
    ];
    const host = mount();
    const tableBoxes = () =>
      Array.from(
        host.querySelectorAll<HTMLInputElement>(
          'table tbody input[type="checkbox"]',
        ),
      );
    act(() =>
      cards(host)[0]
        ?.querySelector<HTMLInputElement>('input[type="checkbox"]')
        ?.click(),
    );
    expect(tableBoxes().map((b) => b.checked)).toEqual([true, false]);

    const selectAll = host.querySelector<HTMLInputElement>(
      'ul input[aria-label="Select all on this page"]',
    );
    act(() => selectAll?.click());
    expect(tableBoxes().map((b) => b.checked)).toEqual([true, true]);
    expect(selectAll?.checked).toBe(true);
  });
});

describe("AttendeesTab interest list", () => {
  it("shows experience labels and dashes for blanks", () => {
    state.status = "announced";
    state.interest = [
      { userId: "u1", name: "A", email: "a@x.io", school: "", country: null, graduationYear: null, experience: "first" },
      { userId: "u2", name: "B", email: "b@x.io", school: "MIT", country: "US", graduationYear: 2027, experience: null },
    ];
    const host = mount();
    const [first, second] = Array.from(
      host.querySelectorAll<HTMLElement>("table tbody tr"),
    );
    // Columns: name, email, school, country, grad year, experience.
    expect(first?.children[2]?.textContent).toBe("—");
    expect(first?.children[5]?.textContent).toBe("This would be my first");
    expect(second?.children[5]?.textContent).toBe("—");
  });
});
