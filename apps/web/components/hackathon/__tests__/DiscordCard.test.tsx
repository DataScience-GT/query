// @vitest-environment jsdom
import type * as ConnectQuery from "@connectrpc/connect-query";
import type * as ReactQuery from "@tanstack/react-query";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";

import { DiscordCard, linkedRolesHint, requiredLine } from "../DiscordCard";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const NO_ROLES = { hacker: false, judge: false, volunteer: false };
const FLOWER = { key: "lily", number: 4, name: "Lily" };

const mock = vi.hoisted(() => ({ data: {} as Record<string, unknown> }));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<typeof ConnectQuery>()),
  useQuery: () => ({ data: mock.data }),
  useMutation: () => ({ isPending: false, mutate: vi.fn() }),
}));

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<typeof ReactQuery>()),
  useQueryClient: () => ({ invalidateQueries: vi.fn() }),
}));

/** What `DiscordService.myDiscord` answers, with the parts a test cares about set. */
function answer(over: Record<string, unknown> = {}) {
  mock.data = {
    hackathon: { id: "h1", name: "Hacklytics 2027" },
    enabled: true,
    eligible: true,
    roles: { ...NO_ROLES, hacker: true },
    linked: false,
    username: undefined,
    foodGroup: FLOWER,
    fasting: false,
    ramadanOptIn: false,
    ...over,
  };
}

function render(
  props: { bloom?: boolean; hackathonId?: string; secondary?: boolean } = {},
) {
  const container = document.createElement("div");
  const root = createRoot(container);
  act(() => root.render(<DiscordCard hackathonId="h1" {...props} />));
  return container;
}

const joinLink = (view: HTMLElement) =>
  [...view.querySelectorAll("a")].find(
    (a) => a.textContent === "Join the Hacklytics Discord",
  );

describe("DiscordCard bloom", () => {
  it("leaves the bloom to the page header on a Hacklytics edition", () => {
    answer({ enabled: false });
    const view = render({ bloom: true });
    expect(view.textContent).not.toContain("Your bloom");
    expect(view.querySelector("img")).toBeNull();
  });

  it("does not repeat the bloom beside a linked username either", () => {
    answer({ linked: true, username: "ada" });
    const view = render({ bloom: true });
    expect(view.textContent).toContain("Linked as @ada");
    expect(view.textContent).not.toContain("Bloom: Lily");
  });

  it("keeps any other hackathon to the plain text", () => {
    answer({ enabled: false });
    const view = render();
    expect(view.textContent).toContain("Your bloom: Lily");
    expect(view.querySelector("img")).toBeNull();
  });
});

describe("DiscordCard roles", () => {
  it("lets an accepted hacker join at once, without calling it required", () => {
    answer();
    const view = render();
    expect(view.textContent).toContain("Join the DS@GT Discord");
    expect(view.textContent).not.toContain("required");
    expect(joinLink(view)?.getAttribute("href")).toBe(
      "/api/discord/connect?hackathon=h1&then=invite",
    );
  });

  it("offers an accepted hacker the invite and their flower role with no confirmation step", () => {
    answer();
    const view = render({ bloom: true });
    expect(view.textContent).not.toContain("Confirm you're coming");
    expect(view.textContent).not.toContain("Your bloom");
    expect(view.textContent).toContain("to get your flower role.");
    expect(joinLink(view)).toBeDefined();
  });

  it("tells a judge joining is required and why", () => {
    answer({ roles: { ...NO_ROLES, judge: true }, foodGroup: undefined });
    const view = render();
    expect(view.textContent).toContain(
      "Join the Hacklytics Discord. It's required for judges: schedules and room changes are posted there.",
    );
    expect(view.textContent).toContain("to get your judge role");
    expect(joinLink(view)).toBeDefined();
  });

  it("tells a volunteer joining is required", () => {
    answer({ roles: { ...NO_ROLES, volunteer: true }, foodGroup: undefined });
    const view = render();
    expect(view.textContent).toContain(
      "It's required for volunteers: shifts and desk changes are posted there.",
    );
  });

  it("finds the edition itself when the page names none", () => {
    answer({ roles: { ...NO_ROLES, volunteer: true }, foodGroup: undefined });
    const view = render({ hackathonId: undefined });
    expect(joinLink(view)?.getAttribute("href")).toContain("hackathon=h1");
  });

  it("shows a linked judge their account and the way to update it", () => {
    answer({
      roles: { ...NO_ROLES, judge: true },
      foodGroup: undefined,
      linked: true,
      username: "ada",
    });
    const view = render();
    expect(view.textContent).toContain("Linked as @ada");
    expect(view.textContent).toContain("Update my roles");
    expect(view.textContent).toContain("Unlink");
  });

  it("keeps a linked person with no role linked, so they can unlink", () => {
    answer({
      eligible: false,
      roles: NO_ROLES,
      linked: true,
      username: "ada",
    });
    const view = render();
    expect(view.textContent).toContain("Linked as @ada");
    expect(view.textContent).toContain("Unlink");
    expect(joinLink(view)).toBeUndefined();
  });

  it("draws nothing for someone with no role, or when it has no edition", () => {
    answer({
      hackathon: undefined,
      eligible: false,
      roles: NO_ROLES,
      foodGroup: undefined,
    });
    expect(render({ hackathonId: undefined }).innerHTML).toBe("");
    answer({ eligible: false, roles: NO_ROLES, foodGroup: undefined });
    expect(render().innerHTML).toBe("");
  });
});

describe("DiscordCard copy", () => {
  it("names what each role is joining for", () => {
    expect(requiredLine(NO_ROLES)).toBeNull();
    expect(requiredLine({ judge: true, volunteer: true })).toContain(
      "judges and volunteers",
    );
  });

  it("names the roles to claim", () => {
    expect(
      linkedRolesHint({ hacker: true, judge: false, volunteer: false }),
    ).toContain("get your flower role.");
    expect(
      linkedRolesHint({ hacker: true, judge: true, volunteer: false }),
    ).toContain("flower role and judge role.");
    expect(
      linkedRolesHint({ hacker: true, judge: true, volunteer: true }),
    ).toContain("flower role, judge role and volunteer role.");
  });
});

describe("DiscordCard with nothing to show", () => {
  it("renders no box when Discord is off and there is no bloom to name", () => {
    answer({ enabled: false, foodGroup: undefined });
    const view = render();
    expect(view.innerHTML).toBe("");
  });

  it("renders no box on a Hacklytics edition whose header already shows the bloom", () => {
    answer({ enabled: false });
    const view = render({ bloom: true });
    expect(view.innerHTML).toBe("");
  });
});

describe("DiscordCard join button", () => {
  it("is the filled button by default", () => {
    answer();
    expect(joinLink(render())?.className).toContain("bg-accent");
  });

  it("is not filled when the page already has its one primary", () => {
    answer();
    const view = render({ secondary: true });
    expect(joinLink(view)?.className).not.toContain("bg-accent");
  });
});
