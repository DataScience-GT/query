import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import { EventCheckInControls } from "../points/EventCheckInControls";

Object.assign(globalThis, { React });

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useMutation: () => ({
    isPending: false,
    mutate: () => undefined,
    error: null,
  }),
}));

const event = (over: Record<string, unknown> = {}) =>
  ({
    id: "e1",
    name: "Opening",
    selfCheckIn: true,
    checkInCode: "ABC123",
    ...over,
  }) as never;

const html = (over: Record<string, unknown> = {}) =>
  renderToStaticMarkup(
    <EventCheckInControls
      hackathonId="h1"
      event={event(over)}
      readOnly={false}
      onChanged={() => undefined}
    />,
  );

describe("EventCheckInControls", () => {
  it("never prints the code behind the QR", () => {
    const markup = html();
    expect(markup).not.toContain("ABC123");
    expect(markup).not.toContain("A B C 1 2 3");
    expect(markup).toContain("Show QR at the door");
    expect(markup).toContain("Replace QR");
    expect(markup).toContain("Remove QR");
  });

  it("offers to make the QR when there is none, and warns if self check-in is on without one", () => {
    const markup = html({ checkInCode: "" });
    expect(markup).toContain("Make a check-in QR");
    expect(markup).toContain("no QR yet");
    expect(markup).not.toContain("Show QR at the door");
  });

  it("says the QR is refused while self check-in is off", () => {
    expect(html({ selfCheckIn: false })).toContain(
      "The QR is refused until self check-in is on.",
    );
  });
});
