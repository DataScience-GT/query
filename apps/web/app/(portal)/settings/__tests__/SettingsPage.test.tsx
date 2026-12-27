// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import SettingsPage from "../SettingsPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({
  me: { name: "Ada", bio: "Old bio" } as Record<string, string>,
}));

vi.mock("next-auth/react", () => ({
  useSession: () => ({
    data: { user: { email: "ada@example.com" } },
    status: "authenticated",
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
  useMutation: () => ({ mutateAsync: () => Promise.resolve(), error: null }),
}));
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => Promise.resolve() }),
}));

let root: Root;
let host: HTMLDivElement;

const render = () => act(() => root.render(<SettingsPage />));
const name = () => host.querySelector<HTMLInputElement>("#display-name")!;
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
    await act(async () =>
      [...host.querySelectorAll("button")]
        .find((b) => b.textContent === "Save changes")
        ?.click(),
    );

    expect(name().value).toBe("Ada Lovelace");
  });
});
