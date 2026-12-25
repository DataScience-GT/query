import { describe, expect, it } from "vitest";

import {
  defaultTab,
  editionChip,
  isEventLive,
  visibleTabs,
} from "../edition-view";

const NOW = new Date("2026-12-18T17:00:00Z");
const ids = (tabs: { id: string }[]) => tabs.map((t) => t.id);

describe("visibleTabs", () => {
  it("keeps projects, judging, points and results out of the strip until the event runs", () => {
    expect(ids(visibleTabs({ eventLive: false, isRegistered: true }))).toEqual([
      "INFO",
      "SCHEDULE",
      "TEAMS",
    ]);
  });

  it("shows everything to a registered hacker once the event is live", () => {
    expect(ids(visibleTabs({ eventLive: true, isRegistered: true }))).toEqual([
      "INFO",
      "SCHEDULE",
      "PROJECTS",
      "TEAMS",
      "JUDGING",
      "POINTS",
      "RESULTS",
    ]);
  });

  it("names the pass on the schedule tab only for someone who has one", () => {
    const label = (hasPass: boolean) =>
      visibleTabs({ eventLive: false, isRegistered: true, hasPass }).find(
        (t) => t.id === "SCHEDULE",
      )?.label;
    expect(label(false)).toBe("Schedule");
    expect(label(true)).toBe("Schedule & pass");
  });

  it("hides Teams and Points from a visitor who never registered", () => {
    expect(ids(visibleTabs({ eventLive: true, isRegistered: false }))).toEqual([
      "INFO",
      "SCHEDULE",
      "PROJECTS",
      "JUDGING",
      "RESULTS",
    ]);
    expect(ids(visibleTabs({ eventLive: false, isRegistered: false }))).toEqual(
      ["INFO", "SCHEDULE"],
    );
  });
});

describe("isEventLive", () => {
  const edition = { status: "closed", startDate: "2027-02-26T14:00:00Z" };

  it("goes by the start date while the status lags behind", () => {
    expect(isEventLive(edition, NOW)).toBe(false);
    expect(isEventLive(edition, new Date("2027-02-26T12:00:00Z"))).toBe(true);
  });

  it("goes by the status when the organizers moved it early", () => {
    expect(isEventLive({ ...edition, status: "in_progress" }, NOW)).toBe(true);
  });

  it("is never live once cancelled", () => {
    expect(
      isEventLive(
        { ...edition, status: "cancelled" },
        new Date("2027-03-01T12:00:00Z"),
      ),
    ).toBe(false);
  });
});

describe("defaultTab", () => {
  it("opens an accepted hacker on the pass during the event", () => {
    expect(defaultTab({ admitted: true, onEditionDays: true })).toBe(
      "SCHEDULE",
    );
  });

  it("opens everyone else on the overview", () => {
    expect(defaultTab({ admitted: true, onEditionDays: false })).toBe("INFO");
    expect(defaultTab({ admitted: false, onEditionDays: true })).toBe("INFO");
    expect(defaultTab({ admitted: false, onEditionDays: false })).toBe("INFO");
  });
});

describe("editionChip", () => {
  const live = { status: "in_progress", registrationDeadline: null };

  it("tells a visitor registration is closed instead of that the event is live", () => {
    expect(editionChip(live, false, NOW)).toEqual({
      label: "Registration closed",
      tone: "warning",
    });
    expect(editionChip({ status: "closed" }, false, NOW).label).toBe(
      "Registration closed",
    );
  });

  it("does the same once an open edition's deadline has passed", () => {
    expect(
      editionChip(
        { status: "open", registrationDeadline: "2026-12-01T05:00:00Z" },
        false,
        NOW,
      ).label,
    ).toBe("Registration closed");
  });

  it("keeps Registration open while a visitor can still apply", () => {
    expect(
      editionChip(
        { status: "open", registrationDeadline: "2027-01-01T05:00:00Z" },
        false,
        NOW,
      ).label,
    ).toBe("Registration open");
  });

  it("calls a running event Happening now, in neutral, for someone registered", () => {
    expect(editionChip(live, true, NOW)).toEqual({
      label: "Happening now",
      tone: "neutral",
    });
  });

  it("leaves the other lifecycle labels alone", () => {
    expect(editionChip({ status: "completed" }, false, NOW).label).toBe(
      "Completed",
    );
    expect(editionChip({ status: "announced" }, false, NOW).label).toBe(
      "Opens soon",
    );
    expect(editionChip({ status: "cancelled" }, true, NOW).tone).toBe("danger");
  });
});
