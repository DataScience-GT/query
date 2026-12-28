// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import SettingsPage from "../SettingsPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({
  me: undefined as Record<string, string> | undefined,
  save: () => Promise.resolve(),
  // How often the session was asked for again.
  refreshed: 0,
}));

vi.mock("next-auth/react", () => ({
  useSession: () => ({
    data: { user: { email: "ada@example.com" } },
    status: "authenticated",
    update: () => {
      state.refreshed += 1;
      return Promise.resolve();
    },
  }),
  signOut: () => {},
}));
vi.mock("next-themes", () => ({ useTheme: () => ({ setTheme: () => {} }) }));
vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(),
}));
vi.mock("next/image", () => ({ default: () => null }));
vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));
vi.mock("@/components/portal/page/ClubWave", () => ({ ClubWave: () => null }));
vi.mock("@/components/portal/ResumeSection", () => ({
  ResumeSection: () => null,
}));
vi.mock("@/components/portal/MembershipTab", () => ({
  MembershipTab: () => null,
}));
vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: () => ({
    data: state.me,
    refetch: () => Promise.resolve({ isError: false }),
  }),
  useMutation: () => ({ mutateAsync: () => state.save(), error: null }),
}));
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => Promise.resolve() }),
}));

let root: Root;
let host: HTMLDivElement;

const render = () => act(() => root.render(<SettingsPage />));
const name = () =>
  host.querySelector("#display-name") as HTMLInputElement;
const saveButton = () =>
  [...host.querySelectorAll("button")].find(
    (b) => b.textContent === "Save changes",
  ) as HTMLButtonElement;
const type = (value: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )?.set?.call(name(), value);
    name().dispatchEvent(new Event("input", { bubbles: true }));
  });

beforeEach(() => {
  state.me = { name: "Ada", bio: "Old bio" };
  state.save = () => Promise.resolve();
  state.refreshed = 0;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  render();
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("SettingsPage profile form", () => {
  it("keeps unsaved typing when the user is read again, as after a new photo", () => {
    type("Ada Lovelace");
    state.me = { ...state.me, image: "new.webp", bio: "Read again" };
    render();

    expect(name().value).toBe("Ada Lovelace");
    expect(host.querySelector<HTMLTextAreaElement>("#bio")?.value).toBe(
      "Read again",
    );
  });

  it("shows what the server kept after a save", async () => {
    type("  Ada Lovelace  ");
    state.me = { ...state.me, name: "Ada Lovelace" };
    await act(async () => saveButton().click());

    expect(name().value).toBe("Ada Lovelace");
  });

  it("cannot save before the profile is read, which would wipe it", () => {
    state.me = undefined;
    render();

    expect(saveButton().disabled).toBe(true);
  });

  it("refreshes the session, which the top bar draws the name from", async () => {
    type("Ada Lovelace");
    await act(async () => saveButton().click());

    expect(state.refreshed).toBe(1);
  });

  it("refuses an empty display name", async () => {
    type("  ");
    await act(async () => saveButton().click());

    expect(host.textContent).toContain("Enter a display name.");
    expect(state.refreshed).toBe(0);
  });

  it("keeps text typed while a save is in flight", async () => {
    let finish = () => {};
    state.save = () => new Promise<void>((resolve) => (finish = resolve));
    type("Ada L");
    act(() => saveButton().click());
    type("Ada Lovelace");
    await act(async () => finish());

    expect(name().value).toBe("Ada Lovelace");
  });
});
