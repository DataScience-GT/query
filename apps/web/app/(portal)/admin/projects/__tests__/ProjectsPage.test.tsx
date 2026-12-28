// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";

import ProjectsPage from "../ProjectsPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

// What the next withdrawal is refused with, and what each one sent.
const server = vi.hoisted(() => ({
  code: 0,
  sent: [] as unknown[],
}));

vi.mock("next-auth/react", () => ({
  useSession: () => ({ status: "authenticated", data: {} }),
}));
vi.mock("next/navigation", () => ({ useRouter: () => ({}) }));
vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) => ({
    data:
      method.localName === "listAll"
        ? { items: [{ id: "h1", name: "Test" }] }
        : {
            items: [
              { id: "p1", name: "Bloom", status: "submitted", tracks: [] },
            ],
          },
    isLoading: false,
  }),
  useMutation: (
    _method: unknown,
    options?: { onError?: (error: ConnectError, input: unknown) => void },
  ) => ({
    isPending: false,
    mutate: (input: unknown) => {
      server.sent.push(input);
      options?.onError?.(new ConnectError("refused", server.code), input);
    },
  }),
}));
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => undefined }),
}));

describe("withdrawing a project", () => {
  it("forces only after the server refused it as in judging", () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    act(() => root.render(<ProjectsPage />));
    const press = (label: string) =>
      act(() =>
        [...host.querySelectorAll("button")]
          .find((b) => b.textContent === label)
          ?.click(),
      );

    server.code = Code.Unavailable;
    press("Withdraw");
    server.code = Code.AlreadyExists;
    press("Withdraw");
    press("Withdraw anyway");

    expect(server.sent).toEqual([
      { projectId: "p1", force: false },
      { projectId: "p1", force: false },
      { projectId: "p1", force: true },
    ]);
    act(() => root.unmount());
    host.remove();
  });
});
