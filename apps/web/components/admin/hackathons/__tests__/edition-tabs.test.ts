import { describe, expect, it } from "vitest";

import { resolveView, TABS, VIEWS } from "../edition-tabs";

describe("resolveView", () => {
  it("opens Applications with no hash, a stray hash or the old name", () => {
    for (const hash of [
      "",
      "#",
      "nonsense",
      "attendees",
      "#attendees",
      "constructor",
    ]) {
      expect(resolveView(hash)).toEqual({ tab: "applications", view: null });
    }
  });

  it("keeps every hash the ten-tab page used", () => {
    const old: Record<string, string> = {
      events: "schedule",
      scanner: "check-in",
      "staff-check-in": "check-in",
      attendees: "applications",
      analytics: "stats",
      judges: "people",
      volunteers: "people",
      points: "points",
      store: "points",
      announcements: "announcements",
    };
    for (const [hash, tab] of Object.entries(old)) {
      expect(resolveView(hash).tab).toBe(tab);
    }
  });

  it("lands an old scan or staff link on the same view inside Check-in", () => {
    expect(resolveView("scanner")).toEqual({
      tab: "check-in",
      view: "scanner",
    });
    expect(resolveView("staff-check-in")).toEqual({
      tab: "check-in",
      view: "staff-check-in",
    });
    expect(resolveView("store")).toEqual({ tab: "points", view: "store" });
    expect(resolveView("volunteers")).toEqual({
      tab: "people",
      view: "volunteers",
    });
  });

  it("gives a tab with several views its first one", () => {
    expect(resolveView("check-in").view).toBe("scanner");
    expect(resolveView("people").view).toBe("judges");
    expect(resolveView("points").view).toBe("points");
  });

  it("answers the new tab names", () => {
    for (const tab of TABS) {
      expect(resolveView(tab.id).tab).toBe(tab.id);
    }
  });

  it("resolves every view's own hash to the tab that lists it", () => {
    for (const [tab, views] of Object.entries(VIEWS)) {
      for (const view of views) {
        expect(resolveView(view.hash)).toEqual({ tab, view: view.hash });
      }
    }
  });
});
