// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { create } from "@bufbuild/protobuf";
import type { MessageInitShape } from "@bufbuild/protobuf";

import {
  UserServiceGetPortalContextResponseSchema,
  UserServiceMemberContextSchema,
} from "@query/contract/gen/query/v1/user_pb";

import { portalShellSections } from "../portal-nav-sections";
import PortalWrapper from "../PortalWrapper";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const mocks = vi.hoisted(() => ({
  pathname: "/dashboard",
  setTheme: vi.fn(),
  signOut: vi.fn(),
}));

vi.mock("next/navigation", () => ({ usePathname: () => mocks.pathname }));
vi.mock("next/link", () => ({
  default: ({
    children,
    ...props
  }: React.ComponentProps<"a"> & { children: React.ReactNode }) => (
    <a {...props}>{children}</a>
  ),
}));
vi.mock("next/image", () => ({ default: () => <img alt="" /> }));
vi.mock("next-auth/react", () => ({
  useSession: () => ({
    data: { user: { name: "Maya Patel", email: "maya@example.com" } },
  }),
  signOut: mocks.signOut,
}));
vi.mock("next-themes", () => ({
  useTheme: () => ({ theme: "dark", setTheme: mocks.setTheme }),
}));

const emptyMember = create(UserServiceMemberContextSchema);
const ctx = (
  overrides: MessageInitShape<
    typeof UserServiceGetPortalContextResponseSchema
  > = {},
) =>
  create(UserServiceGetPortalContextResponseSchema, {
    member: emptyMember,
    ...overrides,
  });
const memberCtx = ctx({ member: { ...emptyMember, isMember: true } });
const liveEdition = {
  registrationStatus: "approved",
  hackathon: {
    id: "h1",
    name: "Hacklytics 2027",
    status: "open",
    startDate: new Date(),
    endDate: new Date(Date.now() + 2 * 86_400_000),
  },
};

const viewers = {
  newcomer: portalShellSections(ctx(), []),
  member: portalShellSections(memberCtx, []),
  hacker: portalShellSections(ctx(), [liveEdition]),
  both: portalShellSections(memberCtx, [{ registrationStatus: "pending" }]),
  staff: portalShellSections(ctx({ isAdmin: true, isScanner: true }), []),
};

let unmount = () => {};
afterEach(() => {
  act(() => unmount());
  vi.clearAllMocks();
});

function shell(
  pathname: string,
  sections: React.ComponentProps<typeof PortalWrapper>["sections"],
) {
  act(() => unmount());
  mocks.pathname = pathname;
  const host = document.createElement("div");
  const root = createRoot(host);
  unmount = () => root.unmount();
  act(() =>
    root.render(
      <PortalWrapper sections={sections}>
        <main>page</main>
      </PortalWrapper>,
    ),
  );
  const find = (selector: string) => {
    const found = host.querySelector<HTMLElement>(selector);
    if (!found) throw new Error(`nothing matches ${selector}`);
    return found;
  };
  return { host, find, root: host.firstElementChild as HTMLElement };
}

/** A nav's own links and buttons, not the contents of its menus. */
const top = (nav: Element) => [
  ...nav.querySelectorAll<HTMLElement>(":scope > a, :scope > button"),
];
const texts = (elements: Iterable<Element>) =>
  [...elements].map((e) => e.textContent?.trim());
const hrefs = (root: Element) =>
  [...root.querySelectorAll("a")].map((a) => a.getAttribute("href"));
const named = (elements: HTMLElement[], text: string) => {
  const found = elements.find((e) => e.textContent?.trim() === text);
  if (!found) throw new Error(`no ${text} in ${texts(elements).join()}`);
  return found;
};

const PILL = 'nav[aria-label="Portal"]';
const TABS = 'nav[aria-label="Portal tabs"]';

