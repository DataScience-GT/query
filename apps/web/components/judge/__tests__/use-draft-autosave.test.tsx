// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { Code, ConnectError } from "@connectrpc/connect";

import { useDraftAutosave } from "../use-draft-autosave";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

type Props = Parameters<typeof useDraftAutosave>[0];

function Harness(props: Props) {
  useDraftAutosave(props);
  return null;
}

let root: Root;

function render(props: Props) {
  act(() => root.render(React.createElement(Harness, props)));
}

const saved = () => ({ revision: 1, savedAt: new Date() });

beforeEach(() => {
  vi.useFakeTimers();
  root = createRoot(document.createElement("div"));
});

afterEach(() => {
  act(() => root.unmount());
  vi.useRealTimers();
});

describe("useDraftAutosave onSaved", () => {
  it("fires once after a save reaches the server, not on opening", async () => {
    const save = vi.fn(async () => saved());
    const onSaved = vi.fn();
    const base = {
      enabled: true,
      revision: 0,
      save,
      serverKey: "a",
      storageKey: null,
      onSaved,
    };

    render({ ...base, answersKey: "a" });
    await act(async () => void vi.advanceTimersByTime(300));
    expect(save).not.toHaveBeenCalled();
    expect(onSaved).not.toHaveBeenCalled();

    render({ ...base, answersKey: "b" });
    await act(async () => void vi.advanceTimersByTime(300));
    expect(save).toHaveBeenCalledTimes(1);
    expect(onSaved).toHaveBeenCalledTimes(1);

    // Nothing new to save: the sweep must not call it again.
    await act(async () => void vi.advanceTimersByTime(3_000));
    expect(onSaved).toHaveBeenCalledTimes(1);
  });

  it("calls the newest handler when it changes while a save is in flight", async () => {
    let finish: (value: ReturnType<typeof saved>) => void = () => {};
    const save = vi.fn(
      () => new Promise<ReturnType<typeof saved>>((r) => (finish = r)),
    );
    const first = vi.fn();
    const second = vi.fn();
    const base = {
      answersKey: "b",
      enabled: true,
      revision: 0,
      save,
      serverKey: "a",
      storageKey: null,
    };

    render({ ...base, onSaved: first });
    await act(async () => void vi.advanceTimersByTime(300));
    expect(save).toHaveBeenCalledTimes(1);

    render({ ...base, onSaved: second });
    await act(async () => finish(saved()));
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledTimes(1);
  });

  it("stays quiet when the save fails", async () => {
    const save = vi.fn(async () => {
      throw new Error("offline");
    });
    const onSaved = vi.fn();

    render({
      answersKey: "b",
      enabled: true,
      revision: 0,
      save,
      serverKey: "a",
      storageKey: null,
      onSaved,
    });
    await act(async () => void vi.advanceTimersByTime(300));
    expect(save).toHaveBeenCalledTimes(1);
    expect(onSaved).not.toHaveBeenCalled();
  });
});

describe("useDraftAutosave after a failed save", () => {
  const base = {
    answersKey: "b",
    enabled: true,
    revision: 0,
    serverKey: "a",
    storageKey: null,
  };

  it("stops on a refusal that another try cannot change", async () => {
    const save = vi.fn(async () => {
      throw new ConnectError(
        "Your answers changed in another window.",
        Code.AlreadyExists,
      );
    });

    render({ ...base, save });
    await act(async () => void (await vi.advanceTimersByTimeAsync(60_000)));
    expect(save).toHaveBeenCalledTimes(1);
  });

  it("tries again when the connection drops", async () => {
    const save = vi.fn(async () => {
      throw new ConnectError("The connection dropped.", Code.Unavailable);
    });

    render({ ...base, save });
    await act(async () => void (await vi.advanceTimersByTimeAsync(5_000)));
    expect(save.mock.calls.length).toBeGreaterThan(1);
  });
});

/** Renders the hook and hands out its finish. */
function renderForFinish(props: Props) {
  let finish: ReturnType<typeof useDraftAutosave>["finish"] | undefined;
  const take = (value: NonNullable<typeof finish>) => (finish = value);
  function Sheet({ onReady }: { onReady: typeof take }) {
    const autosave = useDraftAutosave(props);
    React.useEffect(() => void onReady(autosave.finish));
    return null;
  }
  act(() => root.render(React.createElement(Sheet, { onReady: take })));
  return async (graceMs: number) => finish?.(graceMs);
}

describe("useDraftAutosave after a lost reply", () => {
  const lost = () => new ConnectError("dropped", Code.Unavailable);
  const stale = () => new ConnectError("another window", Code.AlreadyExists);
  const base = { enabled: true, revision: 0, serverKey: "a", storageKey: null };

  it("adopts the draft it sent and carries on", async () => {
    const save = vi
      .fn(async (_revision: number) => saved())
      .mockRejectedValueOnce(lost())
      .mockRejectedValueOnce(stale());
    const match = vi.fn(async () => ({
      key: "b",
      revision: 1,
      savedAt: new Date(),
    }));

    render({ ...base, answersKey: "b", save, match });
    await act(async () => void (await vi.advanceTimersByTimeAsync(5_000)));
    expect(match).toHaveBeenCalledWith(["b"], expect.any(AbortSignal));

    render({ ...base, answersKey: "c", save, match });
    await act(async () => void (await vi.advanceTimersByTimeAsync(1_000)));
    expect(save).toHaveBeenLastCalledWith(1, expect.any(AbortSignal));
  });

  it("stops when the server holds another window's answers", async () => {
    const save = vi
      .fn(async (_revision: number) => saved())
      .mockRejectedValueOnce(lost())
      .mockRejectedValue(stale());
    const match = vi.fn(async () => null);

    render({ ...base, answersKey: "b", save, match });
    await act(async () => void (await vi.advanceTimersByTimeAsync(60_000)));
    expect(save).toHaveBeenCalledTimes(2);
  });

  it("retries the last save when time is up, then holds", async () => {
    const save = vi
      .fn(async (_revision: number) => saved())
      .mockRejectedValueOnce(lost());
    const finish = renderForFinish({
      ...base,
      enabled: false,
      answersKey: "b",
      save,
    });

    await act(async () => {
      void finish(13_000);
      await vi.advanceTimersByTimeAsync(20_000);
    });
    expect(save).toHaveBeenCalledTimes(2);
  });

  it("gives up on a last save that hangs and sends again", async () => {
    const save = vi
      .fn(async (_revision: number, _signal: AbortSignal) => saved())
      .mockImplementationOnce(
        (_revision, signal) =>
          new Promise((_resolve, reject) => {
            signal.addEventListener("abort", () =>
              reject(new ConnectError("given up", Code.Canceled)),
            );
          }),
      );
    const finish = renderForFinish({ ...base, answersKey: "b", save });
    await act(async () => void (await vi.advanceTimersByTimeAsync(300)));

    await act(async () => {
      void finish(13_000);
      await vi.advanceTimersByTimeAsync(10_000);
    });
    expect(save).toHaveBeenCalledTimes(2);
  });
});
