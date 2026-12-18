import * as React from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { RegistrationControls } from "../RegistrationControls";

// Rendered to markup with the Connect hooks stubbed, as in DangerZone.test.tsx.

Object.assign(globalThis, { React });

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) => ({
    data:
      method.localName === "getById"
        ? {
            status: "closed",
            registrationDeadline: timestampFromDate(
              new Date("2026-11-06T02:00:00.000Z"),
            ),
          }
        : undefined,
    refetch: () => undefined,
  }),
  useMutation: () => ({
    isPending: false,
    mutate: () => undefined,
    reset: () => undefined,
  }),
}));

vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => undefined }),
}));

beforeEach(() => {
  // Cloud Run renders in UTC and an organizer's browser in their own zone.
  vi.stubEnv("TZ", "Pacific/Auckland");
  vi.useFakeTimers();
  vi.setSystemTime(new Date("2026-11-13T02:00:00.000Z"));
});
afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllEnvs();
});

describe("RegistrationControls deadline", () => {
  const html = () =>
    renderToStaticMarkup(
      <RegistrationControls hackathonId="h1" status="closed" />,
    );

  it("shows the deadline once, in its field", () => {
    expect(html().match(/type="datetime-local"/g)).toHaveLength(1);
    expect(html()).not.toContain("No deadline set");
  });

  it("says what a passed deadline means in muted words, without a red flag", () => {
    const markup = html();
    // 6 Nov 02:00 UTC against 13 Nov 02:00 UTC.
    expect(markup).toContain("Closed 7 days ago.");
    expect(markup).not.toContain("(passed)");
  });

  it("leaves the edition's status to the page header", () => {
    expect(html()).not.toContain(">Status<");
  });
});
