// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { MembershipEdits } from "../MembershipTab";
import { MembershipTab } from "../MembershipTab";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({
  me: {
    member: {
      firstName: "Member",
      lastName: "Member",
      skills: [],
      interests: [],
    },
  },
  // Every write made, as [method, input].
  calls: [] as [string, Record<string, unknown>][],
  failed: false,
}));

vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => ({ invalidateQueries: () => {} }),
}));
vi.mock("next/link", () => ({ default: () => null }));
vi.mock("@/components/portal/profile/SkillsInterestsInput", () => ({
  default: () => null,
}));
vi.mock("@connectrpc/connect-query", () => ({
  createConnectQueryKey: () => [],
  useQuery: (method: { localName: string }) => ({
    data: method.localName === "me" && !state.failed ? state.me : undefined,
    isPending: false,
    isError: state.failed,
  }),
  useMutation: (method: { localName: string }) => ({
    isPending: false,
    mutate: (input: Record<string, unknown>) =>
      state.calls.push([method.localName, input]),
  }),
}));

let root: Root;
let host: HTMLDivElement;

// Stands in for the Settings page, which holds the typed text. `shown` is the
// Membership tab being the open one.
function Harness({ shown }: { shown: boolean }) {
  const [edits, setEdits] = React.useState<MembershipEdits>({});
  return shown ? <MembershipTab edits={edits} setEdits={setEdits} /> : null;
}

const field = (id: string) => host.querySelector<HTMLInputElement>(`#${id}`);
// React tracks the value it last set, so a test has to go through the native
// setter for its change to be seen.
const type = (id: string, value: string) =>
  act(() => {
    Object.getOwnPropertyDescriptor(
      HTMLInputElement.prototype,
      "value",
    )?.set?.call(field(id), value);
    field(id)?.dispatchEvent(new Event("input", { bubbles: true }));
  });
const save = () =>
  act(() =>
    [...host.querySelectorAll("button")]
      .find((button) => button.textContent === "Save changes")
      ?.click(),
  );

beforeEach(() => {
  state.calls = [];
  state.failed = false;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<Harness shown />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("MembershipTab name", () => {
  it("changes a member's first and last name", () => {
    type("member-first", " Ada ");
    type("member-last", "Lovelace");
    save();

    expect(state.calls).toHaveLength(1);
    expect(state.calls[0]?.[0]).toBe("update");
    expect(state.calls[0]?.[1]).toMatchObject({
      firstName: "Ada",
      lastName: "Lovelace",
    });
  });

  it("sends no name that was left as it was", () => {
    save();

    expect(state.calls[0]?.[1].firstName).toBeUndefined();
    expect(state.calls[0]?.[1].lastName).toBeUndefined();
  });

  it("keeps what was typed across a tab switch", () => {
    type("member-first", "Ada");
    act(() => root.render(<Harness shown={false} />));
    act(() => root.render(<Harness shown />));

    expect(field("member-first")?.value).toBe("Ada");
  });

  it("shows no blank form when the member could not be read", () => {
    state.failed = true;
    act(() => root.render(<Harness shown />));

    expect(host.textContent).toContain("Couldn't load your membership");
    expect(field("member-first")).toBeNull();
  });

  it("refuses an emptied name", () => {
    type("member-first", " ");
    save();

    expect(state.calls).toEqual([]);
    expect(host.textContent).toContain("First and last name are required.");
  });
});
