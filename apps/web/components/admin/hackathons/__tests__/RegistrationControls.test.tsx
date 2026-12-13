import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { RegistrationControls } from "../RegistrationControls";

// Rendered to markup with the Connect hooks stubbed, as in DangerZone.test.tsx:
// this is what the server sends, and the browser has to print the same text.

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
  // Cloud Run renders in UTC and an organiser's browser in their own zone.
  vi.stubEnv("TZ", "Pacific/Auckland");
});
afterEach(() => {
  vi.unstubAllEnvs();
});

describe("RegistrationControls deadline", () => {
  it("prints the deadline on the venue's clock, whatever zone renders it", () => {
    const html = renderToStaticMarkup(
      <RegistrationControls hackathonId="h1" status="closed" />,
    );
    // 02:00 UTC on 6 Nov is 9 PM on 5 Nov in Atlanta.
    expect(html).toContain("11/5/2026, 9:00:00 PM");
  });
});