describe("PortalWrapper", () => {
  it("leaves the shell off the pages a signed-out stranger sees", () => {
    for (const path of ["/hacklytics", "/judge/guest/x", "/judge/activate/x"]) {
      const { host, root } = shell(path, viewers.both);
      expect(host.querySelector("nav"), path).toBeNull();
      expect(root.className, path).not.toContain("portal-shell");
      expect(root.textContent, path).toBe("page");
    }
  });

  it("puts a single section's links straight in the top pill", () => {
    const { find } = shell("/dashboard", viewers.member);
    expect(texts(top(find(PILL)))).toEqual([
      "Home",
      "Club",
      "Bootcamp",
      "Club projects",
      "Subteams",
    ]);
    expect(find(PILL).querySelector("[popovertarget]")).toBeNull();
  });

  it("gives each of two sections a popover menu", () => {
    const { find } = shell("/dashboard", viewers.both);
    const pill = top(find(PILL));
    expect(texts(pill)).toEqual(["Home", "Hackathon", "Club"]);

    const menu = find(`#${named(pill, "Club").getAttribute("popovertarget")}`);
    expect(menu.getAttribute("popover")).toBe("auto");
    expect(hrefs(menu)).toEqual([
      "/club",
      "/club/bootcamp",
      "/initiatives",
      "/subteams",
    ]);
  });

  it("says where you are in the pill, the menu and the tab bar", () => {
    const { find } = shell("/club/bootcamp", viewers.both);
    const pill = top(find(PILL));
    expect(named(pill, "Club").getAttribute("aria-current")).toBe("true");
    expect(named(pill, "Hackathon").hasAttribute("aria-current")).toBe(false);
    expect(named(pill, "Home").hasAttribute("aria-current")).toBe(false);
    expect(
      find('#portal-menu-club [aria-current="page"]').textContent,
    ).toContain("Bootcamp");
    expect(
      named(top(find(TABS)), "Club").getAttribute("aria-current"),
    ).toBe("page");
  });

  it("keeps the phone's tab bar to four, ending in More", () => {
    const bar = (sections: (typeof viewers)[keyof typeof viewers]) =>
      texts(top(shell("/dashboard", sections).find(TABS)));

    expect(bar(viewers.newcomer)).toEqual(["Home", "More"]);
    expect(bar(viewers.member)).toEqual(["Home", "Club", "Projects", "More"]);
    expect(bar(viewers.hacker)).toEqual([
      "Home",
      "Hacklytics",
      "Hackathons",
      "More",
    ]);
    expect(bar(viewers.both)).toEqual(["Home", "Hackathon", "Club", "More"]);
    expect(bar(viewers.staff)).toEqual(["Home", "Hackathon", "Club", "More"]);
  });

  it("marks More on a page that no tab covers", () => {
    const current = (path: string) =>
      named(
        top(shell(path, viewers.member).find(TABS)),
        "More",
      ).getAttribute("aria-current");

    expect(current("/settings")).toBe("true");
    expect(current("/subteams")).toBe("true");
    expect(current("/club")).toBeNull();
  });

  it("lists every page behind More, with Settings, theme and sign out", () => {
    const { find } = shell("/dashboard", viewers.staff);
    const more = named(top(find(TABS)), "More");
    const sheet = find(`#${more.getAttribute("popovertarget")}`);
    expect(sheet.getAttribute("popover")).toBe("auto");

    const list = find('nav[aria-label="All pages"]');
    expect(hrefs(list)).toEqual([
      ...viewers.staff
        .filter((s) => s.id !== "home")
        .flatMap((s) => s.items.map((i) => i.href)),
      "/settings",
    ]);

    const buttons = [...list.querySelectorAll("button")];
    act(() => named(buttons, "Light theme").click());
    expect(mocks.setTheme).toHaveBeenCalledWith("light");
    act(() => named(buttons, "Sign out").click());
    expect(mocks.signOut).toHaveBeenCalledWith({ callbackUrl: "/login" });
  });

  it("keeps Settings, theme and sign out in the desktop account menu", () => {
    const { find } = shell("/settings", viewers.member);
    const menu = find("#portal-account");
    expect(hrefs(menu)).toEqual(["/settings"]);
    expect(texts(menu.querySelectorAll("button"))).toEqual([
      "Light theme",
      "Sign out",
    ]);
    expect(menu.textContent).toContain("maya@example.com");
    expect(
      find('[popovertarget="portal-account"]').textContent,
    ).toContain("Maya Patel");
  });

  it("draws the hackathon pages, and a hacker-only Home, in the bloom look", () => {
    const bloom = (path: string, sections: typeof viewers.both) =>
      shell(path, sections).root.classList.contains("portal-bloom");

    expect(bloom("/hackathons", viewers.both)).toBe(true);
    expect(bloom("/hackathons/hacklytics-2027/checkin", viewers.member)).toBe(
      true,
    );
    expect(bloom("/dashboard", viewers.hacker)).toBe(true);
    expect(bloom("/dashboard", viewers.both)).toBe(false);
    expect(bloom("/dashboard", viewers.member)).toBe(false);
    expect(bloom("/settings", viewers.hacker)).toBe(false);
  });
});
