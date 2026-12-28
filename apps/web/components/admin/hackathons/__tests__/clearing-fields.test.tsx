// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { EditHackathonForm } from "../EditHackathonForm";
import { EventsTab } from "../EventsTab";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const sent = vi.hoisted(() => ({}) as Record<string, unknown>);
// What another admin's save would change under an open form.
const edition = vi.hoisted(() => ({ status: "draft" }));

vi.mock("next/navigation", () => ({ useRouter: () => ({}) }));
vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
  usePortalContext: () => ({ data: { role: "admin" } }),
}));
vi.mock("../points/EventCheckInControls", () => ({
  EventCheckInControls: () => null,
}));
vi.mock("@connectrpc/connect-query", async (importOriginal) => {
  const at = (iso: string) => timestampFromDate(new Date(iso));
  const dates = {
    startDate: at("2099-01-01T12:00:00Z"),
    endDate: at("2099-01-02T12:00:00Z"),
  };
  // The event's description is empty, as after somebody cleared it.
  const answers: Record<string, unknown> = {
    adminGetEvents: {
      items: [
        {
          id: "e1",
          name: "Opening",
          description: "",
          type: "ceremony",
          location: "Hall",
          startTime: dates.startDate,
          endTime: dates.endDate,
          points: 0,
          selfCheckIn: false,
          attendeeCount: 0,
        },
      ],
    },
  };
  return {
    ...(await importOriginal<Record<string, unknown>>()),
    useQuery: (method: { localName: string }) => ({
      data:
        method.localName === "getById"
          ? {
              name: "Test",
              description: "About",
              location: "Hall",
              theme: "Data",
              status: edition.status,
              ...dates,
            }
          : answers[method.localName],
      isLoading: false,
    }),
    useMutation: (method: { localName: string }) => ({
      isPending: false,
      error: null,
      reset: () => {},
      mutate: (input: unknown) => {
        sent[method.localName] = input;
      },
    }),
  };
});
vi.mock("@tanstack/react-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQueryClient: () => ({ invalidateQueries: () => undefined }),
}));

let root: ReturnType<typeof createRoot> | undefined;
const mount = (node: React.ReactNode) => {
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root?.render(node));
  return host;
};
const press = (host: HTMLElement, label: string) =>
  act(() =>
    [...host.querySelectorAll("button")]
      .find((b) => b.textContent?.trim() === label)
      ?.click(),
  );
const type = (host: HTMLElement, id: string, value: string) => {
  const box = host.querySelector<HTMLInputElement>(`#${id}`);
  if (!box) throw new Error(`no box ${id}`);
  const proto = Object.getPrototypeOf(box) as object;
  act(() => {
    Object.getOwnPropertyDescriptor(proto, "value")?.set?.call(box, value);
    box.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const form = () => (
  <EditHackathonForm hackathonId="h1" onClose={() => {}} onSaved={() => {}} />
);
afterEach(() => {
  act(() => root?.unmount());
  document.body.innerHTML = "";
  edition.status = "draft";
});

// undefined means "leave as it was" to the server, so an emptied box sends "".
describe("saving an emptied box", () => {
  it("clears an edition's description, location and theme", () => {
    const host = mount(form());
    type(host, "edit-description", "");
    type(host, "edit-location", "");
    type(host, "edit-theme", "");
    press(host, "Save changes");
    expect(sent.update).toMatchObject({
      description: "",
      location: "",
      theme: "",
    });
  });

  it("clears an event's description", () => {
    const host = mount(<EventsTab hackathonId="h1" />);
    press(host, "Edit");
    press(host, "Save changes");
    expect(sent.updateEvent).toMatchObject({ description: "" });
  });
});

describe("saving an edition", () => {
  it("refuses a removed end date instead of saying it saved", () => {
    const host = mount(form());
    delete sent.update;
    type(host, "edit-end-date", "");
    press(host, "Save changes");
    expect(sent.update).toBeUndefined();
    expect(host.textContent).toContain("Required");
  });

  it("leaves another admin's status change alone on a description edit", () => {
    const host = mount(form());
    edition.status = "closed";
    type(host, "edit-description", "New words");
    press(host, "Save changes");
    expect(sent.update).toEqual({ id: "h1", description: "New words" });
  });
});
