import type * as DrizzleOps from "drizzle-orm";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import type * as DbModule from "@query/db";

// A decision's mail is best-effort and not what is under test; keep it off the
// network.
vi.mock("@query/auth/email", () => ({
  sendVolunteerApprovedEmail: vi.fn(),
  sendVolunteerDeclinedEmail: vi.fn(),
  sendJudgeApprovedEmail: vi.fn(),
  sendJudgeAddedEmail: vi.fn(),
}));

/**
 * Real-Postgres test for checking judges and volunteers in at the registration
 * desk: a pass scan and a manual check-in, once only; what a judge cannot do at
 * the desk before it; what a volunteer cannot do at the scanner before it; and
 * that a hacker's pass still scans as before.
 * Needs TEST_DATABASE_URL (disposable; never Neon or production).
 */
const URL = process.env.TEST_DATABASE_URL;

const HOUR = 60 * 60 * 1000;
const DAY = 24 * HOUR;

describe.skipIf(!URL)("judge and volunteer check-in, against a real database", () => {
  const suffix = Math.random().toString(36).slice(2, 10);
  const userIds: string[] = [];
  const hackathonIds: string[] = [];

  let S: typeof DbModule;
  let ops: typeof DrizzleOps;
  let appRouter: any;
  let ctx: any;

  let hackathonId: string;
  let otherHackathonId: string;
  let eventId: string;
  let hackerParticipantId: string;
  let hackerTwoParticipantId: string;
  let challengeId: string;
  let entryId: string;
  let judgeRow: string;
  let suspendedJudgeRow: string;

  const makeUser = async (
    tag: string,
    role?: string,
    name: string | null = `User ${tag}`,
  ) => {
    const id = `chk-${suffix}-${tag}`;
    await S.db!.insert(S.users).values({
      id,
      email: `${id}@example.test`,
      name,
    });
    userIds.push(id);
    if (role) await S.db!.insert(S.admins).values({ userId: id, role: role as any });
    return id;
  };
  const makeHackathon = async (tag: string) => {
    const [row] = await S.db!.insert(S.hackathons)
      .values({
        name: `Check-in ${suffix} ${tag}`,
        startDate: new Date(Date.now() - HOUR),
        endDate: new Date(Date.now() + 2 * DAY),
        status: "in_progress",
      })
      .returning({ id: S.hackathons.id });
    hackathonIds.push(row!.id);
    return row!.id;
  };
  const apply = async (
    userId: string,
    status: "approved" | "pending",
    forHackathon = hackathonId,
  ) => {
    const [row] = await S.db!.insert(S.hackathonVolunteerApplications)
      .values({
        userId,
        hackathonId: forHackathon,
        status,
        mode: "in_person",
        answers: { mode: "in_person" } as any,
      })
      .returning({ id: S.hackathonVolunteerApplications.id });
    return row!.id;
  };
  const application = async (id: string) => {
    const [row] = await S.db!.select()
      .from(S.hackathonVolunteerApplications)
      .where(ops.eq(S.hackathonVolunteerApplications.id, id));
    return row!;
  };
  const judge = async (id: string) => {
    const [row] = await S.db!.select()
      .from(S.judges)
      .where(ops.eq(S.judges.id, id));
    return row!;
  };
  const audit = (action: string, resourceId: string) =>
    S.db!.select()
      .from(S.auditLogs)
      .where(
        ops.and(
          ops.eq(S.auditLogs.action, action),
          ops.eq(S.auditLogs.resourceId, resourceId),
        ),
      );
  const as = (userId: string) => appRouter.createCaller(ctx(userId));

  const users = {} as Record<string, string>;
  const apps = {} as Record<string, string>;

  beforeAll(async () => {
    process.env.DATABASE_URL = URL;
    S = await import("@query/db");
    ops = await import("drizzle-orm");
    ({ appRouter } = await import("../root"));
    const { cache } = await import("../middleware/cache");
    ctx = (userId: string) => ({
      db: S.db,
      session: { user: { id: userId, name: userId } },
      userId,
      cache,
      clientIp: "127.0.0.1",
      req: { headers: { get: () => null } },
    });

    hackathonId = await makeHackathon("main");
    otherHackathonId = await makeHackathon("other");

    for (const [tag, role] of [
      ["admin", "admin"],
      ["moderator", "moderator"],
      ["volunteer", "volunteer"],
      ["volunteerNoApplication", "volunteer"],
      ["volunteerPending", "volunteer"],
      ["volunteerTarget", undefined],
      ["judge", undefined],
      ["suspended", undefined],
      ["hacker", undefined],
      ["hackerTwo", undefined],
    ] as const) {
      users[tag] = await makeUser(tag, role);
    }
    apps.volunteer = await apply(users.volunteer!, "approved");
    apps.volunteerPending = await apply(users.volunteerPending!, "pending");
    apps.volunteerTarget = await apply(users.volunteerTarget!, "approved");

    const rows = await S.db!.insert(S.judges)
      .values([
        { userId: users.judge!, hackathonId, name: "Ada Judge", isActive: true },
        { userId: users.suspended!, hackathonId, name: "Sam Suspended", isActive: false },
      ])
      .returning({ id: S.judges.id, userId: S.judges.userId });
    judgeRow = rows.find((r) => r.userId === users.judge)!.id;
    suspendedJudgeRow = rows.find((r) => r.userId === users.suspended)!.id;

    const [event] = await S.db!.insert(S.hackathonEvents)
      .values({
        hackathonId,
        name: "Registration",
        type: "activity",
        location: "Lobby",
        startTime: new Date(Date.now() - HOUR),
        endTime: new Date(Date.now() + 4 * HOUR),
      })
      .returning({ id: S.hackathonEvents.id });
    eventId = event!.id;
    const participants = await S.db!.insert(S.hackathonParticipants)
      .values(
        [users.hacker!, users.hackerTwo!].map((userId) => ({
          hackathonId,
          userId,
          registrationStatus: "approved" as const,
        })),
      )
      .returning({ id: S.hackathonParticipants.id, userId: S.hackathonParticipants.userId });
    hackerParticipantId = participants.find((p) => p.userId === users.hacker)!.id;
    hackerTwoParticipantId = participants.find((p) => p.userId === users.hackerTwo)!.id;

    // Judging is open, with one project to start.
    await S.db!.insert(S.judgingConfigs).values({ hackathonId, state: "open" });
    const [challenge] = await S.db!.insert(S.judgingChallenges)
      .values({ hackathonId, label: "General", isGeneral: true, mode: "unscheduled" })
      .returning({ id: S.judgingChallenges.id });
    challengeId = challenge!.id;
    const [entry] = await S.db!.insert(S.judgingEntries)
      .values({
        hackathonId,
        source: "devpost",
        title: "Tidewater",
        demoLinks: [],
        technologies: [],
        universities: [],
        prizeCategories: [],
      })
      .returning({ id: S.judgingEntries.id });
    entryId = entry!.id;
    await S.db!.insert(S.judgingEntryChallenges).values({
      entryId,
      challengeId,
      hackathonId,
    });
    await S.db!.insert(S.judgingRubricItems).values({
      hackathonId,
      kind: "rating",
      label: "Impact",
    });
  }, 120_000);

  afterAll(async () => {
    const db = S?.db;
    if (!db) return;
    if (hackathonIds.length) {
      await db
        .delete(S.hackathons)
        .where(ops.inArray(S.hackathons.id, hackathonIds));
    }
    if (userIds.length) {
      await db
        .delete(S.auditLogs)
        .where(ops.inArray(S.auditLogs.userId, userIds));
      await db.delete(S.admins).where(ops.inArray(S.admins.userId, userIds));
      await db.delete(S.users).where(ops.inArray(S.users.id, userIds));
    }
  }, 60_000);

  describe("a judge at the desk", () => {
    const startGrading = () =>
      as(users.judge!).judging.desk.startGrading({
        hackathonId,
        entryId,
        challengeId,
      });

    it("cannot start a project before staff check them in", async () => {
      await expect(startGrading()).rejects.toMatchObject({
        code: "FORBIDDEN",
        message: "Check in at the registration desk before you start judging.",
      });
      const drafts = await S.db!.select()
        .from(S.judgingEvaluationDrafts)
        .where(ops.eq(S.judgingEvaluationDrafts.entryId, entryId));
      expect(drafts).toEqual([]);
    });

    it("still sees the desk and the pass to show", async () => {
      await expect(
        as(users.judge!).judging.desk.context({ hackathonId }),
      ).resolves.toMatchObject({
        kind: "member",
        checkIn: { checkedIn: false, passId: judgeRow },
      });
    });

    it("is checked in by a pass scan, which stamps who and when", async () => {
      const result = await as(users.admin!).hackathon.scanJudgePass({
        hackathonId,
        judgeId: judgeRow,
      });
      expect(result).toEqual({ name: "Ada Judge" });
      const row = await judge(judgeRow);
      expect(row.checkedInAt).toBeInstanceOf(Date);
      expect(row.checkedInById).toBe(users.admin);
      // A scan is audited as one, with no method sent: the default.
      expect(await audit("judge.checkIn", judgeRow)).toEqual([
        expect.objectContaining({
          userId: users.admin,
          metadata: { hackathonId, method: "scan" },
        }),
      ]);
    });

    it("refuses a second scan of the same pass and keeps the first time", async () => {
      const first = (await judge(judgeRow)).checkedInAt;
      await expect(
        as(users.moderator!).hackathon.scanJudgePass({
          hackathonId,
          judgeId: judgeRow,
        }),
      ).rejects.toMatchObject({
        code: "CONFLICT",
        message: "Ada Judge is already checked in.",
      });
      const row = await judge(judgeRow);
      expect(row.checkedInAt).toEqual(first);
      expect(row.checkedInById).toBe(users.admin);
    });

    it("can start the project once they are checked in, with no reload", async () => {
      await expect(startGrading()).resolves.toMatchObject({ held: true });
      await expect(
        as(users.judge!).judging.desk.context({ hackathonId }),
      ).resolves.toMatchObject({ checkIn: { checkedIn: true } });
    });

    it("is refused again when staff undo the check-in", async () => {
      await as(users.admin!).judge.setCheckedIn({
        hackathonId,
        judgeId: judgeRow,
        checkedIn: false,
      });
      expect(await judge(judgeRow)).toMatchObject({
        checkedInAt: null,
        checkedInById: null,
      });
      // The stamp is gone, so the log keeps whose check-in it was and when.
      const [undone] = await audit("judge.undoCheckIn", judgeRow);
      expect(undone).toMatchObject({ userId: users.admin });
      expect(undone!.metadata).toMatchObject({
        hackathonId,
        previousCheckedInById: users.admin,
        previousCheckedInAt: expect.stringMatching(/^\d{4}-\d\d-\d\dT/),
      });
      // The hold they took is theirs to give back, checked in or not.
      await expect(
        as(users.judge!).judging.desk.releaseGrading({
          hackathonId,
          entryId,
          challengeId,
        }),
      ).resolves.toBeDefined();
      await expect(
        as(users.judge!).judging.desk.startGrading({
          hackathonId,
          entryId,
          challengeId,
        }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });

    it("can be checked in by hand, with a trail of who vouched", async () => {
      await expect(
        as(users.admin!).judge.setCheckedIn({
          hackathonId,
          judgeId: judgeRow,
          checkedIn: true,
        }),
      ).resolves.toMatchObject({ name: "Ada Judge", checkedIn: true });
      expect((await judge(judgeRow)).checkedInById).toBe(users.admin);
      // The earlier scan and this one, told apart by how they were made.
      expect(
        (await audit("judge.checkIn", judgeRow))
          .map((row) => (row.metadata as { method: string }).method)
          .sort(),
      ).toEqual(["manual", "scan"]);
      expect(await audit("judge.undoCheckIn", judgeRow)).toHaveLength(1);

      await expect(
        as(users.admin!).judge.setCheckedIn({
          hackathonId,
          judgeId: judgeRow,
          checkedIn: true,
        }),
      ).rejects.toMatchObject({ code: "CONFLICT" });
    });

    it("cannot undo a check-in that was never made", async () => {
      await expect(
        as(users.admin!).judge.setCheckedIn({
          hackathonId,
          judgeId: suspendedJudgeRow,
          checkedIn: false,
        }),
      ).rejects.toMatchObject({ code: "CONFLICT" });
    });

    it("is not checked in for another edition's pass", async () => {
      await expect(
        as(users.admin!).hackathon.scanJudgePass({
          hackathonId: otherHackathonId,
          judgeId: judgeRow,
        }),
      ).rejects.toMatchObject({ code: "NOT_FOUND" });
    });

    it("cannot check in a judge an organizer has not approved", async () => {
      await expect(
        as(users.admin!).hackathon.scanJudgePass({
          hackathonId,
          judgeId: suspendedJudgeRow,
        }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
      expect((await judge(suspendedJudgeRow)).checkedInAt).toBeNull();
    });

    it("is checked in by an organizer only, in the judges list", async () => {
      await expect(
        as(users.volunteer!).judge.setCheckedIn({
          hackathonId,
          judgeId: judgeRow,
          checkedIn: false,
        }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });
  });

  describe("a volunteer at the scanner", () => {
    const scanHacker = (userId: string, forHackathon = hackathonId) =>
      as(userId).hackathon.scanParticipantPass({
        hackathonId: forHackathon,
        eventId,
        participantId: hackerParticipantId,
      });
    const notCheckedIn = {
      code: "FORBIDDEN",
      message: "Check in at the registration desk before you start your shift.",
    };

    it("is held out of every hackathon tool until checked in", async () => {
      const volunteer = as(users.volunteer!);
      const refused = [
        () => scanHacker(users.volunteer!),
        () => volunteer.hackathon.admit({ hackathonId, eventId, participantId: hackerParticipantId }),
        () => volunteer.hackathon.manualEventCheckIn({ hackathonId, eventId, participantId: hackerParticipantId }),
        () => volunteer.hackathon.removeEventAttendance({ hackathonId, eventId, participantId: hackerParticipantId }),
        () => volunteer.hackathon.searchEventCheckIn({ hackathonId, eventId, query: "hacker" }),
        () => volunteer.hackathon.getEventAttendees({ hackathonId, eventId }),
        () => volunteer.hackathon.getEventCheckInCode({ hackathonId, eventId }),
        () => volunteer.hackathon.scanJudgePass({ hackathonId, judgeId: judgeRow }),
        () => volunteer.hackathon.searchStaffCheckIn({ hackathonId, query: "ada" }),
        () => volunteer.points.store.items({ hackathonId }),
        () => volunteer.points.store.searchParticipants({ hackathonId, query: "hacker" }),
        () => volunteer.points.store.lookupParticipant({ hackathonId, participantId: hackerParticipantId }),
        () => volunteer.points.store.purchases({ hackathonId }),
      ];
      for (const call of refused) {
        await expect(call()).rejects.toMatchObject(notCheckedIn);
      }
      expect(
        await S.db!
          .select()
          .from(S.hackathonEventAttendees)
          .where(ops.eq(S.hackathonEventAttendees.eventId, eventId)),
      ).toEqual([]);
    });

    it("tells the desk why, and which pass opens it", async () => {
      await expect(
        as(users.volunteer!).hackathon.myShift({ hackathonId }),
      ).resolves.toEqual({
        gated: true,
        applicationId: apps.volunteer,
        approved: true,
        checkedIn: false,
      });
    });

    it("cannot check another volunteer in, or scan their own pass", async () => {
      await expect(
        as(users.volunteer!).hackathon.scanVolunteerPass({
          hackathonId,
          applicationId: apps.volunteer!,
        }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
      expect((await application(apps.volunteer!)).checkedInAt).toBeNull();
    });

    it("is checked in by a pass scan, once", async () => {
      await expect(
        as(users.admin!).hackathon.scanVolunteerPass({
          hackathonId,
          applicationId: apps.volunteerTarget!,
        }),
      ).resolves.toEqual({ name: "User volunteerTarget" });
      const row = await application(apps.volunteerTarget!);
      expect(row.checkedInAt).toBeInstanceOf(Date);
      expect(row.checkedInById).toBe(users.admin);

      await expect(
        as(users.moderator!).hackathon.scanVolunteerPass({
          hackathonId,
          applicationId: apps.volunteerTarget!,
        }),
      ).rejects.toMatchObject({
        code: "CONFLICT",
        message: "User volunteerTarget is already checked in.",
      });
      expect((await application(apps.volunteerTarget!)).checkedInAt).toEqual(
        row.checkedInAt,
      );
    });

    it("can only be checked in once an organizer has approved them", async () => {
      await expect(
        as(users.admin!).hackathon.scanVolunteerPass({
          hackathonId,
          applicationId: apps.volunteerPending!,
        }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
      await expect(
        as(users.admin!).volunteer.setCheckedIn({
          hackathonId,
          applicationId: apps.volunteerPending!,
          checkedIn: true,
        }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });

    it("works the tools once checked in by hand, and is held out again by the undo", async () => {
      await as(users.admin!).volunteer.setCheckedIn({
        hackathonId,
        applicationId: apps.volunteer!,
        checkedIn: true,
      });
      expect(await audit("volunteer.checkIn", apps.volunteer!)).toHaveLength(1);

      await expect(scanHacker(users.volunteer!)).resolves.toMatchObject({
        success: true,
        checkedIn: true,
      });
      await expect(
        as(users.volunteer!).hackathon.myShift({ hackathonId }),
      ).resolves.toMatchObject({ gated: true, checkedIn: true });

      await as(users.admin!).volunteer.setCheckedIn({
        hackathonId,
        applicationId: apps.volunteer!,
        checkedIn: false,
      });
      expect(await audit("volunteer.undoCheckIn", apps.volunteer!)).toHaveLength(1);
      await expect(
        as(users.volunteer!).hackathon.getEventAttendees({ hackathonId, eventId }),
      ).rejects.toMatchObject(notCheckedIn);
    });

    it("is held out of a hackathon they were not checked in at", async () => {
      await as(users.admin!).volunteer.setCheckedIn({
        hackathonId,
        applicationId: apps.volunteer!,
        checkedIn: true,
      });
      await expect(
        as(users.volunteer!).hackathon.getEventAttendees({
          hackathonId: otherHackathonId,
          eventId,
        }),
      ).rejects.toMatchObject({
        code: "FORBIDDEN",
        message: expect.stringMatching(/no approved volunteer application/),
      });
    });

    it("is held out with no application, or one still pending", async () => {
      for (const userId of [users.volunteerNoApplication!, users.volunteerPending!]) {
        await expect(
          as(userId).hackathon.getEventAttendees({ hackathonId, eventId }),
        ).rejects.toMatchObject({
          code: "FORBIDDEN",
          message: expect.stringMatching(/no approved volunteer application/),
        });
      }
    });

    it("loses the check-in when the application is declined", async () => {
      // Straight to the row: the decision's own mail and Discord sync are not
      // what is under test.
      await S.db!.update(S.hackathonVolunteerApplications)
        .set({ status: "declined" })
        .where(ops.eq(S.hackathonVolunteerApplications.id, apps.volunteer!));
      await expect(
        as(users.volunteer!).hackathon.getEventAttendees({ hackathonId, eventId }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });
  });

  describe("staff who check people in", () => {
    it("are never held out, with or without a volunteer application", async () => {
      for (const userId of [users.admin!, users.moderator!]) {
        await expect(
          as(userId).hackathon.getEventAttendees({ hackathonId, eventId }),
        ).resolves.toBeDefined();
        await expect(
          as(userId).hackathon.myShift({ hackathonId }),
        ).resolves.toEqual({
          gated: false,
          applicationId: null,
          approved: false,
          checkedIn: true,
        });
      }
    });
  });

  describe("finding staff to check in by name", () => {
    // Its own people, found by one word nothing else in the file contains.
    const word = () => `find${suffix}`;
    const search = (userId: string, query: string, forHackathon = hackathonId) =>
      as(userId).hackathon.searchStaffCheckIn({
        hackathonId: forHackathon,
        query,
      });
    let judgeId: string;
    let volunteerApplicationId: string;
    let crew: string;

    beforeAll(async () => {
      const judgeUser = await makeUser(`${word()}-judge`);
      const suspendedUser = await makeUser(`${word()}-suspended`);
      const elsewhereUser = await makeUser(`${word()}-elsewhere`);
      const volunteerUser = await makeUser(`${word()}-volunteer`);
      const pendingUser = await makeUser(`${word()}-pending`);
      crew = await makeUser(`crew${suffix}`, "volunteer");

      const rows = await S.db!.insert(S.judges)
        .values([
          {
            userId: judgeUser,
            hackathonId,
            name: `Ada ${word()}`,
            email: "ada.private@example.test",
            isActive: true,
          },
          { userId: suspendedUser, hackathonId, name: `Sam ${word()}`, isActive: false },
          {
            userId: elsewhereUser,
            hackathonId: otherHackathonId,
            name: `Eve ${word()}`,
            isActive: true,
          },
        ])
        .returning({ id: S.judges.id, userId: S.judges.userId });
      judgeId = rows.find((r) => r.userId === judgeUser)!.id;

      volunteerApplicationId = await apply(volunteerUser, "approved");
      await apply(pendingUser, "pending");
      // The caller who is checked in, so the gate lets them search.
      const crewApplication = await apply(crew, "approved");
      await S.db!.update(S.hackathonVolunteerApplications)
        .set({ checkedInAt: new Date() })
        .where(ops.eq(S.hackathonVolunteerApplications.id, crewApplication));
    });

    it("lists approved judges and volunteers with a name, a kind and whether they are in, and nothing else", async () => {
      const found = await search(users.admin!, word());
      expect(found).toEqual([
        {
          id: judgeId,
          kind: "judge",
          name: `Ada ${word()}`,
          checkedIn: false,
        },
        {
          id: volunteerApplicationId,
          kind: "volunteer",
          name: `User ${word()}-volunteer`,
          checkedIn: false,
        },
      ]);
    });

    it("leaves out a suspended judge, a pending volunteer and another edition", async () => {
      const names = (await search(users.admin!, word())).map((m) => m.name);
      expect(names.join(" ")).not.toMatch(/Sam|Eve|pending/);
      await expect(
        search(users.admin!, word(), otherHackathonId),
      ).resolves.toEqual([
        expect.objectContaining({ kind: "judge", name: `Eve ${word()}` }),
      ]);
    });

    it("offers a checked-in volunteer the judges only", async () => {
      const found = await search(crew, word());
      expect(found.map((m) => m.kind)).toEqual(["judge"]);
    });

    it("holds a volunteer who is not checked in out of the list", async () => {
      await expect(
        search(users.volunteerNoApplication!, word()),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });

    it("matches names, not email addresses, and treats a % as itself", async () => {
      await expect(search(users.admin!, "private@example")).resolves.toEqual([]);
      await expect(search(users.admin!, "example.test")).resolves.toEqual([]);
      await expect(search(users.admin!, "%%")).resolves.toEqual([]);
      await expect(search(users.admin!, "a")).rejects.toMatchObject({
        code: "BAD_REQUEST",
      });
    });

    it("shows who has been checked in by a scan", async () => {
      await as(crew).hackathon.scanJudgePass({ hackathonId, judgeId });
      await as(users.admin!).hackathon.scanVolunteerPass({
        hackathonId,
        applicationId: volunteerApplicationId,
      });
      const found = await search(users.admin!, word());
      expect(found.map((m) => [m.kind, m.checkedIn])).toEqual([
        ["judge", true],
        ["volunteer", true],
      ]);
    });
  });

  describe("who checked whom in, and what ends a check-in", () => {
    // Everyone here is made for the test that uses them, so the order of the
    // blocks above cannot matter.
    const newJudge = async (
      tag: string,
      name: string | null = "Ruth Rostered",
      accountName: string | null = `User ${tag}`,
    ) => {
      const userId = await makeUser(`rj-${tag}`, undefined, accountName);
      const [row] = await S.db!.insert(S.judges)
        .values({ userId, hackathonId, name, isActive: true })
        .returning({ id: S.judges.id });
      return { userId, id: row!.id };
    };
    const newVolunteer = async (
      tag: string,
      status: "approved" | "pending" | "declined" | "withdrawn" = "approved",
      accountName: string | null = `User ${tag}`,
    ) => {
      const userId = await makeUser(`rv-${tag}`, "volunteer", accountName);
      const id = await S.db!.insert(S.hackathonVolunteerApplications)
        .values({
          userId,
          hackathonId,
          status,
          mode: "in_person",
          answers: { mode: "in_person" } as any,
        })
        .returning({ id: S.hackathonVolunteerApplications.id })
        .then((rows) => rows[0]!.id);
      return { userId, id };
    };
    // A volunteer an organizer has already seen, so they can work the desk.
    const newCrew = async (tag: string) => {
      const crew = await newVolunteer(tag);
      await S.db!.update(S.hackathonVolunteerApplications)
        .set({ checkedInAt: new Date(), checkedInById: users.admin! })
        .where(ops.eq(S.hackathonVolunteerApplications.id, crew.id));
      return crew;
    };
    const stamp = async (judgeId: string) => {
      const row = await judge(judgeId);
      return { at: row.checkedInAt, by: row.checkedInById };
    };

    describe("the audit of a judge's check-in", () => {
      it("records who scanned a pass and who checked a name in, told apart by method", async () => {
        const crew = await newCrew("s1crew");
        const scanned = await newJudge("s1scanned");
        const named = await newJudge("s1named");

        await as(crew.userId).hackathon.scanJudgePass({
          hackathonId,
          judgeId: scanned.id,
          method: "scan",
        });
        await as(crew.userId).hackathon.scanJudgePass({
          hackathonId,
          judgeId: named.id,
          method: "manual",
        });

        expect(await audit("judge.checkIn", scanned.id)).toEqual([
          expect.objectContaining({
            userId: crew.userId,
            metadata: { hackathonId, method: "scan" },
          }),
        ]);
        expect(await audit("judge.checkIn", named.id)).toEqual([
          expect.objectContaining({
            userId: crew.userId,
            metadata: { hackathonId, method: "manual" },
          }),
        ]);
      });

      it("keeps the actor and the time in the log when an undo clears the stamp", async () => {
        const crew = await newCrew("s1undo");
        const target = await newJudge("s1undo");
        await as(crew.userId).hackathon.scanJudgePass({
          hackathonId,
          judgeId: target.id,
          method: "manual",
        });
        const before = await stamp(target.id);
        expect(before.by).toBe(crew.userId);

        await as(users.admin!).judge.setCheckedIn({
          hackathonId,
          judgeId: target.id,
          checkedIn: false,
        });

        expect(await stamp(target.id)).toEqual({ at: null, by: null });
        const [undone] = await audit("judge.undoCheckIn", target.id);
        expect(undone).toMatchObject({ userId: users.admin });
        expect(undone!.metadata).toEqual({
          hackathonId,
          previousCheckedInById: crew.userId,
          previousCheckedInAt: before.at!.toISOString(),
        });
      });

      it("audits a volunteer's check-in by method and an undo with who vouched", async () => {
        const target = await newVolunteer("s1vol");
        await as(users.admin!).hackathon.scanVolunteerPass({
          hackathonId,
          applicationId: target.id,
          method: "manual",
        });
        expect(await audit("volunteer.checkIn", target.id)).toEqual([
          expect.objectContaining({
            userId: users.admin,
            metadata: { hackathonId, method: "manual" },
          }),
        ]);

        const checkedInAt = (await application(target.id)).checkedInAt!;
        await as(users.admin!).volunteer.setCheckedIn({
          hackathonId,
          applicationId: target.id,
          checkedIn: false,
        });
        const [undone] = await audit("volunteer.undoCheckIn", target.id);
        expect(undone!.metadata).toEqual({
          hackathonId,
          previousCheckedInById: users.admin,
          previousCheckedInAt: checkedInAt.toISOString(),
        });
      });
    });

    describe("what a check-in says about a person", () => {
      it("never puts a judge's email on the strip", async () => {
        const nameless = await newJudge("s2judge", null, null);
        await as(users.admin!).hackathon.scanJudgePass({
          hackathonId,
          judgeId: nameless.id,
        });
        const again = as(users.admin!).hackathon.scanJudgePass({
          hackathonId,
          judgeId: nameless.id,
        });
        await expect(again).rejects.toMatchObject({
          code: "CONFLICT",
          message: "This judge is already checked in.",
        });

        // The account's name stands in when the roster has none.
        const byAccount = await newJudge("s2account", null, "Account Name");
        await expect(
          as(users.admin!).hackathon.scanJudgePass({
            hackathonId,
            judgeId: byAccount.id,
          }),
        ).resolves.toEqual({ name: "Account Name" });
      });

      it("never puts a volunteer's email on the strip", async () => {
        const nameless = await newVolunteer("s2vol", "approved", null);
        await as(users.admin!).hackathon.scanVolunteerPass({
          hackathonId,
          applicationId: nameless.id,
        });
        await expect(
          as(users.admin!).hackathon.scanVolunteerPass({
            hackathonId,
            applicationId: nameless.id,
          }),
        ).rejects.toMatchObject({
          code: "CONFLICT",
          message: "This volunteer is already checked in.",
        });
        await expect(
          as(users.admin!).hackathon.scanVolunteerPass({
            hackathonId,
            applicationId: (await newVolunteer("s2pending", "pending", null)).id,
          }),
        ).rejects.toMatchObject({
          message: expect.not.stringContaining("@"),
        });
      });
    });

    describe("a volunteer checking in themselves", () => {
      it("cannot check in their own judge row, but another volunteer can", async () => {
        const crew = await newCrew("s3crew");
        const [own] = await S.db!.insert(S.judges)
          .values({
            userId: crew.userId,
            hackathonId,
            name: "Crew Judge",
            isActive: true,
          })
          .returning({ id: S.judges.id });
        const ownId = own!.id;

        for (const method of ["scan", "manual"] as const) {
          await expect(
            as(crew.userId).hackathon.scanJudgePass({
              hackathonId,
              judgeId: ownId,
              method,
            }),
          ).rejects.toMatchObject({
            code: "FORBIDDEN",
            message: "You can't check yourself in. Ask another staff member.",
          });
        }
        expect((await judge(ownId)).checkedInAt).toBeNull();
        expect(await audit("judge.checkIn", ownId)).toEqual([]);

        const other = await newCrew("s3other");
        await expect(
          as(other.userId).hackathon.scanJudgePass({
            hackathonId,
            judgeId: ownId,
          }),
        ).resolves.toEqual({ name: "Crew Judge" });
      });

      it("is not held to it when they are an admin, who is who checks people in", async () => {
        const adminId = await makeUser("s3admin", "admin");
        const [own] = await S.db!.insert(S.judges)
          .values({
            userId: adminId,
            hackathonId,
            name: "Admin Judge",
            isActive: true,
          })
          .returning({ id: S.judges.id });
        await expect(
          as(adminId).hackathon.scanJudgePass({
            hackathonId,
            judgeId: own!.id,
          }),
        ).resolves.toEqual({ name: "Admin Judge" });
      });

      it("cannot credit their own hacker pass at the event scanner", async () => {
        const crew = await newCrew("s3hacker");
        const [own] = await S.db!.insert(S.hackathonParticipants)
          .values({
            hackathonId,
            userId: crew.userId,
            registrationStatus: "approved",
          })
          .returning({ id: S.hackathonParticipants.id });
        const input = { hackathonId, eventId, participantId: own!.id };
        const volunteer = as(crew.userId);

        for (const call of [
          () => volunteer.hackathon.scanParticipantPass(input),
          () => volunteer.hackathon.admit(input),
          () => volunteer.hackathon.manualEventCheckIn(input),
        ]) {
          await expect(call()).rejects.toMatchObject({
            code: "FORBIDDEN",
            message: "You can't check yourself in. Ask another staff member.",
          });
        }
        expect(
          await S.db!.select()
            .from(S.hackathonEventAttendees)
            .where(ops.eq(S.hackathonEventAttendees.participantId, own!.id)),
        ).toEqual([]);

        // Someone else scanning the same pass is the normal case.
        await expect(
          as(users.admin!).hackathon.scanParticipantPass(input),
        ).resolves.toMatchObject({ success: true });
      });
    });

    describe("a judge who is no longer checked in", () => {
      let room: string;
      beforeAll(async () => {
        const [row] = await S.db!.insert(S.judgingRooms)
          .values({ hackathonId, challengeId, name: `Seat room ${suffix}` })
          .returning({ id: S.judgingRooms.id });
        room = row!.id;
      });

      // A checked-in judge in the room, the way a joined judge is.
      const seated = async (tag: string) => {
        const person = await newJudge(tag);
        await as(users.admin!).hackathon.scanJudgePass({
          hackathonId,
          judgeId: person.id,
        });
        await as(person.userId).judging.desk.context({ hackathonId });
        const [member] = await S.db!.select({ id: S.judgingJudges.id })
          .from(S.judgingJudges)
          .where(
            ops.and(
              ops.eq(S.judgingJudges.hackathonId, hackathonId),
              ops.eq(S.judgingJudges.userId, person.userId),
              ops.eq(S.judgingJudges.kind, "member"),
            ),
          );
        await S.db!.insert(S.judgingPresence).values({
          judgeId: member!.id,
          roomId: room,
          hackathonId,
        });
        return { ...person, memberId: member!.id };
      };
      const openSeats = (memberId: string) =>
        S.db!.select()
          .from(S.judgingPresence)
          .where(
            ops.and(
              ops.eq(S.judgingPresence.judgeId, memberId),
              ops.isNull(S.judgingPresence.leftAt),
            ),
          );

      it("keeps their seat alive with a heartbeat while they are checked in", async () => {
        const person = await seated("c1alive");
        await expect(
          as(person.userId).judging.desk.heartbeat({ hackathonId }),
        ).resolves.toEqual({ roomId: room });
        expect(await openSeats(person.memberId)).toHaveLength(1);
      });

      it("has their seat closed when staff undo the check-in", async () => {
        const person = await seated("c1undo");
        await as(users.admin!).judge.setCheckedIn({
          hackathonId,
          judgeId: person.id,
          checkedIn: false,
        });
        expect(await openSeats(person.memberId)).toEqual([]);
      });

      it("is not kept in a room by a heartbeat that arrives after, and may still send it", async () => {
        const person = await seated("c1beat");
        // The stamp goes without the seat, as when an undo raced a join.
        await S.db!.update(S.judges)
          .set({ checkedInAt: null, checkedInById: null })
          .where(ops.eq(S.judges.id, person.id));
        expect(await openSeats(person.memberId)).toHaveLength(1);

        await expect(
          as(person.userId).judging.desk.heartbeat({ hackathonId }),
        ).resolves.toEqual({ roomId: null });
        expect(await openSeats(person.memberId)).toEqual([]);
      });

      it("loses the check-in and the seat when an organizer takes their approval away", async () => {
        const person = await seated("c3judge");
        const before = await stamp(person.id);

        await as(users.admin!).judge.setActive({
          judgeId: person.id,
          isActive: false,
        });
        expect(await stamp(person.id)).toEqual({ at: null, by: null });
        expect(await openSeats(person.memberId)).toEqual([]);
        const [undone] = await audit("judge.undoCheckIn", person.id);
        expect(undone!.metadata).toMatchObject({
          reason: "deactivated",
          previousCheckedInById: users.admin,
          previousCheckedInAt: before.at!.toISOString(),
        });

        // Approved again, they are seen at the desk again.
        await as(users.admin!).judge.setActive({
          judgeId: person.id,
          isActive: true,
        });
        expect(await stamp(person.id)).toEqual({ at: null, by: null });
      });
    });

    describe("a volunteer role with no approved application", () => {
      const checkInByUser = (userId: string) =>
        as(users.admin!).volunteer.checkInByUser({ hackathonId, userId });

      it("is checked in by an admin, who makes their application", async () => {
        const holder = await makeUser("c2none", "volunteer");
        await expect(
          as(holder).hackathon.getEventAttendees({ hackathonId, eventId }),
        ).rejects.toMatchObject({ code: "FORBIDDEN" });

        await expect(checkInByUser(holder)).resolves.toEqual({
          success: true,
          name: "User c2none",
        });

        const [row] = await S.db!.select()
          .from(S.hackathonVolunteerApplications)
          .where(
            ops.and(
              ops.eq(S.hackathonVolunteerApplications.userId, holder),
              ops.eq(S.hackathonVolunteerApplications.hackathonId, hackathonId),
            ),
          );
        expect(row).toMatchObject({
          status: "approved",
          reviewedById: users.admin,
          checkedInById: users.admin,
        });
        expect(row!.checkedInAt).toBeInstanceOf(Date);
        expect(await audit("volunteer.checkIn", row!.id)).toEqual([
          expect.objectContaining({
            userId: users.admin,
            metadata: {
              hackathonId,
              method: "manual",
              byUser: true,
              applicationCreated: true,
              previousStatus: null,
            },
          }),
        ]);

        // Through the gate with no reload, and a second try is a repeat.
        await expect(
          as(holder).hackathon.getEventAttendees({ hackathonId, eventId }),
        ).resolves.toBeDefined();
        await expect(checkInByUser(holder)).rejects.toMatchObject({
          code: "CONFLICT",
        });
      });

      it("has the application they did make approved, whatever state it was in", async () => {
        for (const status of ["pending", "declined", "withdrawn"] as const) {
          const holder = await newVolunteer(`c2${status}`, status);
          await checkInByUser(holder.userId);
          expect(await application(holder.id)).toMatchObject({
            status: "approved",
            checkedInById: users.admin,
            reviewedById: users.admin,
          });
          expect(await audit("volunteer.checkIn", holder.id)).toEqual([
            expect.objectContaining({
              metadata: expect.objectContaining({
                applicationCreated: false,
                previousStatus: status,
              }),
            }),
          ]);
        }
      });

      it("is offered to an admin by name, and to no one else", async () => {
        const word = `staff${suffix}`;
        const holder = await makeUser(`c2find`, "volunteer", `Zed ${word}`);
        const crew = await newCrew("c2findcrew");

        await expect(
          as(users.admin!).hackathon.searchStaffCheckIn({
            hackathonId,
            query: word,
          }),
        ).resolves.toEqual([
          {
            id: holder,
            kind: "staff",
            name: `Zed ${word}`,
            checkedIn: false,
            application: "none",
          },
        ]);
        await expect(
          as(crew.userId).hackathon.searchStaffCheckIn({
            hackathonId,
            query: word,
          }),
        ).resolves.toEqual([]);

        // Once in, they are an ordinary approved volunteer.
        await checkInByUser(holder);
        await expect(
          as(users.admin!).hackathon.searchStaffCheckIn({
            hackathonId,
            query: word,
          }),
        ).resolves.toEqual([
          expect.objectContaining({ kind: "volunteer", checkedIn: true }),
        ]);
      });

      it("is refused for anyone without the role, for a banned person, and for a volunteer caller", async () => {
        const plain = await makeUser("c2plain");
        await expect(checkInByUser(plain)).rejects.toMatchObject({
          code: "FORBIDDEN",
        });

        const banned = await makeUser("c2banned", "volunteer");
        await S.db!.insert(S.hackathonBans).values({
          email: `chk-${suffix}-c2banned@example.test`,
          reason: "test",
        });
        try {
          await expect(checkInByUser(banned)).rejects.toMatchObject({
            code: "FORBIDDEN",
          });
        } finally {
          await S.db!.delete(S.hackathonBans).where(
            ops.eq(
              S.hackathonBans.email,
              `chk-${suffix}-c2banned@example.test`,
            ),
          );
        }

        const crew = await newCrew("c2caller");
        const target = await makeUser("c2target", "volunteer");
        await expect(
          as(crew.userId).volunteer.checkInByUser({
            hackathonId,
            userId: target,
          }),
        ).rejects.toMatchObject({ code: "FORBIDDEN" });

        for (const userId of [plain, banned, target]) {
          expect(
            await S.db!.select()
              .from(S.hackathonVolunteerApplications)
              .where(ops.eq(S.hackathonVolunteerApplications.userId, userId)),
          ).toEqual([]);
        }
      });
    });

    describe("a volunteer whose application ends", () => {
      it("is checked out when an organizer declines them, and not back in when approved again", async () => {
        const crew = await newCrew("c3decline");
        await expect(
          as(crew.userId).hackathon.getEventAttendees({ hackathonId, eventId }),
        ).resolves.toBeDefined();

        await as(users.admin!).volunteer.decide({
          applicationId: crew.id,
          decision: "declined",
        });
        expect(await application(crew.id)).toMatchObject({
          status: "declined",
          checkedInAt: null,
          checkedInById: null,
        });
        const [declined] = await audit("volunteer.decline", crew.id);
        expect(declined!.metadata).toMatchObject({
          previousCheckedInById: users.admin,
          previousCheckedInAt: expect.stringMatching(/^\d{4}-\d\d-\d\dT/),
        });

        await as(users.admin!).volunteer.decide({
          applicationId: crew.id,
          decision: "approved",
        });
        await expect(
          as(crew.userId).hackathon.getEventAttendees({ hackathonId, eventId }),
        ).rejects.toMatchObject({
          code: "FORBIDDEN",
          message:
            "Check in at the registration desk before you start your shift.",
        });
      });

      it("is checked out when they withdraw", async () => {
        const crew = await newCrew("c3withdraw");
        await as(crew.userId).volunteer.withdraw({ hackathonId });
        expect(await application(crew.id)).toMatchObject({
          status: "withdrawn",
          checkedInAt: null,
          checkedInById: null,
        });
      });
    });
  });

  describe("a hacker's pass", () => {
    it("still scans in, and a second scan is still refused", async () => {
      const scan = () =>
        as(users.moderator!).hackathon.scanParticipantPass({
          hackathonId,
          eventId,
          participantId: hackerTwoParticipantId,
        });
      await expect(scan()).resolves.toMatchObject({
        success: true,
        checkedIn: true,
        name: "User hackerTwo",
      });
      await expect(scan()).rejects.toMatchObject({ code: "CONFLICT" });
    });
  });
});
