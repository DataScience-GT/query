// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { AttendeesTab } from "../AttendeesTab";

Object.assign(globalThis, { React });
(
  globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const state = vi.hoisted(() => ({
  status: "open",
  attendees: [] as unknown[],
  interest: [] as unknown[],
  // Matching rows beyond the page on screen.
  offPage: 0,
  fetches: [] as { staleTime?: number }[],
}));

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("@/lib/use-is-client", () => ({ useIsClient: () => false }));
vi.mock("../RegistrationControls", () => ({
  RegistrationControls: () => null,
}));
vi.mock("../AcceptanceWaves", () => ({ AcceptanceWaves: () => null }));
vi.mock("../AttendeeStats", () => ({ AttendeeStats: () => null }));
vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useTransport: () => ({}),
  useMutation: () => ({ isPending: false, mutate: () => undefined }),
  useQuery: (method: { localName: string }) => {
    const answers: Record<string, unknown> = {
      adminGetAttendees: {
        attendees: state.attendees,
        matching: state.attendees.length + state.offPage,
      },
      getById: { status: state.status },
      listInterest: { items: state.interest },
      adminApplicantSchools: { items: [] },
    };
    return {
      data: answers[method.localName],
      isLoading: false,
      isFetching: false,
    };
  },
}));
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({
    invalidateQueries: () => undefined,
    setQueryData: () => undefined,
    fetchQuery: (options: { staleTime?: number }) => {
      state.fetches.push(options);
      return Promise.resolve({ items: [] });
    },
  }),
}));

const at = (iso: string) => timestampFromDate(new Date(iso));

const applicant = (over: Record<string, unknown> = {}) => ({
  id: "p1",
  userId: "u1",
  user: { name: "Ada Lovelace", email: "ada@example.com" },
  firstName: "Ada",
  lastName: "Lovelace",
  registrationStatus: "pending",
  registeredAt: at("2026-11-01T12:00:00.000Z"),
  dietaryRestrictions: [],
  teamName: "",
  ...over,
});

let root: ReturnType<typeof createRoot> | undefined;
const mount = (editionStatus = "open") => {
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => {
    root?.render(
      <AttendeesTab
        hackathonId="h1"
        hackathonName="Test"
        status={editionStatus}
      />,
    );
  });
  return host;
};
afterEach(() => {
  act(() => root?.unmount());
  document.body.innerHTML = "";
  state.status = "open";
  state.offPage = 0;
  state.fetches = [];
});

// Both the phone cards and the table are in the DOM (CSS hides one), so every
// query names the view it means.
const cards = (host: HTMLElement) =>
  Array.from(host.querySelectorAll<HTMLElement>("ul > li")).filter((li) =>
    li.querySelector("button[aria-expanded]"),
  );
const rows = (host: HTMLElement) =>
  Array.from(host.querySelectorAll<HTMLElement>("table tbody > tr")).filter(
    (tr) => tr.querySelector("button[aria-expanded]"),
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
    const text =
      host.querySelector("table tbody tr:nth-child(2)")?.textContent ?? "";
    expect(text).toContain("Georgia Tech");
    expect(text).not.toContain("Georgia Tech ·");
    expect(text).toContain("20 years old · Not specified");
  });
});

describe("AttendeesTab team", () => {
  it("names the team under the applicant on the row and the card, and in the details", () => {
    state.attendees = [applicant({ teamName: "Gradient Gang" })];
    const host = mount();
    expect(rows(host)[0]?.querySelectorAll("td")[2]?.textContent).toContain(
      "Team: Gradient Gang",
    );
    expect(cards(host)[0]?.textContent).toContain("Team: Gradient Gang");
    expandInTable(host);
    const details = host.querySelector("table tbody tr:nth-child(2)");
    expect(details?.textContent).toContain("TeamGradient Gang");
  });

  it("shows nothing about a team when there is none", () => {
    state.attendees = [applicant()];
    const host = mount();
    expect(rows(host)[0]?.textContent).not.toContain("Team");
    expect(cards(host)[0]?.textContent).not.toContain("Team");
    expandInTable(host);
    const details = host.querySelector("table tbody tr:nth-child(2)");
    expect(details?.textContent).not.toContain("Team");
  });
});

