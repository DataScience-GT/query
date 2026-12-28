// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";

import { RegistrationControls } from "../RegistrationControls";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const keys = vi.hoisted(() => [] as unknown[]);

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) => ({
    data: method.localName === "getById" ? { status: "open" } : undefined,
    refetch: () => {},
  }),
  useMutation: (_method: unknown, options?: { onSuccess?: () => void }) => ({
    isPending: false,
    isError: false,
    reset: () => {},
    mutate: () => options?.onSuccess?.(),
  }),
}));
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({
    invalidateQueries: (filters: { queryKey: unknown }) => {
      keys.push(filters.queryKey);
    },
  }),
}));

it("refreshes the edition under every key, so the slug-read header moves too", () => {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() =>
    root.render(<RegistrationControls hackathonId="h1" status="open" />),
  );
  const press = (label: string) =>
    act(() =>
      [...host.querySelectorAll("button")]
        .find((b) => b.textContent?.trim() === label)
        ?.click(),
    );
  press("Close registration");
  press("Yes, close");
  expect(JSON.stringify(keys)).toContain("GetById");
  expect(JSON.stringify(keys)).not.toContain('"h1"');
  act(() => root.unmount());
});
