// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createConnectQueryKey } from "@connectrpc/connect-query";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";

import { MemberService } from "@query/contract/gen/query/v1/member_pb";

import AdminMembersPage from "../page";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const invalidate = vi.hoisted(() => vi.fn());

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("../../PersonPicker", () => ({
  personName: () => "Ada",
  PersonPicker: ({ onSelect }: { onSelect: (p: unknown) => void }) => (
    <button
      type="button"
      onClick={() => onSelect({ userId: "u1", email: "ada@example.com" })}
    >
      Pick
    </button>
  ),
}));
vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: () => ({ data: { items: [] }, isPending: false }),
  useMutation: (
    _method: unknown,
    options: { onSuccess: (result: unknown) => void },
  ) => ({
    isPending: false,
    mutate: () => options.onSuccess({ isActive: true }),
  }),
}));
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: invalidate }),
}));

describe("granting a membership", () => {
  it("drops the cached search, which still shows the old end date", () => {
    const host = document.createElement("div");
    document.body.append(host);
    const root = createRoot(host);
    act(() => root.render(<AdminMembersPage />));
    const press = (label: string) =>
      act(() =>
        [...host.querySelectorAll("button")]
          .find((b) => b.textContent === label)
          ?.click(),
      );

    press("Pick");
    const note = host.querySelector("#grant-note") as HTMLInputElement;
    act(() => {
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )?.set?.call(note, "Paid at the table");
      note.dispatchEvent(new Event("input", { bubbles: true }));
    });
    press("Add 12 months");

    expect(invalidate).toHaveBeenCalledWith({
      queryKey: createConnectQueryKey({
        schema: MemberService.method.adminSearch,
        cardinality: undefined,
      }),
    });
    act(() => root.unmount());
    host.remove();
  });
});
