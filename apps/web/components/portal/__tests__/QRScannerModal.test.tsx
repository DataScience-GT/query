// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { QRScannerModal } from "../QRScannerModal";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

// The camera is not available here: the stand-in scanner fails on a press.
const camera = vi.hoisted(() => ({ kind: "" }));

vi.mock("next/dynamic", () => ({
  default:
    () =>
    ({ onError }: { onError: (error: { kind: string }) => void }) => (
      <button
        type="button"
        data-testid="fail"
        onClick={() => onError({ kind: camera.kind })}
      >
        fail
      </button>
    ),
}));
vi.mock("@query/ui/Modal", () => ({
  Modal: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));

let root: Root;
let host: HTMLDivElement;

const fail = (kind: string, phoneCamera = false) => {
  camera.kind = kind;
  act(() =>
    root.render(
      <QRScannerModal
        onClose={() => {}}
        onScan={() => {}}
        phoneCamera={phoneCamera}
      />,
    ),
  );
  act(() =>
    host.querySelector<HTMLButtonElement>('[data-testid="fail"]')?.click(),
  );
};

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("QRScannerModal camera failure", () => {
  it("says the camera is blocked", () => {
    fail("permission-denied");

    expect(host.textContent).toContain(
      "Camera blocked. Allow it in browser settings.",
    );
    expect(host.textContent).not.toContain("phone's camera app");
  });

  it("points a member at the phone's camera app", () => {
    fail("permission-denied", true);

    expect(host.textContent).toContain("or use your phone's camera app.");
  });

  it("stays quiet about an error that leaves the camera running", () => {
    fail("overconstrained");

    expect(host.textContent).not.toContain("Camera");
  });
});
