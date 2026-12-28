// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";

import StaffPage from "../StaffPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const sent = vi.hoisted(() => [] as unknown[]);

vi.mock("next-auth/react", () => ({
  useSession: () => ({ data: { user: { id: "me" } } }),
}));
vi.mock("@/lib/use-portal-context", () => ({
  usePortalContext: () => ({
    data: { role: "super_admin" },
    isLoading: false,
  }),
}));
vi.mock("@connectrpc/connect-query", async (importOriginal) => {
  const expired = timestampFromDate(new Date("2020-01-01T00:00:00Z"));
  return {
    ...(await importOriginal<Record<string, unknown>>()),
    useQuery: (method: { localName: string }) => ({
      data:
        method.localName === "list"
          ? {
              items: [
                {
                  id: "a1",
                  userId: "u1",
                  role: "volunteer",
                  isActive: false,
                  expiresAt: expired,
                },
              ],
            }
          : undefined,
      isLoading: false,
      isPending: false,
    }),
    useMutation: () => ({
      isPending: false,
      mutate: (input: unknown) => sent.push(input),
    }),
  };
});
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => undefined }),
}));

it("ends an expired term when the role is reactivated", async () => {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() => root.render(<StaffPage />));
  await act(async () =>
    [...host.querySelectorAll("button")]
      .find((b) => b.textContent?.trim() === "Reactivate")
      ?.click(),
  );
  expect(sent).toEqual([
    { adminId: "a1", isActive: true, clearExpiresAt: true },
  ]);
  act(() => root.unmount());
});
