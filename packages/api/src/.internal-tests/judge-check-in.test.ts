/**
 * A judge cannot grade until staff have checked them in at the registration
 * desk. The gate sits on the desk's procedures, so the first suite walks the
 * whole router: a write added later is refused before check-in unless it is
 * named as an exit below. The router runs for real against the stand-in
 * database of _judging-desk.ts.
 */
import { describe, it, expect } from "vitest";
import {
  admins,
  hackathons,
  judges,
  judgingChallenges,
  judgingConfigs,
  judgingEvaluationDrafts,
  judgingJudges,
  judgingRubricItems,
} from "@query/db";
import { judgingDeskRouter } from "../routers/judging/desk";
import {
  JUDGE_NOT_CHECKED_IN,
  JUDGE_NOT_ON_ROSTER,
} from "../services/judging/principal";
import {
  HACK,
  GENERAL,
  ME,
  RATING,
  general,
  rating,
  via,
  fakeDb,
  memberCtx,
  minutesAgo,
  wrote,
} from "./_judging-desk";
import type { Answers } from "./_judging-desk";

const E_OPEN = "40e8c254-6f71-4092-9da3-1e2f3a4b5c01";

/** A member judge on the roster, checked in or not. */
const world = (checkedInAt: Date | null, over: Answers = {}): Answers => ({
  [via(hackathons)]: [{ id: HACK, name: "Hacklytics" }],
  [via(judges)]: [{ id: "roster-1", name: "Grace Hopper", checkedInAt }],
  [via(judgingJudges)]: [{ id: ME, displayName: "Grace Hopper" }],
  [via(judgingChallenges)]: [general],
  [via(judgingConfigs)]: [
    { state: "open", showAllScores: false, closedAt: null },
  ],
  [via(judgingRubricItems)]: [rating],
  ...over,
});

/** Staff judging with no roster row: an admin, and a desk row made for them. */
const staffWorld = (): Answers =>
  world(null, {
    [via(judges)]: [],
    [via(admins)]: [{ role: "admin", expiresAt: null }],
  });

const save = {
  hackathonId: HACK,
  entryId: E_OPEN,
  challengeId: GENERAL,
  ratings: { [RATING]: 4 },
  responses: {},
};

const notCheckedIn = {
  code: "FORBIDDEN",
  message: JUDGE_NOT_CHECKED_IN,
};

/** Writes that only let go of what the judge holds, so they stay open. */
const EXITS = new Set(["leaveRoom", "heartbeat", "releaseGrading"]);
/** Not a judge's write: the guest name gate, which refuses a member itself. */
const NOT_A_JUDGE_WRITE = new Set(["setGuestName"]);

describe("every desk write is refused before check-in", () => {
  // Flat by dotted path, nested routers included: `deliberation.add`.
  const procedures = judgingDeskRouter._def.procedures as unknown as Record<
    string,
    { _def: { type: string } }
  >;
  const mutations = Object.keys(procedures).filter(
    (path) => procedures[path]?._def.type === "mutation",
  );

  it("covers the grading and the shortlist writes", () => {
    expect(mutations).toEqual(
      expect.arrayContaining([
        "startGrading",
        "saveDraft",
        "submit",
        "joinRoom",
        "deliberation.add",
        "deliberation.setNote",
      ]),
    );
  });

  const call = (path: string, ctx: never) =>
    path
      .split(".")
      .reduce<unknown>(
        (caller, key) => (caller as Record<string, unknown>)[key],
        judgingDeskRouter.createCaller(ctx),
      ) as (input: unknown) => Promise<unknown>;

  for (const path of mutations.filter(
    (m) => !EXITS.has(m) && !NOT_A_JUDGE_WRITE.has(m),
  )) {
    it(`${path}`, async () => {
      const { db, events } = fakeDb(world(null));
      await expect(
        call(path, memberCtx(db))({ hackathonId: HACK }),
      ).rejects.toMatchObject(notCheckedIn);
      expect(events.some((e) => e.kind === "insert")).toBe(false);
    });
  }

  for (const path of EXITS) {
    it(`${path} stays open, so a judge can let go of what they hold`, async () => {
      const { db } = fakeDb(world(null));
      await expect(
        call(path, memberCtx(db))({ hackathonId: HACK }),
      ).rejects.not.toMatchObject({ message: JUDGE_NOT_CHECKED_IN });
    });
  }
});

describe("saving a grade", () => {
  const draft = (answers: Answers) => {
    const fake = fakeDb(answers);
    return {
      ...fake,
      run: () =>
        judgingDeskRouter
          .createCaller(memberCtx(fake.db))
          .saveDraft({ ...save, revision: 0 }),
    };
  };

  it("is refused for a member staff have not checked in, and writes nothing", async () => {
    const { run, events } = draft(world(null));
    await expect(run()).rejects.toMatchObject(notCheckedIn);
    expect(wrote(events, judgingEvaluationDrafts)).toBe(false);
  });

  it("is refused for staff with no roster row, who have nothing to check in", async () => {
    const { run, events } = draft(staffWorld());
    await expect(run()).rejects.toMatchObject({
      code: "FORBIDDEN",
      message: JUDGE_NOT_ON_ROSTER,
    });
    expect(wrote(events, judgingEvaluationDrafts)).toBe(false);
  });

  it("passes the gate once they are checked in", async () => {
    // Past the gate it meets the project lookup, which this world leaves empty.
    const { run } = draft(world(minutesAgo(5)));
    await expect(run()).rejects.not.toMatchObject({
      message: JUDGE_NOT_CHECKED_IN,
    });
  });
});

describe("the desk before check-in", () => {
  const context = (answers: Answers) =>
    judgingDeskRouter
      .createCaller(memberCtx(fakeDb(answers).db))
      .context({ hackathonId: HACK });

  it("still opens, and carries the pass id the judge shows", async () => {
    await expect(context(world(null))).resolves.toMatchObject({
      kind: "member",
      checkIn: { checkedIn: false, passId: "roster-1" },
    });
  });

  it("reports the judge checked in once staff have scanned them", async () => {
    await expect(context(world(minutesAgo(5)))).resolves.toMatchObject({
      checkIn: { checkedIn: true, passId: "roster-1" },
    });
  });

  it("has no pass for staff with no roster row", async () => {
    await expect(context(staffWorld())).resolves.toMatchObject({
      checkIn: { checkedIn: false, passId: null },
    });
  });
});
