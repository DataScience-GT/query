// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { DEFAULT_SECTION, ShortlistButton } from "../ShortlistButton";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const HACKATHON = "6f1c2a9e-3b7d-4e21-9a55-0c8d7e4b2f10";
const ENTRY = "1b2c3d4e-5f60-4718-8a9b-0c1d2e3f4a5b";

const state = vi.hoisted(() => ({
  sections: [] as unknown[],
  addSection: vi.fn(),
  add: vi.fn(),
  remove: vi.fn(),
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: () => ({ data: { items: state.sections }, isPending: false }),
  useMutation: (method: { localName: string }) => ({
    isPending: false,
    mutateAsync:
      method.localName === "deliberationAddSection"
        ? state.addSection
        : method.localName === "deliberationAdd"
          ? state.add
          : state.remove,
  }),
}));
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => Promise.resolve() }),
}));

let mounted: { root: ReturnType<typeof createRoot>; el: HTMLElement }[] = [];
function render(ready: boolean, onError = vi.fn()) {
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  mounted.push({ root, el });
  act(() =>
    root.render(
      <ShortlistButton
        hackathonId={HACKATHON}
        entryId={ENTRY}
        ready={ready}
        onError={onError}
      />,
    ),
  );
  const button = el.querySelector("button") as HTMLButtonElement;
  const press = () =>
    act(async () => {
      button.click();
    });
  return { button, press, onError };
}

beforeEach(() => {
  state.sections = [];
  state.addSection.mockReset().mockResolvedValue({ id: "new-section" });
  state.add.mockReset().mockResolvedValue({ id: "row" });
  state.remove.mockReset().mockResolvedValue({ removed: true });
});
afterEach(() => {
  for (const { root, el } of mounted) {
    act(() => root.unmount());
    el.remove();
  }
  mounted = [];
});

describe("ShortlistButton", () => {
  it("waits for the submitted score, and says so", () => {
    const { button } = render(false);
    expect(button.disabled).toBe(true);
    expect(button.title).toContain("Submit your score first");
    expect(button.getAttribute("aria-pressed")).toBe("false");
  });

  it("makes a first section when the judge has none, then adds the project", async () => {
    const { button, press } = render(true);
    expect(button.disabled).toBe(false);
    await press();
    expect(state.addSection).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      title: DEFAULT_SECTION,
    });
    expect(state.add).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      sectionId: "new-section",
      entryId: ENTRY,
    });
  });

  it("adds to the judge's first section when there is one", async () => {
    state.sections = [{ id: "top-three", title: "Top three", entries: [] }];
    const { press } = render(true);
    await press();
    expect(state.addSection).not.toHaveBeenCalled();
    expect(state.add).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      sectionId: "top-three",
      entryId: ENTRY,
    });
  });

  it("shows a listed project as pressed, and a tap takes it off", async () => {
    state.sections = [
      {
        id: "top-three",
        title: "Top three",
        entries: [{ id: "row-9", entryId: ENTRY }],
      },
    ];
    // Still pressable when the score is not "ready": it is already on the list.
    const { button, press } = render(false);
    expect(button.getAttribute("aria-pressed")).toBe("true");
    expect(button.disabled).toBe(false);
    await press();
    expect(state.remove).toHaveBeenCalledWith({
      hackathonId: HACKATHON,
      rowId: "row-9",
    });
    expect(state.add).not.toHaveBeenCalled();
  });

  it("reports a change that did not save", async () => {
    state.add.mockRejectedValue(new Error("Judging is closed."));
    state.sections = [{ id: "s", title: "S", entries: [] }];
    const { press, onError } = render(true);
    await press();
    expect(onError).toHaveBeenLastCalledWith(expect.stringContaining("closed"));
  });
});
