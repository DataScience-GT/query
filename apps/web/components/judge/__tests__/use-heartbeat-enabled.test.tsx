// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { useHeartbeat } from "../use-heartbeat";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({
  method: undefined as { localName: string } | undefined,
  input: undefined as unknown,
  options: undefined as { enabled?: boolean } | undefined,
  refetch: vi.fn(),
}));

vi.mock("@connectrpc/connect-query", () => ({
  useQuery: (
    method: { localName: string },
    input: unknown,
    options: { enabled?: boolean },
  ) => {
    state.method = method;
    state.input = input;
    state.options = options;
    return { refetch: state.refetch };
  },
}));

function Beat({ enabled }: { enabled?: boolean }) {
  useHeartbeat("hackathon-1", enabled);
  return null;
}

let mounted: { root: ReturnType<typeof createRoot>; el: HTMLElement }[] = [];
function render(enabled?: boolean) {
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  mounted.push({ root, el });
  act(() => root.render(<Beat enabled={enabled} />));
  return root;
}

beforeEach(() => {
  state.method = undefined;
  state.input = undefined;
  state.options = undefined;
  state.refetch.mockReset();
});
afterEach(() => {
  for (const { root, el } of mounted) {
    act(() => root.unmount());
    el.remove();
  }
  mounted = [];
});

describe("useHeartbeat for a judge who is not checked in", () => {
  it("does not poll and does not beat when the window comes back", () => {
    render(false);
    expect(state.options?.enabled).toBe(false);
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    expect(state.refetch).not.toHaveBeenCalled();
  });

  it("polls and beats on return once they are", () => {
    render(true);
    expect(state.method?.localName).toBe("heartbeat");
    expect(state.input).toEqual({ hackathonId: "hackathon-1" });
    expect(state.options?.enabled).toBe(true);
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    expect(state.refetch).toHaveBeenCalledTimes(1);
  });

  it("is on by default, and stops listening when it unmounts", () => {
    const root = render();
    expect(state.options?.enabled).toBe(true);
    act(() => root.unmount());
    mounted = [];
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    expect(state.refetch).not.toHaveBeenCalled();
  });

  it("starts beating when a check-in turns it on", () => {
    const root = render(false);
    act(() => root.render(<Beat enabled />));
    act(() => {
      window.dispatchEvent(new Event("focus"));
    });
    expect(state.refetch).toHaveBeenCalledTimes(1);
  });
});
