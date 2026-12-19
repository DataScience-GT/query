import { describe, expect, it } from "vitest";

import { ACTION_STATUS, rowActions } from "../attendee-actions";

const ids = (status: string, emailed = false, checkInOpen = false) => {
  const { primary, more } = rowActions(status, emailed, checkInOpen);
  return { primary: primary?.id ?? null, more: more.map((a) => a.id) };
};

describe("rowActions", () => {
  it("gives every application at most one next step, picked by status", () => {
    expect(ids("pending").primary).toBe("accept");
    expect(ids("waitlisted").primary).toBe("accept");
    expect(ids("rejected").primary).toBe("reconsider");
    expect(ids("approved", false).primary).toBe("email");
    expect(ids("approved", true, true).primary).toBe("check-in");
    expect(ids("checked_in").primary).toBeNull();
  });

  it("never offers the move to the status it is already in", () => {
    expect(ids("pending").more).not.toContain("reconsider");
    expect(ids("waitlisted").more).not.toContain("waitlist");
    expect(ids("rejected").more).not.toContain("decline");
    expect(ids("approved", true).more).not.toContain("accept-quiet");
    expect(ids("checked_in").more).not.toContain("check-in");
  });

  it("makes check-in the button only once emailed and the edition is live", () => {
    expect(ids("approved", false, true).primary).toBe("email");
    expect(ids("approved", false, true).more).toContain("check-in");
    expect(ids("approved", true, true).primary).toBe("check-in");
    expect(ids("approved", true, true).more).not.toContain("check-in");
  });

  it("keeps check-in in the menu while the edition is not live", () => {
    const { primary, more } = ids("approved", true, false);
    expect(primary).toBeNull();
    expect(more).toContain("check-in");
  });

  it("lets a mistaken check-in be undone", () => {
    expect(ids("checked_in").more).toContain("undo-check-in");
    expect(ACTION_STATUS["undo-check-in"]).toBe("approved");
  });

  it("does not repeat an action in one row", () => {
    for (const status of [
      "pending",
      "waitlisted",
      "approved",
      "rejected",
      "checked_in",
    ]) {
      for (const emailed of [false, true]) {
        for (const open of [false, true]) {
          const { primary, more } = ids(status, emailed, open);
          const all = [...(primary ? [primary] : []), ...more];
          expect(new Set(all).size).toBe(all.length);
        }
      }
    }
  });

  it("offers nothing for a status it does not know", () => {
    expect(ids("mystery")).toEqual({ primary: null, more: [] });
  });

  it("maps status-only actions to the statuses the server accepts", () => {
    expect(ACTION_STATUS).toEqual({
      "accept-quiet": "approved",
      "check-in": "checked_in",
      "undo-check-in": "approved",
      reconsider: "pending",
      revoke: "pending",
      waitlist: "waitlisted",
      decline: "rejected",
    });
  });
});