describe("AttendeesTab placeholders", () => {
  it("shows an em dash in the table and nothing on the card", () => {
    state.attendees = [applicant()];
    const host = mount();
    const cells = rows(host)[0]?.querySelectorAll("td");
    // School and major: one dash each.
    expect(cells?.[3]?.textContent).toBe("——");
    const card = cards(host)[0]?.textContent ?? "";
    expect(card).not.toContain("—");
    expect(card).not.toContain("N/A");
  });

  it("labels the email date on the card", () => {
    state.attendees = [
      applicant({
        registrationStatus: "approved",
        acceptanceEmailSentAt: at("2026-11-02T12:00:00.000Z"),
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
        acceptanceEmailSentAt: at("2026-11-02T12:00:00.000Z"),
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
    const table = actionLabels(
      tableRow?.querySelector("td:last-child") as HTMLElement,
    );
    const card = actionLabels(cards(host)[0] as HTMLElement);
    expect(table.length).toBeGreaterThan(0);
    expect(card).toEqual(table);
  });
});

describe("AttendeesTab row actions", () => {
  const actionCell = (host: HTMLElement) =>
    rows(host)[0]?.querySelector("td:last-child") as HTMLElement;
  const buttonsOutsideMenu = (cell: HTMLElement) =>
    Array.from(cell.querySelectorAll("button")).filter(
      (b) =>
        b.getAttribute("role") !== "menuitem" &&
        !b.hasAttribute("popovertarget"),
    );
  const menuLabels = (cell: HTMLElement) =>
    Array.from(cell.querySelectorAll('[role="menuitem"]')).map((b) =>
      b.textContent?.trim(),
    );

  it("gives a row under review one next step and puts the rest in a menu", () => {
    state.attendees = [applicant()];
    const cell = actionCell(mount());
    expect(buttonsOutsideMenu(cell).map((b) => b.textContent?.trim())).toEqual([
      "Accept and email",
    ]);
    expect(cell.querySelector("button[popovertarget]")?.textContent).toContain(
      "More",
    );
    expect(menuLabels(cell)).toEqual([
      "Accept without email",
      "Mark as waitlisted",
      "Mark as not accepted",
    ]);
  });

  it("asks an accepted row to email first, then to check in once the edition is live", () => {
    state.attendees = [applicant({ registrationStatus: "approved" })];
    expect(
      buttonsOutsideMenu(actionCell(mount("in_progress"))).map((b) =>
        b.textContent?.trim(),
      ),
    ).toEqual(["Email acceptance"]);
    act(() => root?.unmount());
    document.body.innerHTML = "";

    state.attendees = [
      applicant({
        registrationStatus: "approved",
        acceptanceEmailSentAt: at("2026-11-02T12:00:00.000Z"),
      }),
    ];
    expect(
      buttonsOutsideMenu(actionCell(mount("in_progress"))).map((b) =>
        b.textContent?.trim(),
      ),
    ).toEqual(["Check in"]);
  });

  it("keeps Check in in the menu until the edition is live", () => {
    state.attendees = [
      applicant({
        registrationStatus: "approved",
        acceptanceEmailSentAt: at("2026-11-02T12:00:00.000Z"),
      }),
    ];
    const cell = actionCell(mount("open"));
    expect(buttonsOutsideMenu(cell)).toEqual([]);
    expect(menuLabels(cell)).toContain("Check in");
  });

  it("marks the undoing menu items as dangerous", () => {
    state.attendees = [
      applicant({
        registrationStatus: "approved",
        acceptanceEmailSentAt: at("2026-11-02T12:00:00.000Z"),
      }),
    ];
    const cell = actionCell(mount());
    const dangerous = Array.from(cell.querySelectorAll('[role="menuitem"]'))
      .filter((b) => b.className.includes("text-[var(--danger)]"))
      .map((b) => b.textContent?.trim());
    expect(dangerous).toEqual(["Revoke acceptance", "Mark as not accepted"]);
  });

  it("does not repeat the row's actions in the expanded application", () => {
    state.attendees = [applicant()];
    const host = mount();
    expandInTable(host);
    const details = host.querySelector("table tbody tr:nth-child(2)");
    expect(details?.textContent).not.toContain("Decision");
    expect(details?.querySelectorAll("button").length).toBe(0);
  });

  it("offers a not-accepted row a second look rather than a second no", () => {
    state.attendees = [applicant({ registrationStatus: "rejected" })];
    const cell = actionCell(mount());
    expect(buttonsOutsideMenu(cell).map((b) => b.textContent?.trim())).toEqual([
      "Reconsider",
    ]);
    expect(menuLabels(cell)).not.toContain("Mark as not accepted");
  });

  it("keeps every menu id unique, though the card and the table are both in the page", () => {
    state.attendees = [applicant()];
    const host = mount();
    const ids = Array.from(host.querySelectorAll("[popover]")).map((m) => m.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids.length).toBe(2);
  });

  it("shows the badge's words in the status column", () => {
    state.attendees = [
      applicant(),
      applicant({ id: "p2", registrationStatus: "rejected" }),
    ];
    const host = mount();
    const status = (i: number) =>
      rows(host)[i]?.querySelectorAll("td")[4]?.textContent;
    expect(status(0)).toContain("Under review");
    expect(status(1)).toContain("Not accepted");
  });
});

describe("AttendeesTab selection", () => {
  it("ticks the same row from a card, and selects the page from the card list", () => {
    state.attendees = [
      applicant(),
      applicant({
        id: "p2",
        userId: "u2",
        user: { name: "Grace Hopper", email: "grace@example.com" },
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

describe("AttendeesTab bulk reads", () => {
  it("never answers select all or export from the cache", async () => {
    state.attendees = [applicant()];
    state.offPage = 4;
    const host = mount();
    const press = (label: string) =>
      act(async () =>
        Array.from(host.querySelectorAll("button"))
          .find((b) => b.textContent?.trim() === label)
          ?.click(),
      );
    act(() =>
      host
        .querySelector<HTMLInputElement>(
          'ul input[aria-label="Select all on this page"]',
        )
        ?.click(),
    );
    await press("Select all 5 matching");
    await press("Export CSV");
    expect(state.fetches.map((f) => f.staleTime)).toEqual([0, 0]);
  });
});

describe("AttendeesTab interest list", () => {
  it("shows experience labels and dashes for blanks", () => {
    state.status = "announced";
    state.interest = [
      {
        userId: "u1",
        name: "A",
        email: "a@x.io",
        school: "",
        experience: "first",
      },
      {
        userId: "u2",
        name: "B",
        email: "b@x.io",
        school: "MIT",
        country: "US",
        graduationYear: 2027,
      },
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

describe("AttendeesTab avatars", () => {
  it("proxies trusted OAuth avatars through /_next/image instead of requesting them directly", () => {
    const google = "https://lh3.googleusercontent.com/a/ACg8ocK123=s96-c";
    state.attendees = [
      applicant({
        user: { name: "Ada", email: "ada@example.com", image: google },
      }),
    ];
    const host = mount();
    const img = rows(host)[0]?.querySelector<HTMLImageElement>("img");
    expect(img?.getAttribute("src")).toMatch(/^\/_next\/image\?/);
    expect(img?.getAttribute("src")).toContain(encodeURIComponent(google));
  });

  it("replaces untrusted external and same-origin action URLs with the default avatar", () => {
    state.attendees = [
      applicant({
        id: "p1",
        user: {
          name: "Tracker",
          email: "t@example.com",
          image: "https://attacker.example/pixel.png",
        },
      }),
      applicant({
        id: "p2",
        user: {
          name: "Csrf",
          email: "c@example.com",
          image:
            "https://dsgt.org/judge/activate/00000000-0000-0000-0000-000000000001?sig=abc",
        },
      }),
      applicant({
        id: "p3",
        user: {
          name: "RelativeCsrf",
          email: "r@example.com",
          image: "/judge/activate/00000000-0000-0000-0000-000000000001?sig=abc",
        },
      }),
    ];
    const host = mount();
    const srcs = rows(host).map((row) =>
      row.querySelector("img")?.getAttribute("src"),
    );
    expect(srcs).toEqual([
      "/avatars/default.svg",
      "/avatars/default.svg",
      "/avatars/default.svg",
    ]);
  });

  it("keeps uploaded raster data URIs inline", () => {
    const dataUri =
      "data:image/webp;base64,UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA=";
    state.attendees = [
      applicant({
        user: { name: "Ada", email: "ada@example.com", image: dataUri },
      }),
    ];
    const host = mount();
    const img = rows(host)[0]?.querySelector<HTMLImageElement>("img");
    expect(img?.getAttribute("src")).toBe(dataUri);
  });
});
