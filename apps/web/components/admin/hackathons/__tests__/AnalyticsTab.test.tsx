import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { AnalyticsTab } from "../AnalyticsTab";

Object.assign(globalThis, { React });

const state = vi.hoisted(() => ({
  live: [] as unknown[],
  livePending: false,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) => {
    switch (method.localName) {
      case "analytics":
        return {
          data: {
            totalRegistrations: 9,
            statusBreakdown: {
              pending: 4,
              approved: 2,
              rejected: 1,
              waitlisted: 1,
              checkedIn: 1,
            },
            shirtSizes: {},
            dietaryRestrictions: {},
          },
          isLoading: false,
        };
      case "getById":
        return { data: { name: "Hacklytics Local" } };
      case "hackathonLive":
        return { data: { items: state.live }, isPending: state.livePending };
      default:
        return { data: undefined };
    }
  },
}));

const edition = (over: Record<string, unknown> = {}) => ({
  edition: "Hacklytics Local",
  phase: "in_progress",
  judgingActive: false,
  projects: 12,
  checkinsToday: 34,
  judgingProjects: 10,
  votes: 0,
  ...over,
});

beforeEach(() => {
  state.live = [];
  state.livePending = false;
});

const html = () => renderToStaticMarkup(<AnalyticsTab hackathonId="h1" />);

describe("AnalyticsTab", () => {
  it("counts registrations in the words of the row badge", () => {
    const markup = html();
    for (const word of [
      "Under review",
      "Accepted",
      "Not accepted",
      "Waitlisted",
      "Checked in",
    ]) {
      expect(markup).toContain(word);
    }
    // The old vocabulary is gone.
    expect(markup).not.toContain("Pending");
    expect(markup).not.toContain("Rejected");
  });

  it("carries the live numbers the club analytics page used to show for every edition", () => {
    state.live = [edition()];
    const markup = html();
    expect(markup).toContain("Badge scans today");
    expect(markup).toContain("Projects submitted");
    expect(markup).toContain("Projects to judge");
    expect(markup).toContain("Judge scores");
    expect(markup).toContain(">34<");
    expect(markup).toContain(">12<");
  });

  it("uses only this edition's live row", () => {
    state.live = [
      edition({ edition: "Some Other Edition", checkinsToday: 999 }),
      edition(),
    ];
    const markup = html();
    expect(markup).toContain(">34<");
    expect(markup).not.toContain(">999<");
  });

  it("says when judging is on and nothing has been scored", () => {
    state.live = [edition({ judgingActive: true })];
    expect(html()).toContain("Judging is on and no scores have landed.");
    state.live = [edition({ judgingActive: true, votes: 3 })];
    expect(html()).not.toContain("no scores have landed");
  });

  it("explains an edition with no live block instead of drawing zeroes", () => {
    state.live = [];
    expect(html()).toContain("Live counts show while registration is open");
  });
});
