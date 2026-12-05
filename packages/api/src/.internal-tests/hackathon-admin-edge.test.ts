import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import type * as DiscordSync from "../services/discord/sync";
import { appRouter } from "../root";
import { errorFormatter } from "../trpc";
import { cache } from "../middleware/cache";
import { testCtx } from "./_caller";
import {
  db,
  hackathons,
  hackathonParticipants,
  hackathonEventAttendees,
  hackathonCheckInFlags,
} from "@query/db";

// Fully mock the DB at the file level. vi.mock factories are hoisted and
// file-scoped, so this mirrors the shape used by hackathon-flow.test.ts.
const mockFindFirst = vi.fn();
const mockFindMany = vi.fn();
const mockInsert = vi.fn();
const mockUpdate = vi.fn();
const mockDelete = vi.fn();
// Row count returned by `select({ count })...from(<table>)`, keyed by table.
const mockCount = vi.fn();
/** maxParticipants as the capacity check reads it; undefined = uncapped. */
const mockMaxParticipants = vi.fn<() => number | undefined>(() => undefined);
/**
 * A participant's earlier check-ins as recordEventAttendance reads them:
 * attendance joined to its event. Empty unless a test says otherwise.
 */
const mockEarlierAttendance = vi.fn<() => unknown[]>(() => []);
/**
 * The caller's volunteer application as the scanner gate reads it. A volunteer
 * is checked in unless a test says otherwise; other roles never read it.
 */
const mockVolunteerShift = vi.fn<() => unknown[]>(() => [
  { id: "application-1", status: "approved", checkedInAt: new Date() },
]);
// Acceptance emails are sent through a dynamic import; intercept it so we can
// see exactly who a mass-approval actually mailed.
const mockSendAcceptanceEmail = vi.fn();

vi.mock("@query/auth/email", () => ({
  sendAcceptanceEmail: (...args: any[]) => mockSendAcceptanceEmail(...args),
}));

// These cases are about the admin flow, not Discord. The link bookkeeping the
// flow now does (marking links pending, syncing roles) is covered against a real
// database in discord-link.db.test.ts, so here it does nothing.
vi.mock("../services/discord/sync", async (importOriginal) => ({
  ...(await importOriginal<typeof DiscordSync>()),
  markDiscordRolesPending: vi.fn(async () => {}),
  syncDiscordRoles: vi.fn(async () => "off" as const),
  syncDiscordRolesFor: vi.fn(async () => {}),
}));

vi.mock("@query/db", async () => {
  const { updateStub, deleteStub } = await import("./_fake-db");
  const table = (name: string) => ({
    findFirst: (...args: any[]) => mockFindFirst(name, ...args),
    findMany: (...args: any[]) => mockFindMany(name, ...args),
  });

  // A promise that also answers the drizzle query-builder chain, so
  // `select().from(t)` and `select().from(t).where(...)` are both awaitable.
  const thenable = (rows: any[]): any => {
    const node: any = Promise.resolve(rows);
    node.where = () => thenable(rows);
    node.orderBy = () => thenable(rows);
    node.groupBy = () => thenable(rows);
    node.limit = () => thenable(rows);
    node.offset = () => thenable(rows);
    node.innerJoin = () => thenable(rows);
    node.leftJoin = () => thenable(rows);
    // `.for("update")` — row locking, used before a recount so a concurrent
    // registration cannot be overwritten.
    node.for = () => thenable(rows);
    return node;
  };

  return {
    db: {
      transaction: vi.fn().mockImplementation((callback) => callback(db)),
      query: {
        admins: table("admins"),
        users: table("users"),
        userProfiles: table("userProfiles"),
        hackathons: table("hackathons"),
        hackathonParticipants: table("hackathonParticipants"),
        hackathonTeams: table("hackathonTeams"),
        hackathonProjects: table("hackathonProjects"),
        hackathonEvents: table("hackathonEvents"),
        hackathonEventAttendees: table("hackathonEventAttendees"),
        members: table("members"),
        events: table("events"),
        eventCheckIns: table("eventCheckIns"),
        judges: table("judges"),
        judgeAssignments: table("judgeAssignments"),
        judgingProjects: table("judgingProjects"),
        judgeVotes: table("judgeVotes"),
        judgeQueue: table("judgeQueue"),
        stripePayments: table("stripePayments"),
        userAccountLinks: table("userAccountLinks"),
        auditLogs: table("auditLogs"),
        hackathonBans: table("hackathonBans"),
      },
      insert: (...insertArgs: any[]) => ({
        values: (...valArgs: any[]) => {
          const val = mockInsert("insert", insertArgs, valArgs);
          return Object.assign(Promise.resolve(val), {
            returning: vi.fn().mockResolvedValue(val),
            onConflictDoUpdate: vi.fn().mockImplementation(() => ({
              returning: vi.fn().mockResolvedValue(val),
            })),
            onConflictDoNothing: vi.fn().mockImplementation(() => ({
              returning: vi.fn().mockResolvedValue(val),
            })),
          });
        },
      }),
      update: updateStub((...a) => mockUpdate(...a)),
      delete: deleteStub((...a) => mockDelete(...a)),
      select: vi.fn().mockImplementation(() => ({
        from: (tbl: any) => {
          if (tbl?._t === "hackathonVolunteerApplications") {
            return thenable(mockVolunteerShift());
          }
          const count = mockCount(tbl?._t) ?? 0;
          const node = thenable([
            {
              count,
              n: count,
              max:
                tbl?._t === "hackathons" ? mockMaxParticipants() : undefined,
            },
          ]);
          if (tbl?._t === "hackathonEventAttendees") {
            node.innerJoin = () => thenable(mockEarlierAttendance());
          }
          return node;
        },
      })),
    },
    admins: {
      _t: "admins",
      id: "id",
      userId: "user_id",
      isActive: "is_active",
      role: "role",
    },
    users: { _t: "users", id: "id", email: "email" },
    hackathonBans: {
      _t: "hackathonBans",
      id: "id",
      email: "email",
      createdAt: "created_at",
    },
    hackathonVolunteerApplications: {
      _t: "hackathonVolunteerApplications",
      userId: "user_id",
      hackathonId: "hackathon_id",
      status: "status",
    },
    userProfiles: { _t: "userProfiles", userId: "user_id" },
    hackathons: {
      _t: "hackathons",
      id: "id",
      name: "name",
      status: "status",
      isPublic: "is_public",
      startDate: "start_date",
      endDate: "end_date",
      judgingActive: "judging_active",
      currentParticipants: "current_participants",
      maxParticipants: "max_participants",
    },
    hackathonParticipants: {
      _t: "hackathonParticipants",
      id: "id",
      hackathonId: "hackathon_id",
      userId: "user_id",
      registrationStatus: "registration_status",
      checkedInAt: "checked_in_at",
      attendanceConfirmedAt: "attendance_confirmed_at",
    },
    hackathonTeams: {
      _t: "hackathonTeams",
      id: "id",
      hackathonId: "hackathon_id",
      name: "name",
    },
    hackathonProjects: {
      _t: "hackathonProjects",
      id: "id",
      hackathonId: "hackathon_id",
      status: "status",
      submittedAt: "submitted_at",
    },
    hackathonEvents: {
      _t: "hackathonEvents",
      id: "id",
      hackathonId: "hackathon_id",
      name: "name",
      startTime: "start_time",
      endTime: "end_time",
    },
    hackathonEventAttendees: {
      _t: "hackathonEventAttendees",
      id: "id",
      eventId: "event_id",
      participantId: "participant_id",
      checkedInAt: "checked_in_at",
    },
    hackathonCheckInFlags: {
      _t: "hackathonCheckInFlags",
      id: "id",
      hackathonId: "hackathon_id",
      participantId: "participant_id",
      eventId: "event_id",
      conflictEventId: "conflict_event_id",
      attempts: "attempts",
      lastAttemptAt: "last_attempt_at",
    },
    members: {
      _t: "members",
      id: "id",
      userId: "user_id",
      hackathonId: "hackathon_id",
    },
    membershipHistory: { _t: "membershipHistory", id: "id", memberId: "member_id" },
    events: {
      _t: "events",
      id: "id",
      title: "title",
      qrCode: "qr_code",
      checkInEnabled: "check_in_enabled",
      eventDate: "event_date",
      currentCheckIns: "current_check_ins",
    },
    bootcampWorkshops: {
      _t: "bootcampWorkshops",
      id: "id",
      term: "term",
      week: "week",
      title: "title",
      materialsKey: "materials_key",
      materialsFileName: "materials_file_name",
      materialsSizeBytes: "materials_size_bytes",
      solutionKey: "solution_key",
      solutionFileName: "solution_file_name",
      solutionSizeBytes: "solution_size_bytes",
      recordingUrl: "recording_url",
      isPublished: "is_published",
      createdAt: "created_at",
      updatedAt: "updated_at",
    },
    eventCheckIns: {
      _t: "eventCheckIns",
      id: "id",
      eventId: "event_id",
      userId: "user_id",
      checkedInAt: "checked_in_at",
    },
    judges: {
      _t: "judges",
      id: "id",
      userId: "user_id",
      hackathonId: "hackathon_id",
      isActive: "is_active",
    },
    judgeAssignments: {
      _t: "judgeAssignments",
      judgeId: "judge_id",
      hackathonId: "hackathon_id",
    },
    judgingProjects: {
      _t: "judgingProjects",
      id: "id",
      hackathonId: "hackathon_id",
      tableNumber: "table_number",
    },
    judgeVotes: {
      _t: "judgeVotes",
      judgeId: "judge_id",
      projectId: "project_id",
      score: "score",
    },
    judgeQueue: {
      _t: "judgeQueue",
      id: "id",
      judgeId: "judge_id",
      hackathonId: "hackathon_id",
      isCompleted: "is_completed",
    },
    stripePayments: {
      _t: "stripePayments",
      id: "id",
      customerEmail: "customer_email",
      stripePaymentIntentId: "stripe_payment_intent_id",
    },
    userAccountLinks: {
      _t: "userAccountLinks",
      userId: "user_id",
      stripePaymentId: "stripe_payment_id",
    },
    auditLogs: { _t: "auditLogs", id: "id", severity: "severity", userId: "user_id" },
  };
});

const HACK_A = "11111111-1111-4111-8111-111111111111";
const HACK_B = "22222222-2222-4222-8222-222222222222";
const PART_A1 = "33333333-3333-4333-8333-333333333331";
const PART_A2 = "33333333-3333-4333-8333-333333333332";
const PART_B1 = "33333333-3333-4333-8333-333333333333";
const EVENT_A = "44444444-4444-4444-8444-444444444444";
const PROJECT = "66666666-6666-4666-8666-666666666666";
const ADMIN_ROW = "77777777-7777-4777-8777-777777777771";

const DAY = 24 * 60 * 60 * 1000;
const HOUR = 60 * 60 * 1000;

const ADMIN_USER = "admin_user_id";

describe("Hackathon admin management edge cases", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    cache.clear();
    mockCount.mockReturnValue(0);
    mockMaxParticipants.mockImplementation(() => undefined);
    mockEarlierAttendance.mockReturnValue([]);
    mockVolunteerShift.mockReturnValue([
      { id: "application-1", status: "approved", checkedInAt: new Date() },
    ]);
    mockFindMany.mockReturnValue([]);
    mockInsert.mockReturnValue([{}]);
    mockUpdate.mockReturnValue([{}]);
    mockDelete.mockReturnValue([{}]);
  });

  const createMockCtx = (userId?: string) => testCtx(db, userId);

  const publicCaller = () => appRouter.createCaller(createMockCtx());

  const adminRow = (role = "admin") => ({
    id: ADMIN_ROW,
    userId: ADMIN_USER,
    isActive: true,
    role,
  });

  /**
   * Table-name-keyed findFirst. `admins` is always answered so the isAdmin
   * middleware lets the caller through; everything else comes from `rows`.
   */
  const adminCaller = (
    rows: Record<string, unknown> = {},
    role = "admin",
  ) => {
    mockFindFirst.mockImplementation((table: string) =>
      table === "admins" ? adminRow(role) : (rows as any)[table],
    );
    return appRouter.createCaller(createMockCtx(ADMIN_USER));
  };

  // =====================================================================
  describe("Volunteer scan tier", () => {
    const volunteerCaller = (rows: Record<string, unknown> = {}) =>
      adminCaller(rows, "volunteer");

    /**
     * The whole point of the tier. A volunteer holds an admins row, so without
     * an explicit role check they would pass every isAdmin gate in the API —
     * including the one that deletes the hackathon and cascades every
     * participant, team and vote with it.
     */
    it("refuses a volunteer every full-staff action", async () => {
      const caller = volunteerCaller({
        hackathons: { id: HACK_A, name: "Hacklytics 2027" },
      });

      await expect(
        caller.hackathon.adminGetAttendees({ hackathonId: HACK_A }),
      ).rejects.toThrow(/Admin access required/);

      await expect(
        caller.hackathon.exportAttendees({ hackathonId: HACK_A }),
      ).rejects.toThrow(/Admin access required/);

      await expect(
        caller.hackathon.delete({
          hackathonId: HACK_A,
          confirmName: "Hacklytics 2027",
        }),
      ).rejects.toThrow(/Admin access required/);

      await expect(
        caller.hackathon.batchUpdateParticipantStatus({
          hackathonId: HACK_A,
          participantIds: [PART_A1],
          status: "approved",
        }),
      ).rejects.toThrow(/Admin access required/);
    });

    // maxParticipants caps acceptances. Two seats, both taken: accepting one
    // more is refused whole rather than going over.
    it("refuses to accept past capacity", async () => {
      const caller = adminCaller({}, "admin");
      mockMaxParticipants.mockImplementation(() => 2);
      const counts = [2, 1]; // seated, then newly accepted by this call
      mockCount.mockImplementation((table: string) =>
        table === "hackathonParticipants" ? counts.shift() : 0,
      );

      await expect(
        caller.hackathon.batchUpdateParticipantStatus({
          hackathonId: HACK_A,
          participantIds: [PART_A1],
          status: "approved",
        }),
      ).rejects.toThrow(/Only 0 seats left of 2/);
    });

    it("accepts while seats remain", async () => {
      const caller = adminCaller({}, "admin");
      mockMaxParticipants.mockImplementation(() => 2);
      const counts = [1, 1];
      mockCount.mockImplementation((table: string) =>
        table === "hackathonParticipants" ? counts.shift() : 0,
      );
      mockUpdate.mockReturnValue([{ id: PART_A1, userId: "u1" }]);

      await expect(
        caller.hackathon.batchUpdateParticipantStatus({
          hackathonId: HACK_A,
          participantIds: [PART_A1],
          status: "approved",
        }),
      ).resolves.toBeDefined();
    });

    it("lets a volunteer work a check-in desk", async () => {
      const caller = volunteerCaller({
        hackathonEvents: { id: EVENT_A, hackathonId: HACK_A },
      });
      mockFindMany.mockReturnValue([]);

      await expect(
        caller.hackathon.getEventAttendees({
          hackathonId: HACK_A,
          eventId: EVENT_A,
        }),
      ).resolves.toMatchObject({ matching: 0 });
    });

    // A volunteer holds the scanner role the moment staff grant it, but works
    // the hackathon's tools only once an organizer has seen them at the desk.
    it("holds a volunteer out of the desk until they are checked in", async () => {
      const caller = volunteerCaller({
        hackathonEvents: { id: EVENT_A, hackathonId: HACK_A },
      });
      mockFindMany.mockReturnValue([]);
      const attendees = () =>
        caller.hackathon.getEventAttendees({
          hackathonId: HACK_A,
          eventId: EVENT_A,
        });

      mockVolunteerShift.mockReturnValueOnce([
        { id: "application-1", status: "approved", checkedInAt: null },
      ]);
      await expect(attendees()).rejects.toThrow(
        "Check in at the registration desk before you start your shift.",
      );

      // No application, or one that is not approved, is refused too.
      mockVolunteerShift.mockReturnValueOnce([]);
      await expect(attendees()).rejects.toThrow(/no approved volunteer application/);
      mockVolunteerShift.mockReturnValueOnce([
        { id: "application-1", status: "declined", checkedInAt: new Date() },
      ]);
      await expect(attendees()).rejects.toThrow(/no approved volunteer application/);
    });

    it("does not hold full staff to the check-in", async () => {
      mockVolunteerShift.mockReturnValue([]);
      for (const role of ["admin", "moderator"]) {
        const caller = adminCaller(
          { hackathonEvents: { id: EVENT_A, hackathonId: HACK_A } },
          role,
        );
        mockFindMany.mockReturnValue([]);
        await expect(
          caller.hackathon.getEventAttendees({
            hackathonId: HACK_A,
            eventId: EVENT_A,
          }),
        ).resolves.toBeDefined();
      }
    });

    // Full staff must keep the scan access they already had — the tier is
    // additive at the desk, not a replacement for it.
    it("still lets full staff scan", async () => {
      const caller = adminCaller({
        hackathonEvents: { id: EVENT_A, hackathonId: HACK_A },
      });
      mockFindMany.mockReturnValue([]);

      await expect(
        caller.hackathon.getEventAttendees({
          hackathonId: HACK_A,
          eventId: EVENT_A,
        }),
      ).resolves.toBeDefined();
    });
  });

  // =====================================================================
  describe("Bug tester tier (read-only QA)", () => {
    const testerCaller = (rows: Record<string, unknown> = {}) =>
      adminCaller(rows, "bug_tester");

    /**
     * Reads must get past the staff gate. Whatever a query does after that is
     * its own business; it must not fail on the role.
     */
    it("lets a bug tester run staff queries", async () => {
      const caller = testerCaller({
        hackathons: { id: HACK_A, name: "Hacklytics 2027" },
        hackathonEvents: { id: EVENT_A, hackathonId: HACK_A },
      });
      mockFindMany.mockReturnValue([]);

      await expect(
        caller.hackathon.getEventAttendees({
          hackathonId: HACK_A,
          eventId: EVENT_A,
        }),
      ).resolves.toMatchObject({ matching: 0 });
    });

    // The roster rows carry phones, emergency contacts, citizenship and
    // essays, which a QA account has no need to read.
    it("refuses a bug tester the applicant roster, its export, its ids and its college list", async () => {
      const caller = testerCaller({
        hackathons: { id: HACK_A, name: "Hacklytics 2027" },
      });

      await expect(
        caller.hackathon.adminGetAttendees({ hackathonId: HACK_A }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
      await expect(
        caller.hackathon.exportAttendees({ hackathonId: HACK_A }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
      // `search` reaches names and emails, so the ids and the counts would
      // confirm, and read back the school of, whoever was searched for.
      await expect(
        caller.hackathon.adminGetAttendeeIds({ hackathonId: HACK_A }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
      await expect(
        caller.hackathon.adminApplicantSchools({ hackathonId: HACK_A }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });

    it("still lets an admin export the roster and audits it", async () => {
      const caller = adminCaller({}, "admin");
      mockFindMany.mockReturnValue([{ registrationStatus: "pending" }]);

      await expect(
        caller.hackathon.exportAttendees({ hackathonId: HACK_A }),
      ).resolves.toHaveLength(1);

      const audit = mockInsert.mock.calls
        .map((c) => c[2]?.[0])
        .find((v) => v?.action === "hackathon.export_attendees");
      expect(audit).toMatchObject({
        resourceId: HACK_A,
        metadata: { rowCount: 1 },
      });
    });

    it("exports only the columns the CSV writes", async () => {
      await adminCaller({}, "admin").hackathon.exportAttendees({
        hackathonId: HACK_A,
      });
      const cfg = mockFindMany.mock.calls.find(
        (c) => c[0] === "hackathonParticipants",
      )?.[1];
      expect(Object.keys(cfg.columns)).toEqual(
        expect.arrayContaining(["firstName", "emergencyPhone", "whyAttend"]),
      );
      for (const unused of ["phone", "age", "resumeUrl", "linkedinUrl"]) {
        expect(cfg.columns).not.toHaveProperty(unused);
      }
    });

    /**
     * The whole point of the tier: every write is refused at the gate, for
     * full-staff, super-admin and scan-desk mutations alike, and nothing is
     * written.
     */
    it("refuses a bug tester every mutation", async () => {
      const caller = testerCaller({
        hackathons: { id: HACK_A, name: "Hacklytics 2027" },
      });

      await expect(
        caller.hackathon.batchUpdateParticipantStatus({
          hackathonId: HACK_A,
          participantIds: [PART_A1],
          status: "approved",
        }),
      ).rejects.toThrow(/read-only/);

      await expect(
        caller.hackathon.delete({
          hackathonId: HACK_A,
          confirmName: "Hacklytics 2027",
        }),
      ).rejects.toThrow(/read-only/);

      await expect(
        caller.hackathon.scanParticipantPass({
          hackathonId: HACK_A,
          eventId: EVENT_A,
          participantId: PART_A1,
        }),
      ).rejects.toThrow(/read-only/);

      expect(mockUpdate).not.toHaveBeenCalled();
    });

    it("keeps the staff account lookup closed to a bug tester", async () => {
      const caller = testerCaller();

      await expect(
        caller.admin.findUserByEmail({ email: "someone@gatech.edu" }),
      ).rejects.toThrow(/Admin access required/);
    });
  });

  // =====================================================================
  describe("Hackathon bans", () => {
    const BANNED = "Banned.Person@Example.com";

    // A signed-in participant whose email comes from their user row, the
    // path taken when the session carries no email.
    const participant = (banned: boolean) => {
      mockFindFirst.mockImplementation((table: string) => {
        if (table === "users") return { email: BANNED };
        if (table === "hackathonBans") return banned ? { id: "ban-1" } : undefined;
        return undefined;
      });
      return appRouter.createCaller(createMockCtx("participant-user"));
    };

    it("refuses a banned person every way of taking part", async () => {
      const caller = participant(true);
      const refused = /can't take part in Hacklytics/;

      await expect(
        caller.hackathon.registerInterest({ hackathonId: HACK_A }),
      ).rejects.toThrow(refused);
      await expect(
        caller.team.joinTeam({ inviteCode: "ABCDEF" } as never),
      ).rejects.toThrow(refused);
      await expect(
        caller.team.createTeam({ hackathonId: HACK_A, name: "Team" } as never),
      ).rejects.toThrow(refused);
      await expect(
        caller.hackathon.confirmAttendance({ hackathonId: HACK_A }),
      ).rejects.toThrow(refused);
    });

    // A banned hacker can keep a registration, so the code check-in is a way
    // of taking part that has to stop at the gate, before any lookup.
    it("refuses a banned hacker's event code check-in", async () => {
      const caller = participant(true);

      await expect(
        caller.points.me.checkIn({ hackathonId: HACK_A, code: "ABC234" }),
      ).rejects.toMatchObject({
        code: "FORBIDDEN",
        message: expect.stringMatching(/can't take part in Hacklytics/),
      });

      expect(mockFindFirst).not.toHaveBeenCalledWith(
        "hackathonParticipants",
        expect.anything(),
      );
      expect(mockInsert).not.toHaveBeenCalled();
    });

    it("lets everyone else through the ban gate", async () => {
      const caller = participant(false);
      const result = await caller.hackathon
        .registerInterest({ hackathonId: HACK_A })
        .catch((e: Error) => e);
      expect(String(result)).not.toMatch(/can't take part/);
    });

    it("stores the ban by lowercased email and audits it", async () => {
      const caller = adminCaller({}, "admin");
      mockInsert.mockReturnValue([{ id: "ban-1" }]);

      await caller.hackathon.banFromHackathons({
        email: BANNED,
        reason: "Harassment at Hacklytics 2026",
      });

      const values = mockInsert.mock.calls.map((c) => c[2]?.[0]);
      expect(values).toContainEqual(
        expect.objectContaining({ email: "banned.person@example.com" }),
      );
      expect(values).toContainEqual(
        expect.objectContaining({ action: "hackathon.ban" }),
      );
    });

    it("refuses a bug tester banning or lifting", async () => {
      const caller = adminCaller({}, "bug_tester");

      await expect(
        caller.hackathon.banFromHackathons({ email: BANNED, reason: "Test" }),
      ).rejects.toThrow(/read-only/);
      await expect(
        caller.hackathon.liftHackathonBan({ email: BANNED }),
      ).rejects.toThrow(/read-only/);
    });

    it("refuses a non-staff account the ban list", async () => {
      await expect(participant(false).hackathon.listBans()).rejects.toThrow(
        /Admin access required/,
      );
    });
  });

  const liveHackathon = (overrides: Record<string, unknown> = {}) => ({
    id: HACK_A,
    name: "Hacklytics 2027",
    status: "open",
    isPublic: true,
    startDate: new Date(Date.now() + 7 * DAY),
    endDate: new Date(Date.now() + 9 * DAY),
    registrationDeadline: new Date(Date.now() + 5 * DAY),
    hackingStartTime: null,
    maxParticipants: 500,
    currentParticipants: 500,
    ...overrides,
  });

  // =====================================================================
  describe("Publishing: what an unannounced hackathon leaks", () => {
    // BUG: crud.list only filters on isPublic (which defaults to true), never
    // on status, so an admin's unsaved-to-the-world draft is browsable.
    it("does not serve draft hackathons to an anonymous browser", async () => {
      mockFindMany.mockReturnValue([
        liveHackathon({ status: "draft", name: "Secret Hacklytics 2028" }),
      ]);

      const res = await publicCaller().hackathon.list({ status: "draft" });

      expect(res).toHaveLength(0);
    });

    // BUG: crud.getById applies neither an isPublic nor a status predicate.
    it("hides an unpublished hackathon from an anonymous getById", async () => {
      mockFindFirst.mockImplementation((table: string) =>
        table === "hackathons"
          ? liveHackathon({ status: "draft", isPublic: false })
          : undefined,
      );

      await expect(
        publicCaller().hackathon.getById({ id: HACK_A }),
      ).rejects.toThrow(/not found/i);
    });

    // BUG: content.projects is a publicProcedure with no status filter, unlike
    // its sibling getPublicProjects which exists precisely to hide drafts.
    /**
     * getById enforced the draft rule on the hackathon row, but its public
     * children each queried by hackathonId with no such check — so anyone
     * holding the uuid could read an unannounced edition's full schedule,
     * gallery and results. NOT_FOUND rather than FORBIDDEN, because
     * confirming a hidden edition exists is most of the leak.
     */
    it("hides a draft edition's schedule, gallery and results from the public", async () => {
      mockFindFirst.mockImplementation((table: string) =>
        table === "hackathons" ? { id: HACK_A, status: "draft" } : undefined,
      );
      mockFindMany.mockReturnValue([]);

      const anon = publicCaller();

      await expect(
        anon.hackathon.getEvents({ hackathonId: HACK_A }),
      ).rejects.toThrow(/not found/i);
      await expect(
        anon.hackathon.projects({ hackathonId: HACK_A }),
      ).rejects.toThrow(/not found/i);
      await expect(
        anon.hackathon.getPublicProjects({ hackathonId: HACK_A }),
      ).rejects.toThrow(/not found/i);
      await expect(
        anon.hackathon.getResults({ hackathonId: HACK_A }),
      ).rejects.toThrow(/not found/i);
    });

    it("hides in-progress project drafts and their scores from rivals", async () => {
      // The gallery now refuses to serve a hackathon the caller cannot see, so
      // a visible one has to exist before the project filter is reached.
      mockFindFirst.mockImplementation((table: string) =>
        table === "hackathons" ? { id: HACK_A, status: "open" } : undefined,
      );
      mockFindMany.mockReturnValue([
        {
          id: PROJECT,
          hackathonId: HACK_A,
          status: "draft",
          githubUrl: "https://github.com/team/secret",
          score: 87,
          ranking: 1,
          team: { participants: [] },
        },
      ]);

      const res: any[] = await publicCaller().hackathon.projects({
        hackathonId: HACK_A,
      });

      expect(res.map((p) => p.status)).not.toContain("draft");
    });
  });

  // =====================================================================
  describe("Mass acceptance", () => {
    it("refuses to mass-accept into a hackathon that does not exist", async () => {
      const caller = adminCaller({ hackathons: undefined });

      await expect(
        caller.hackathon.sendMassAcceptanceEmails({
          hackathonId: HACK_B,
          participantIds: [PART_A1],
        }),
      ).rejects.toThrow(/Hackathon not found/);
    });

    // BUG: the recipient query is `inArray(id, participantIds)` with no
    // hackathonId predicate, while the status UPDATE is scoped by hackathonId.
    it("never emails an acceptance to someone registered for a different hackathon", async () => {
      const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
      // The real query matches on id alone, so a stale id from hackathon B
      // comes back in the result set.
      mockFindMany.mockReturnValue([
        { id: PART_A1, hackathonId: HACK_A, user: { email: "ada@example.com" } },
        { id: PART_B1, hackathonId: HACK_B, user: { email: "grace@example.com" } },
      ]);

      const res = await caller.hackathon.sendMassAcceptanceEmails({
        hackathonId: HACK_A,
        participantIds: [PART_A1, PART_B1],
      });

      const mailed = mockSendAcceptanceEmail.mock.calls.map((c) => c[0].email);
      expect(mailed).toEqual(["ada@example.com"]);
      // The B participant's row is never updated, so it must not be counted.
      expect(res.approved).toBe(1);
    });

    // BUG: `approved` is `participantIds.length`, not the number of rows the
    // scoped UPDATE actually touched.
    it("reports how many participants were really approved, not how many ids were pasted", async () => {
      const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
      mockFindMany.mockReturnValue([
        { id: PART_A1, hackathonId: HACK_A, user: { email: "ada@example.com" } },
        { id: PART_A2, hackathonId: HACK_A, user: { email: "alan@example.com" } },
      ]);

      const res = await caller.hackathon.sendMassAcceptanceEmails({
        hackathonId: HACK_A,
        // PART_B1 belongs to another hackathon; the UPDATE matches zero rows.
        participantIds: [PART_A1, PART_A2, PART_B1],
      });

      expect(res.approved).toBe(2);
    });

    /**
     * The recovery case. A mass send that died partway leaves everyone before
     * the failure point already emailed; re-running is the obvious next move,
     * and without reading the marker it congratulates them all again. An
     * acceptance email cannot be unsent.
     */
    it("does not email anyone who already received their acceptance", async () => {
      const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
      mockFindMany.mockReturnValue([
        {
          id: PART_A1,
          hackathonId: HACK_A,
          acceptanceEmailSentAt: new Date("2026-08-01"),
          user: { email: "ada@example.com" },
        },
        {
          id: PART_A2,
          hackathonId: HACK_A,
          acceptanceEmailSentAt: null,
          user: { email: "alan@example.com" },
        },
      ]);

      const res = await caller.hackathon.sendMassAcceptanceEmails({
        hackathonId: HACK_A,
        participantIds: [PART_A1, PART_A2],
      });

      const mailed = mockSendAcceptanceEmail.mock.calls.map((c) => c[0].email);
      expect(mailed).toEqual(["alan@example.com"]);
      expect(res).toMatchObject({ emailed: 1, alreadyEmailed: 1 });
      // Both are still approved — only the mail is skipped.
      expect(res.approved).toBe(2);
    });

    // Deliberately resending is still possible; it just is not the default.
    it("re-emails everyone when resend is asked for", async () => {
      const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
      mockFindMany.mockReturnValue([
        {
          id: PART_A1,
          hackathonId: HACK_A,
          acceptanceEmailSentAt: new Date("2026-08-01"),
          user: { email: "ada@example.com" },
        },
      ]);

      const res = await caller.hackathon.sendMassAcceptanceEmails({
        hackathonId: HACK_A,
        participantIds: [PART_A1],
        resend: true,
      });

      expect(res.emailed).toBe(1);
    });

    // A send that the provider rejected must not be reported as delivered:
    // "sent to 500" when 0 arrived gives the organiser no reason to look again.
    it("counts emails that actually left, separately from approvals", async () => {
      const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
      mockFindMany.mockReturnValue([
        { id: PART_A1, hackathonId: HACK_A, user: { email: "ada@example.com" } },
        { id: PART_A2, hackathonId: HACK_A, user: { email: "alan@example.com" } },
      ]);
      mockSendAcceptanceEmail.mockRejectedValueOnce(
        new Error("450 mailbox unavailable"),
      );
      const logged = vi.spyOn(console, "error").mockImplementation(() => {});

      const res = await caller.hackathon.sendMassAcceptanceEmails({
        hackathonId: HACK_A,
        participantIds: [PART_A1, PART_A2],
      });

      expect(logged).toHaveBeenCalled();
      logged.mockRestore();
      expect(res.approved).toBe(2);
      expect(res.emailed).toBe(1);
      expect(res.failedEmails).toEqual(["ada@example.com"]);
    });

    /**
     * Gmail's quota is per account and per day: once it is spent, every send
     * after it fails the same way. Carrying on only burns attempts and, worse,
     * used to list hundreds of good addresses as undeliverable. The run stops,
     * says so, and stamps nobody it did not reach, so a retry an hour later
     * mails exactly them.
     */
    describe("when the mail account is out of quota", () => {
      const quota = () =>
        Object.assign(new Error("Mail command failed: 550-5.4.5 Daily user sending quota exceeded."), {
          code: "EENVELOPE",
          command: "MAIL FROM",
          responseCode: 550,
          response: "550-5.4.5 Daily user sending quota exceeded.",
        });
      const people = (count: number) =>
        Array.from({ length: count }, (_, i) => ({
          id: `33333333-3333-4333-8333-${String(i).padStart(12, "0")}`,
          hackathonId: HACK_A,
          acceptanceEmailSentAt: null,
          user: { email: `hacker${i}@example.com` },
        }));
      // clearAllMocks keeps an implementation, and a send that always rejects
      // would carry into every test after these.
      afterEach(() => mockSendAcceptanceEmail.mockReset());
      const stamps = () =>
        mockUpdate.mock.calls.filter(
          (c) => c[2][0] && "acceptanceEmailSentAt" in c[2][0],
        );

      it("stops starting sends, reports it, and stamps only who was mailed", async () => {
        // One connection, so "the rest" is deterministic: with five, five sends
        // are already in flight when the first one fails.
        vi.stubEnv("EMAIL_MAX_CONNECTIONS", "1");
        try {
          const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
          const rows = people(12);
          mockFindMany.mockReturnValue(rows);
          mockSendAcceptanceEmail
            .mockResolvedValueOnce(undefined)
            .mockRejectedValue(quota());

          const res = await caller.hackathon.sendMassAcceptanceEmails({
            hackathonId: HACK_A,
            participantIds: rows.map((row) => row.id),
          });

          // The second send hit the quota; the other ten were never tried.
          expect(mockSendAcceptanceEmail).toHaveBeenCalledTimes(2);
          expect(res).toMatchObject({
            limited: true,
            approved: 12,
            emailed: 1,
            notEmailed: 11,
            failedEmails: [],
          });
          expect(res.message).toMatch(/email limit/i);
          // Only the one who got their mail is marked as mailed.
          expect(stamps()).toHaveLength(1);
        } finally {
          vi.unstubAllEnvs();
        }
      });

      it("does not call a quota error a bad address", async () => {
        const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
        const rows = people(3);
        mockFindMany.mockReturnValue(rows);
        mockSendAcceptanceEmail.mockRejectedValue(quota());

        const res = await caller.hackathon.sendMassAcceptanceEmails({
          hackathonId: HACK_A,
          participantIds: rows.map((row) => row.id),
        });

        expect(res.limited).toBe(true);
        expect(res.failedEmails).toEqual([]);
        expect(res.emailed).toBe(0);
        expect(stamps()).toHaveLength(0);
      });

      it("carries on past an address the server refuses for itself", async () => {
        vi.stubEnv("EMAIL_MAX_CONNECTIONS", "1");
        const logged = vi.spyOn(console, "error").mockImplementation(() => {});
        try {
          const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
          const rows = people(3);
          mockFindMany.mockReturnValue(rows);
          mockSendAcceptanceEmail.mockRejectedValueOnce(
            Object.assign(new Error("Recipient command failed"), {
              code: "EENVELOPE",
              command: "RCPT TO",
              responseCode: 550,
              response: "550 5.1.1 The email account that you tried to reach does not exist",
            }),
          );

          const res = await caller.hackathon.sendMassAcceptanceEmails({
            hackathonId: HACK_A,
            participantIds: rows.map((row) => row.id),
          });

          expect(mockSendAcceptanceEmail).toHaveBeenCalledTimes(3);
          expect(res).toMatchObject({
            limited: false,
            emailed: 2,
            failedEmails: ["hacker0@example.com"],
          });
        } finally {
          vi.unstubAllEnvs();
          logged.mockRestore();
        }
      });
    });

    // A resend mid-event with "select all" includes people already in the
    // room. Accepting them again would undo check-in, which submitting needs.
    it("leaves checked-in participants alone, even on resend", async () => {
      const caller = adminCaller({ hackathons: { name: "Hacklytics 2027" } });
      mockFindMany.mockReturnValue([
        {
          id: PART_A1,
          hackathonId: HACK_A,
          registrationStatus: "checked_in",
          user: { email: "ada@example.com" },
        },
        {
          id: PART_A2,
          hackathonId: HACK_A,
          registrationStatus: "pending",
          user: { email: "alan@example.com" },
        },
      ]);

      const res = await caller.hackathon.sendMassAcceptanceEmails({
        hackathonId: HACK_A,
        participantIds: [PART_A1, PART_A2],
        resend: true,
      });

      expect(res.approved).toBe(1);
      expect(res.emailed).toBe(1);
      expect(mockSendAcceptanceEmail).toHaveBeenCalledTimes(1);
      expect(mockSendAcceptanceEmail).toHaveBeenCalledWith(
        expect.objectContaining({ email: "alan@example.com" }),
      );
    });
  });

  // =====================================================================
  describe("Participant status transitions", () => {
    it("refuses to restatus a participant belonging to another hackathon", async () => {
      const caller = adminCaller({ hackathonParticipants: undefined });

      await expect(
        caller.hackathon.updateParticipantStatus({
          hackathonId: HACK_A,
          participantId: PART_B1,
          status: "approved",
        }),
      ).rejects.toThrow(/Participant not found/);
    });

    // BUG: hackathonParticipants.checkedInAt is never written by any code path,
    // so the admin attendees table renders a permanently blank column.
    it("records when a participant was checked in", async () => {
      const caller = adminCaller({
        hackathonParticipants: {
          id: PART_A1,
          hackathonId: HACK_A,
          registrationStatus: "approved",
        },
      });

      await caller.hackathon.updateParticipantStatus({
        hackathonId: HACK_A,
        participantId: PART_A1,
        status: "checked_in",
      });

      const participantWrite = mockUpdate.mock.calls.find(
        (c) => c[1][0] === hackathonParticipants,
      );
      expect(participantWrite?.[2][0].checkedInAt).toBeInstanceOf(Date);
    });

    /**
     * Reported by review on #325.
     *
     * Submitting a project now requires `checked_in`, which makes it an
     * authorisation state rather than a note about who turned up. Setting it on
     * somebody still pending would hand them the whole event with no review
     * having happened — and the attendees screen offers "Select all N
     * matching", so one wrong click could do it to every applicant at once.
     */
    it("refuses to check in an applicant who has not been accepted", async () => {
      const caller = adminCaller({
        hackathonParticipants: {
          id: PART_A1,
          hackathonId: HACK_A,
          registrationStatus: "pending",
        },
      });

      await expect(
        caller.hackathon.updateParticipantStatus({
          hackathonId: HACK_A,
          participantId: PART_A1,
          status: "checked_in",
        }),
      ).rejects.toMatchObject({ code: "CONFLICT" });

      expect(
        mockUpdate.mock.calls.find((c) => c[1][0] === hackathonParticipants),
      ).toBeUndefined();
    });

    it("names the remedy rather than just refusing", async () => {
      const caller = adminCaller({
        hackathonParticipants: {
          id: PART_A1,
          hackathonId: HACK_A,
          registrationStatus: "rejected",
        },
      });

      await expect(
        caller.hackathon.updateParticipantStatus({
          hackathonId: HACK_A,
          participantId: PART_A1,
          status: "checked_in",
        }),
      ).rejects.toThrow(/Accept them first/i);
    });

    // Re-scanning somebody already inside is ordinary, not a transition.
    it("allows checking in somebody already checked in", async () => {
      const caller = adminCaller({
        hackathonParticipants: {
          id: PART_A1,
          hackathonId: HACK_A,
          registrationStatus: "checked_in",
          checkedInAt: new Date(),
        },
      });

      await expect(
        caller.hackathon.updateParticipantStatus({
          hackathonId: HACK_A,
          participantId: PART_A1,
          status: "checked_in",
        }),
      ).resolves.toMatchObject({ success: true });
    });

    // Seats are counted from the participant rows, so rejecting one frees the
    // seat by changing that row alone; no stored counter on the hackathon is
    // written.
    it("frees a seat when an admin rejects a registration without writing a counter", async () => {
      const caller = adminCaller({
        hackathonParticipants: {
          id: PART_A1,
          hackathonId: HACK_A,
          registrationStatus: "pending",
        },
        hackathons: liveHackathon(),
      });

      await caller.hackathon.updateParticipantStatus({
        hackathonId: HACK_A,
        participantId: PART_A1,
        status: "rejected",
      });

      const capacityWrite = mockUpdate.mock.calls.find(
        (c) => c[1][0] === hackathons,
      );
      expect(capacityWrite).toBeUndefined();
      expect(
        mockUpdate.mock.calls.some((c) => c[1][0] === hackathonParticipants),
      ).toBe(true);
    });
  });

  // =====================================================================
  describe("Badge scanning at the door", () => {
    const scanCtx = () =>
      adminCaller({
        hackathonParticipants: {
          id: PART_A1,
          hackathonId: HACK_A,
          registrationStatus: "approved",
          user: { name: "Ada Lovelace", email: "ada@example.com" },
        },
        hackathonEvents: {
          id: EVENT_A,
          hackathonId: HACK_A,
          name: "Lunch",
          startTime: new Date(Date.now() - HOUR),
          endTime: new Date(Date.now() + HOUR),
        },
        hackathonEventAttendees: undefined,
      });

    /**
     * The scan IS the check-in.
     *
     * `checked_in` had no writer anywhere: this procedure recorded attendance
     * for one event and left the roster alone, and no screen ever passed the
     * status to updateParticipantStatus. Harmless while the status was only a
     * label — but submitting a project now requires it, so an unreachable
     * status meant NOBODY could submit for the whole event, and the error told
     * them to do the very thing they had just done. Found by an adversarial
     * review pass after #325 merged.
     */
    it("promotes an approved participant to checked_in on their first scan", async () => {
      const caller = scanCtx();

      const res = await caller.hackathon.scanParticipantPass({
        hackathonId: HACK_A,
        eventId: EVENT_A,
        participantId: PART_A1,
      });

      expect(res.checkedIn).toBe(true);
      const rosterWrite = mockUpdate.mock.calls.find(
        (c) => c[1][0] === hackathonParticipants,
      );
      expect(rosterWrite?.[2][0]).toMatchObject({
        registrationStatus: "checked_in",
      });
      expect(rosterWrite?.[2][0].checkedInAt).toBeInstanceOf(Date);
    });

    /**
     * The arrival time must keep pointing at when they arrived rather than at
     * their most recent meal, and re-promoting somebody already inside is a
     * write the door does not need to make.
     */
    it("does not restamp somebody already checked in", async () => {
      const arrived = new Date(Date.now() - 3 * HOUR);
      const caller = adminCaller({
        hackathonParticipants: {
          id: PART_A1,
          hackathonId: HACK_A,
          registrationStatus: "checked_in",
          checkedInAt: arrived,
          user: { name: "Ada Lovelace", email: "ada@example.com" },
        },
        hackathonEvents: {
          id: EVENT_A,
          hackathonId: HACK_A,
          name: "Lunch",
          startTime: new Date(Date.now() - HOUR),
          endTime: new Date(Date.now() + HOUR),
        },
        hackathonEventAttendees: undefined,
      });

      // A compare-and-set on `approved` matches no row for somebody already
      // checked in; the mock cannot work that out on its own.
      mockUpdate.mockReturnValue([]);

      const res = await caller.hackathon.scanParticipantPass({
        hackathonId: HACK_A,
        eventId: EVENT_A,
        participantId: PART_A1,
      });

      // What must not happen is the arrival time moving.
      expect(res.checkedIn).toBe(false);
      const rosterWrite = mockUpdate.mock.calls.find(
        (c) => c[1][0] === hackathonParticipants,
      );
      expect(rosterWrite?.[2][0]).not.toHaveProperty("checkedInAt");
    });

    /**
     * Reported by review on #327. The status was read at the top of the
     * procedure and the write went out by id alone, so an organiser rejecting
     * somebody between the two would have that decision overwritten — handing
     * submission rights back to a person who had just been removed.
     */
    it("does not overwrite a status changed since the scan began", async () => {
      const caller = scanCtx();
      // The compare-and-set matches no row, exactly as it would if the status
      // had moved on between the read and the write.
      mockUpdate.mockReturnValue([]);

      const res = await caller.hackathon.scanParticipantPass({
        hackathonId: HACK_A,
        eventId: EVENT_A,
        participantId: PART_A1,
      });

      expect(res.checkedIn).toBe(false);
      const rosterWrite = mockUpdate.mock.calls.find(
        (c) => c[1][0] === hackathonParticipants,
      );
      // The guard has to be in the WHERE, not only in the earlier read.
      expect(JSON.stringify(rosterWrite?.[3])).toContain("approved");
    });

    // BUG: the duplicate guard is a findFirst followed by an unguarded insert.
    // uniqueIndex('event_attendee_event_participant_idx') turns the losing racer's scan into a
    // raw 23505 -> INTERNAL_SERVER_ERROR instead of the friendly CONFLICT.
    it("tells the volunteer 'already checked in' when two scanners race", async () => {
      const caller = scanCtx();
      mockInsert.mockImplementation(() => {
        const err: any = new Error(
          'duplicate key value violates unique constraint "event_attendee_event_participant_idx"',
        );
        err.code = "23505";
        throw err;
      });

      await expect(
        caller.hackathon.scanParticipantPass({
          hackathonId: HACK_A,
          eventId: EVENT_A,
          participantId: PART_A1,
        }),
      ).rejects.toThrow(/already checked into/);
    });

    it("records a pass scan as a scan", async () => {
      const caller = scanCtx();

      await caller.hackathon.scanParticipantPass({
        hackathonId: HACK_A,
        eventId: EVENT_A,
        participantId: PART_A1,
      });

      const attendance = mockInsert.mock.calls.find(
        (c) => c[1][0] === hackathonEventAttendees,
      );
      expect(attendance?.[2][0]).toMatchObject({ method: "scan" });
    });

    // The desk for a hacker with no phone. It is the scan's check-in, made by
    // hand: same attendance row, same promotion, but recorded as manual and
    // audited, since no pass was read to vouch for the person.
    describe("Desk admit for a hacker without a phone", () => {
      const admitInput = {
        hackathonId: HACK_A,
        eventId: EVENT_A,
        participantId: PART_A1,
      };

      const accepted = {
        id: PART_A1,
        hackathonId: HACK_A,
        registrationStatus: "approved",
        user: { name: "Ada Lovelace", email: "ada@example.com" },
      };
      const lunch = {
        id: EVENT_A,
        hackathonId: HACK_A,
        name: "Lunch",
        startTime: new Date(Date.now() - HOUR),
        endTime: new Date(Date.now() + HOUR),
      };

      it("checks an approved hacker in by id, as a manual check-in", async () => {
        const caller = adminCaller({
          hackathonParticipants: accepted,
          hackathonEvents: lunch,
          hackathonEventAttendees: undefined,
        });

        const res = await caller.hackathon.admit(admitInput);

        expect(res).toMatchObject({
          checkedIn: true,
          name: "Ada Lovelace",
          eventName: "Lunch",
        });
        const attendance = mockInsert.mock.calls.find(
          (c) => c[1][0] === hackathonEventAttendees,
        );
        expect(attendance?.[2][0]).toMatchObject({
          participantId: PART_A1,
          method: "manual",
          checkedInById: ADMIN_USER,
        });
        const rosterWrite = mockUpdate.mock.calls.find(
          (c) => c[1][0] === hackathonParticipants,
        );
        expect(rosterWrite?.[2][0]).toMatchObject({
          registrationStatus: "checked_in",
        });
        expect(rosterWrite?.[2][0].checkedInAt).toBeInstanceOf(Date);
      });

      it("leaves a trail of who admitted whom", async () => {
        const caller = adminCaller({
          hackathonParticipants: accepted,
          hackathonEvents: lunch,
          hackathonEventAttendees: undefined,
        });

        await caller.hackathon.admit(admitInput);

        const values = mockInsert.mock.calls.map((c) => c[2]?.[0]);
        expect(values).toContainEqual(
          expect.objectContaining({
            userId: ADMIN_USER,
            action: "hackathon.admit",
            resourceId: PART_A1,
          }),
        );
      });

      it("is open to a volunteer, who works the desk", async () => {
        const caller = adminCaller(
          {
            hackathonParticipants: accepted,
            hackathonEvents: lunch,
            hackathonEventAttendees: undefined,
          },
          "volunteer",
        );

        await expect(caller.hackathon.admit(admitInput)).resolves.toMatchObject({
          checkedIn: true,
        });
      });

      it("refuses somebody who has not been accepted", async () => {
        const caller = adminCaller({
          hackathonParticipants: { ...accepted, registrationStatus: "pending" },
        });

        await expect(caller.hackathon.admit(admitInput)).rejects.toThrow(
          /not accepted/,
        );
        expect(mockUpdate).not.toHaveBeenCalled();
      });

      it("refuses an event that has already ended", async () => {
        const caller = adminCaller({
          hackathonParticipants: accepted,
          hackathonEvents: { ...lunch, endTime: new Date(Date.now() - HOUR) },
        });

        await expect(caller.hackathon.admit(admitInput)).rejects.toThrow(
          /already ended/,
        );
      });

      it("will not admit the same person into the event twice", async () => {
        const caller = adminCaller({
          hackathonParticipants: accepted,
          hackathonEvents: lunch,
          hackathonEventAttendees: { id: "already" },
        });

        await expect(caller.hackathon.admit(admitInput)).rejects.toThrow(
          /already checked into/,
        );
        expect(mockUpdate).not.toHaveBeenCalled();
      });

      it("refuses a bug tester", async () => {
        const caller = adminCaller({}, "bug_tester");

        await expect(caller.hackathon.admit(admitInput)).rejects.toThrow(
          /read-only/,
        );
      });
    });
  });

  // =====================================================================
  // Organisers' rules for bad actors: nobody is in two events that run at the
  // same time, or in two within 30 minutes. They live in recordEventAttendance,
  // so every way of writing attendance is held to them.
  describe("Event check-in rules", () => {
    const MINUTE = 60 * 1000;

    const person = {
      id: PART_A1,
      hackathonId: HACK_A,
      registrationStatus: "checked_in",
      firstName: "Ada",
      lastName: "Lovelace",
      user: { name: "Ada Lovelace", email: "ada@example.com" },
    };
    const fireside = {
      id: EVENT_A,
      hackathonId: HACK_A,
      name: "Full Sail Fireside",
      type: "sponsor_session",
      points: 10,
      selfCheckIn: true,
      startTime: new Date(Date.now() - HOUR),
      endTime: new Date(Date.now() + HOUR),
    };

    // A check-in for another event, as the attendance read returns it.
    const earlier = (event: Record<string, unknown>, minutesAgo: number) => ({
      event: {
        id: "99999999-9999-4999-8999-999999999999",
        name: "BNY Workshop",
        type: "workshop",
        startTime: new Date(Date.now() - 5 * HOUR),
        endTime: new Date(Date.now() - 4 * HOUR),
        ...event,
      },
      checkedInAt: new Date(Date.now() - minutesAgo * MINUTE),
    });

    // The hacker's own session, past the ban gate, with the event live.
    const hackerCaller = () => {
      mockFindFirst.mockImplementation((table: string) => {
        if (table === "users") return { email: "ada@example.com" };
        if (table === "hackathonParticipants") return person;
        if (table === "hackathonEvents") return fireside;
        return undefined;
      });
      return appRouter.createCaller(createMockCtx("rules-hacker"));
    };

    const attendanceWrites = () =>
      mockInsert.mock.calls.filter((c) => c[1][0] === hackathonEventAttendees);

    // Each refused attempt leaves a flag for organisers; the values are the
    // third element of the mock's recorded call.
    const flagWrites = () =>
      mockInsert.mock.calls.filter((c) => c[1][0] === hackathonCheckInFlags);

    // The event the fixtures' earlier check-ins are for.
    const BNY = "99999999-9999-4999-8999-999999999999";

    it("refuses a code check-in into an event that overlaps one already attended", async () => {
      const caller = hackerCaller();
      mockEarlierAttendance.mockReturnValue([
        earlier(
          {
            startTime: new Date(Date.now() - 30 * MINUTE),
            endTime: new Date(Date.now() + 30 * MINUTE),
          },
          20,
        ),
      ]);

      await expect(
        caller.points.me.checkIn({ hackathonId: HACK_A, code: "ABC234" }),
      ).rejects.toMatchObject({
        code: "FORBIDDEN",
        message:
          "You're already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. You can check into one event at a time.",
      });
      expect(attendanceWrites()).toHaveLength(0);
    });

    it("lets a code check-in through when nothing overlaps and the last was long ago", async () => {
      const caller = hackerCaller();
      mockEarlierAttendance.mockReturnValue([earlier({}, 120)]);

      await expect(
        caller.points.me.checkIn({ hackathonId: HACK_A, code: "ABC234" }),
      ).resolves.toMatchObject({ eventName: "Full Sail Fireside" });
      expect(attendanceWrites()).toHaveLength(1);
    });

    it("refuses a pass scan within 30 minutes of the last check-in", async () => {
      const caller = adminCaller({
        hackathonParticipants: { ...person, registrationStatus: "approved" },
        hackathonEvents: fireside,
        hackathonEventAttendees: undefined,
      });
      mockEarlierAttendance.mockReturnValue([earlier({}, 10)]);

      await expect(
        caller.hackathon.scanParticipantPass({
          hackathonId: HACK_A,
          eventId: EVENT_A,
          participantId: PART_A1,
        }),
      ).rejects.toMatchObject({
        code: "FORBIDDEN",
        message:
          "Ada Lovelace checked into BNY Workshop 10 minutes ago. Event check-ins have to be at least 30 minutes apart. If that was a mistake, remove them from BNY Workshop first.",
      });
      // The whole scan rolls back: no attendance, and no arrival either.
      expect(attendanceWrites()).toHaveLength(0);
      expect(mockUpdate).not.toHaveBeenCalled();
    });

    it("refuses a manual check-in into an event that overlaps one already attended", async () => {
      const caller = adminCaller({
        hackathonParticipants: person,
        hackathonEvents: fireside,
      });
      mockEarlierAttendance.mockReturnValue([
        earlier(
          {
            startTime: new Date(Date.now() - 30 * MINUTE),
            endTime: new Date(Date.now() + 30 * MINUTE),
          },
          45,
        ),
      ]);

      await expect(
        caller.hackathon.manualEventCheckIn({
          hackathonId: HACK_A,
          eventId: EVENT_A,
          participantId: PART_A1,
        }),
      ).rejects.toMatchObject({
        code: "FORBIDDEN",
        message:
          "Ada Lovelace is already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. If that was a mistake, remove them from BNY Workshop first.",
      });
      expect(attendanceWrites()).toHaveLength(0);
    });

    describe("flags for organisers", () => {
      const overlapping = () =>
        earlier(
          {
            startTime: new Date(Date.now() - 30 * MINUTE),
            endTime: new Date(Date.now() + 30 * MINUTE),
          },
          20,
        );

      it("records a refused code check-in against the hacker", async () => {
        const caller = hackerCaller();
        mockEarlierAttendance.mockReturnValue([overlapping()]);

        await expect(
          caller.points.me.checkIn({ hackathonId: HACK_A, code: "ABC234" }),
        ).rejects.toMatchObject({ code: "FORBIDDEN" });

        expect(flagWrites()).toHaveLength(1);
        expect(flagWrites()[0]![2][0]).toEqual({
          hackathonId: HACK_A,
          participantId: PART_A1,
          eventId: EVENT_A,
          conflictEventId: BNY,
          rule: "overlap",
          method: "code",
          attemptedById: "rules-hacker",
          attempts: 1,
          createdAt: expect.any(Date),
          lastAttemptAt: expect.any(Date),
        });
      });

      it("records a refused pass scan, with the staff member who scanned", async () => {
        const caller = adminCaller({
          hackathonParticipants: { ...person, registrationStatus: "approved" },
          hackathonEvents: fireside,
          hackathonEventAttendees: undefined,
        });
        mockEarlierAttendance.mockReturnValue([earlier({}, 10)]);

        await expect(
          caller.hackathon.scanParticipantPass({
            hackathonId: HACK_A,
            eventId: EVENT_A,
            participantId: PART_A1,
          }),
        ).rejects.toMatchObject({ code: "FORBIDDEN" });

        expect(flagWrites()).toHaveLength(1);
        expect(flagWrites()[0]![2][0]).toMatchObject({
          hackathonId: HACK_A,
          participantId: PART_A1,
          eventId: EVENT_A,
          conflictEventId: BNY,
          rule: "too_soon",
          method: "scan",
          attemptedById: ADMIN_USER,
        });
      });

      it("records a refused manual check-in", async () => {
        const caller = adminCaller({
          hackathonParticipants: person,
          hackathonEvents: fireside,
        });
        mockEarlierAttendance.mockReturnValue([overlapping()]);

        await expect(
          caller.hackathon.manualEventCheckIn({
            hackathonId: HACK_A,
            eventId: EVENT_A,
            participantId: PART_A1,
          }),
        ).rejects.toMatchObject({ code: "FORBIDDEN" });

        expect(flagWrites()).toHaveLength(1);
        expect(flagWrites()[0]![2][0]).toMatchObject({
          participantId: PART_A1,
          rule: "overlap",
          method: "manual",
          attemptedById: ADMIN_USER,
        });
      });

      it("records nothing for a check-in that goes through", async () => {
        mockEarlierAttendance.mockReturnValue([earlier({}, 120)]);

        await hackerCaller().points.me.checkIn({
          hackathonId: HACK_A,
          code: "ABC234",
        });
        await adminCaller({
          hackathonParticipants: person,
          hackathonEvents: fireside,
        }).hackathon.manualEventCheckIn({
          hackathonId: HACK_A,
          eventId: EVENT_A,
          participantId: PART_A1,
        });

        expect(attendanceWrites()).toHaveLength(2);
        expect(flagWrites()).toHaveLength(0);
      });

      it("records nothing for a duplicate scan", async () => {
        const caller = adminCaller({
          hackathonParticipants: { ...person, registrationStatus: "approved" },
          hackathonEvents: fireside,
          hackathonEventAttendees: { id: "already" },
        });

        await expect(
          caller.hackathon.scanParticipantPass({
            hackathonId: HACK_A,
            eventId: EVENT_A,
            participantId: PART_A1,
          }),
        ).rejects.toMatchObject({ code: "CONFLICT" });

        expect(flagWrites()).toHaveLength(0);
      });

      it("gives the hacker the same refusal when the flag cannot be written", async () => {
        const consoleError = vi
          .spyOn(console, "error")
          .mockImplementation(() => undefined);
        const caller = hackerCaller();
        mockEarlierAttendance.mockReturnValue([overlapping()]);
        mockInsert.mockImplementation((_op, [table]) => {
          if (table === hackathonCheckInFlags) throw new Error("db is down");
          return [{}];
        });

        await expect(
          caller.points.me.checkIn({ hackathonId: HACK_A, code: "ABC234" }),
        ).rejects.toMatchObject({
          code: "FORBIDDEN",
          message:
            "You're already checked into BNY Workshop, which runs at the same time as Full Sail Fireside. You can check into one event at a time.",
        });
        expect(consoleError).toHaveBeenCalled();
        consoleError.mockRestore();
      });

      it("keeps the flag out of what the hacker is sent", async () => {
        const caller = hackerCaller();
        mockEarlierAttendance.mockReturnValue([overlapping()]);

        const error: any = await caller.points.me
          .checkIn({ hackathonId: HACK_A, code: "ABC234" })
          .catch((e: unknown) => e);

        // The record rides on the error server side only; the formatter is what
        // builds the response.
        const response = JSON.stringify(
          errorFormatter({
            shape: {
              message: error.message,
              code: -32003,
              data: {
                code: "FORBIDDEN",
                httpStatus: 403,
                path: "points.me.checkIn",
              },
            },
            error,
          }),
        );
        expect(response).not.toContain(PART_A1);
        expect(response).not.toContain(BNY);
        expect(response).not.toContain("CheckInRuleBreak");
        expect(response).not.toContain("conflictEventId");
      });
    });

    it("does not hold a meal to the rules", async () => {
      const caller = adminCaller({
        hackathonParticipants: person,
        hackathonEvents: { ...fireside, name: "Dinner", type: "meal" },
      });
      mockEarlierAttendance.mockReturnValue([
        earlier(
          {
            startTime: new Date(Date.now() - 30 * MINUTE),
            endTime: new Date(Date.now() + 30 * MINUTE),
          },
          5,
        ),
      ]);

      await expect(
        caller.hackathon.manualEventCheckIn({
          hackathonId: HACK_A,
          eventId: EVENT_A,
          participantId: PART_A1,
        }),
      ).resolves.toMatchObject({ eventName: "Dinner" });
      expect(attendanceWrites()).toHaveLength(1);
    });
  });

  // =====================================================================
  describe("Chasing unconfirmed seats", () => {
    const whereOf = () => mockFindMany.mock.calls[0]?.[1]?.where;
    const UNCONFIRMED = {
      hackathonId: HACK_A,
      AND: [
        { registrationStatus: "approved" },
        { attendanceConfirmedAt: { isNull: true } },
      ],
    };

    it("narrows the roster to accepted hackers who have not said they are coming", async () => {
      const caller = adminCaller();

      await caller.hackathon.adminGetAttendees({
        hackathonId: HACK_A,
        unconfirmedOnly: true,
      });

      expect(whereOf()).toEqual(UNCONFIRMED);
    });

    it("does not filter on confirmation unless asked", async () => {
      const caller = adminCaller();

      await caller.hackathon.adminGetAttendees({ hackathonId: HACK_A });

      expect(whereOf()).toEqual({ hackathonId: HACK_A });
    });

    it("applies the same filter to the export, so the file matches the list", async () => {
      const caller = adminCaller();

      await caller.hackathon.exportAttendees({
        hackathonId: HACK_A,
        unconfirmedOnly: true,
      });

      expect(whereOf()).toEqual(UNCONFIRMED);
    });
  });

  // =====================================================================
  describe("Editing a hackathon after it exists", () => {
    it("rejects a partial update that would end the hackathon before it starts", async () => {
      const caller = adminCaller({ hackathons: liveHackathon() });

      await expect(
        caller.hackathon.update({
          id: HACK_A,
          // endDate stays at +9d, so a start at +10d is impossible.
          startDate: new Date(Date.now() + 10 * DAY),
        }),
      ).rejects.toThrow(/End date must be after start date/);
    });

    // INTENTIONAL, not a bug: create() refines registrationDeadline <= startDate,
    // but update() deliberately does not re-check it. Organisers reopen
    // registration mid-event to admit walk-ins, so an admin must be able to push
    // the deadline past the start date. This test pins that behaviour so nobody
    // "fixes" it back into a validation error.
    it("lets an admin reopen registration after the event has started, for walk-ins", async () => {
      const caller = adminCaller({ hackathons: liveHackathon() });
      mockUpdate.mockReturnValue([{ id: HACK_A }]);

      await expect(
        caller.hackathon.update({
          id: HACK_A,
          registrationDeadline: new Date(Date.now() + 8 * DAY),
        }),
      ).resolves.toBeDefined();
    });

    /**
     * `undefined` means leave alone, `null` means clear. Without the
     * distinction a track list that was once set could never be emptied — the
     * edit form would send `[]`, zod would drop it, and the stale value would
     * keep routing judges at projects nobody entered for it.
     */
    it("clears a field sent as null and leaves omitted ones alone", async () => {
      const caller = adminCaller({ hackathons: liveHackathon() });
      mockUpdate.mockReturnValue([{ id: HACK_A }]);

      await caller.hackathon.update({
        id: HACK_A,
        tracks: null,
        rules: null,
      });

      const written = mockUpdate.mock.calls.at(-1)?.[2]?.[0];
      expect(written).toMatchObject({ tracks: null, rules: null });
      // theme was never sent, so it must not appear in the UPDATE at all.
      expect(written).not.toHaveProperty("theme");
    });

    // The edit form sends null for a blank deadline or cap. Before these were
    // nullable, blanking either field silently kept the old value.
    it("clears the registration deadline and the cap when sent null", async () => {
      const caller = adminCaller({ hackathons: liveHackathon() });
      mockUpdate.mockReturnValue([{ id: HACK_A }]);

      await caller.hackathon.update({
        id: HACK_A,
        registrationDeadline: null,
        maxParticipants: null,
      });

      expect(mockUpdate.mock.calls.at(-1)?.[2]?.[0]).toMatchObject({
        registrationDeadline: null,
        maxParticipants: null,
      });
    });

    it("stores the tracks it was given", async () => {
      const caller = adminCaller({ hackathons: liveHackathon() });
      mockUpdate.mockReturnValue([{ id: HACK_A }]);

      await caller.hackathon.update({
        id: HACK_A,
        tracks: ["AI", "Healthcare"],
      });

      expect(mockUpdate.mock.calls.at(-1)?.[2]?.[0]).toMatchObject({
        tracks: ["AI", "Healthcare"],
      });
    });

    // Every child table cascades off this row, so reporting success for an id
    // that matched nothing hides a delete that never happened.
    it("refuses to delete a hackathon id that does not exist", async () => {
      // super_admin: deleting an edition is deliberately the narrowest gate
      // in the product.
      const caller = adminCaller({ hackathons: undefined }, "super_admin");
      // RETURNING names the rows the statement itself removed; against an id
      // that matches nothing that is the empty set.
      mockDelete.mockReturnValue([]);

      await expect(
        caller.hackathon.delete({
          hackathonId: HACK_B,
          confirmName: "Hacklytics 2027",
        }),
      ).rejects.toThrow(/not found/i);
    });

    /**
     * The audit trail must never be the reason an organiser's action fails.
     * A delete that succeeded and went unrecorded is bad; a delete refused
     * because the logging table was busy is worse, and from the outside it is
     * indistinguishable from the guard doing its job.
     */
    it("still deletes when the audit write fails", async () => {
      const caller = adminCaller(
        { hackathons: { id: HACK_A, name: "Hacklytics 2027" } },
        "super_admin",
      );
      mockDelete.mockReturnValue([{ id: HACK_A }]);
      mockInsert.mockImplementation(() => {
        throw new Error("audit_logs unavailable");
      });
      const logged = vi.spyOn(console, "error").mockImplementation(() => {});

      await expect(
        caller.hackathon.delete({
          hackathonId: HACK_A,
          confirmName: "Hacklytics 2027",
        }),
      ).resolves.toMatchObject({ success: true });

      expect(logged).toHaveBeenCalled();
      logged.mockRestore();
    });

    // Eleven tables cascade off this row. A click-through confirm is one stray
    // Enter key; the name has to be typed and has to match.
    it("refuses to delete when the typed name does not match", async () => {
      const caller = adminCaller(
        { hackathons: { id: HACK_A, name: "Hacklytics 2027" } },
        "super_admin",
      );

      await expect(
        caller.hackathon.delete({
          hackathonId: HACK_A,
          confirmName: "hacklytics 2026",
        }),
      ).rejects.toThrow(/exact name/i);

      expect(mockDelete).not.toHaveBeenCalled();
    });
  });

  // =====================================================================
  describe("Schedule editing", () => {
    it("refuses to create an event that ends before it starts", async () => {
      const caller = adminCaller({ hackathons: liveHackathon() });

      await expect(
        caller.hackathon.createEvent({
          hackathonId: HACK_A,
          name: "Closing Ceremony",
          type: "ceremony",
          location: "Klaus 1443",
          startTime: new Date(Date.now() + 8 * DAY),
          endTime: new Date(Date.now() + 8 * DAY - HOUR),
        }),
      ).rejects.toThrow(/End time must be after start time/);
    });

    it("refuses to edit an event that does not exist", async () => {
      const caller = adminCaller({ hackathonEvents: undefined });

      await expect(
        caller.hackathon.updateEvent({
          eventId: EVENT_A,
          location: "Klaus 2443",
        }),
      ).rejects.toThrow(/Event not found/);
    });

    // BUG: createEvent refines endTime > startTime but updateEvent has no
    // refine and no merged re-check, so a lone startTime can jump past the
    // stored endTime and invert the schedule ordering.
    it("refuses to move an event's start past its stored end time", async () => {
      const caller = adminCaller({
        hackathonEvents: {
          id: EVENT_A,
          hackathonId: HACK_A,
          name: "Closing Ceremony",
          startTime: new Date("2027-02-14T09:00:00Z"),
          endTime: new Date("2027-02-14T18:00:00Z"),
        },
      });
      mockUpdate.mockReturnValue([{ id: EVENT_A }]);

      await expect(
        caller.hackathon.updateEvent({
          eventId: EVENT_A,
          startTime: new Date("2027-02-14T23:00:00Z"),
        }),
      ).rejects.toThrow(/End time must be after start time/);
    });
  });

  // =====================================================================
  describe("Authoring hackathon copy", () => {
    const createInput = (description: string) => ({
      name: "Hacklytics 2027",
      description,
      startDate: new Date(Date.now() + 7 * DAY),
      endDate: new Date(Date.now() + 9 * DAY),
    });

    it("accepts an ordinary description", async () => {
      const caller = adminCaller();
      mockInsert.mockReturnValue([{ id: HACK_A, name: "Hacklytics 2027" }]);

      const res = await caller.hackathon.create(
        createInput("Two days of data science hacking on campus."),
      );
      expect(res).toMatchObject({ id: HACK_A });
    });

    // BUG: sanitizeInput throws a bare BAD_REQUEST "Invalid input" whenever
    // hasInjectionPattern matches, and its SQL-keyword pattern matches ordinary
    // English ("Select ... from ...", "Create ... from ..."). The sanitized
    // string is then discarded, so this is pure false-positive rejection.
    it("accepts prose that happens to contain SQL keywords", async () => {
      const caller = adminCaller();
      mockInsert.mockReturnValue([{ id: HACK_A, name: "Hacklytics 2027" }]);

      const res = await caller.hackathon.create(
        createInput("Select a track from the list below to get started."),
      );
      expect(res).toMatchObject({ id: HACK_A });
    });

    // Stripping markup instead of refusing it silently truncated free text at
    // the first "<": an HTML parser reads "<threshold" as an open tag and drops
    // the rest of the value. Angle brackets in prose have to survive verbatim.
    it.each([
      "Picks the class where loss<threshold, then retrains.",
      "Uses C++ templates like vector<int> and map<string,int>.",
      "Scoring is a<b for the tiebreak.",
    ])("stores %j exactly as written", async (description) => {
      const caller = adminCaller();
      mockInsert.mockReturnValue([{ id: HACK_A, name: "Hacklytics 2027" }]);

      await caller.hackathon.create(createInput(description));

      const values = mockInsert.mock.calls[0]?.[2]?.[0];
      expect(values.description).toBe(description);
    });

    it("refuses a description carrying executable markup", async () => {
      const caller = adminCaller();
      mockInsert.mockReturnValue([{ id: HACK_A }]);

      await expect(
        caller.hackathon.create(
          createInput("<script>alert(1)</script>Nice event"),
        ),
      ).rejects.toThrow(/not allowed/i);
      expect(mockInsert).not.toHaveBeenCalled();
    });
  });

  // =====================================================================
  describe("Admin roster safety", () => {
    it("refuses to let a plain admin change another admin's role", async () => {
      const caller = adminCaller({}, "admin");

      await expect(
        caller.admin.update({ adminId: ADMIN_ROW, role: "moderator" }),
      ).rejects.toThrow(/Super admin access required/);
    });

    it("refuses to let a super admin deactivate their own account", async () => {
      const caller = adminCaller({}, "super_admin");
      mockUpdate.mockReturnValue([{ id: ADMIN_ROW }]);

      await expect(
        caller.admin.update({ adminId: ADMIN_ROW, isActive: false }),
      ).rejects.toThrow(/Cannot deactivate your own admin account/);
    });

    it("refuses to let a super admin change their own role", async () => {
      const caller = adminCaller({}, "super_admin");
      mockFindMany.mockReturnValue([
        adminRow("super_admin"),
        { id: "other_admin_row", role: "super_admin", isActive: true },
      ]);
      mockUpdate.mockReturnValue([{ id: ADMIN_ROW, role: "moderator" }]);

      await expect(
        caller.admin.update({ adminId: ADMIN_ROW, role: "moderator" }),
      ).rejects.toThrow(/Cannot change your own role/);
      expect(mockUpdate).not.toHaveBeenCalled();
    });

    // BUG: the only self-protection is on isActive===false. Demoting your own
    // row is allowed and there is no "last super admin" invariant, so the org
    // can be locked out of admin management with no in-app recovery.
    it("refuses to let the last super admin demote themselves", async () => {
      const caller = adminCaller({}, "super_admin");
      mockFindMany.mockReturnValue([adminRow("super_admin")]);
      mockUpdate.mockReturnValue([{ id: ADMIN_ROW, role: "moderator" }]);

      await expect(
        caller.admin.update({ adminId: ADMIN_ROW, role: "moderator" }),
      ).rejects.toThrow(/super admin/i);
    });

    // Ending the term now removes a super admin as surely as demoting them,
    // and one whose term already ended cannot step in.
    it("refuses to end the last live super admin's term", async () => {
      const caller = adminCaller({}, "super_admin");
      mockFindMany.mockReturnValue([
        adminRow("super_admin"),
        {
          id: "other_admin_row",
          role: "super_admin",
          isActive: true,
          expiresAt: new Date("2020-01-01"),
        },
      ]);

      await expect(
        caller.admin.update({
          adminId: ADMIN_ROW,
          expiresAt: new Date("2020-06-01"),
        }),
      ).rejects.toThrow(/last super admin/i);
    });

    // The check-in desk is staffed by volunteers, and a plain admin can get
    // one a scanner login without waiting on a super admin. Every other role
    // is still a super admin's to give.
    describe("Staffing the check-in desk", () => {
      const VOLUNTEER_USER = "volunteer_user";
      const TARGET_ROW = "77777777-7777-4777-8777-777777777772";

      /**
       * The caller's own admins row first, then the row being changed — or
       * nobody, for a first grant. The gate reads the caller before anything.
       */
      const asRole = (role: string, target?: Record<string, unknown> | null) => {
        let reads = 0;
        mockFindFirst.mockImplementation((table: string) => {
          if (table === "users") return { id: VOLUNTEER_USER };
          if (table !== "admins") return undefined;
          reads += 1;
          if (reads === 1) return adminRow(role);
          if (target === null) return undefined;
          return {
            id: TARGET_ROW,
            userId: VOLUNTEER_USER,
            role: "volunteer",
            isActive: true,
            ...target,
          };
        });
        return appRouter.createCaller(createMockCtx(ADMIN_USER));
      };

      const written = () => mockInsert.mock.calls.map((c) => c[2]?.[0]);

      it("lets a plain admin grant the volunteer role", async () => {
        const caller = asRole("admin", null);
        mockInsert.mockReturnValue([{ id: TARGET_ROW, role: "volunteer" }]);

        await expect(
          caller.admin.create({ userId: VOLUNTEER_USER, role: "volunteer" }),
        ).resolves.toMatchObject({ role: "volunteer" });
        expect(written()).toContainEqual(
          expect.objectContaining({ userId: VOLUNTEER_USER, role: "volunteer" }),
        );
      });

      it("records who granted the role", async () => {
        const caller = asRole("admin", null);
        mockInsert.mockReturnValue([{ id: TARGET_ROW, role: "volunteer" }]);

        await caller.admin.create({ userId: VOLUNTEER_USER, role: "volunteer" });

        expect(written()).toContainEqual(
          expect.objectContaining({
            userId: ADMIN_USER,
            action: "admin.create",
            resourceId: VOLUNTEER_USER,
          }),
        );
      });

      it.each(["admin", "moderator", "super_admin", "bug_tester"] as const)(
        "refuses a plain admin granting %s",
        async (role) => {
          const caller = asRole("admin", null);

          await expect(
            caller.admin.create({ userId: VOLUNTEER_USER, role }),
          ).rejects.toThrow(/Super admin access required/);
          expect(mockInsert).not.toHaveBeenCalled();
        },
      );

      it("still lets a super admin grant any role", async () => {
        const caller = asRole("super_admin", null);
        mockInsert.mockReturnValue([{ id: TARGET_ROW, role: "admin" }]);

        await expect(
          caller.admin.create({ userId: VOLUNTEER_USER, role: "admin" }),
        ).resolves.toBeDefined();
      });

      it("refuses a plain admin handing a volunteer permissions", async () => {
        const caller = asRole("admin", null);

        await expect(
          caller.admin.create({
            userId: VOLUNTEER_USER,
            role: "volunteer",
            permissions: ["everything"],
          }),
        ).rejects.toThrow(/Super admin access required/);
        expect(mockInsert).not.toHaveBeenCalled();
      });

      it("refuses a bug tester granting anything", async () => {
        const caller = asRole("bug_tester", null);

        await expect(
          caller.admin.create({ userId: VOLUNTEER_USER, role: "volunteer" }),
        ).rejects.toThrow(/read-only/);
      });

      it("lets a plain admin revoke a volunteer", async () => {
        const caller = asRole("admin");
        mockUpdate.mockReturnValue([
          { id: TARGET_ROW, role: "volunteer", isActive: false },
        ]);

        await expect(
          caller.admin.update({ adminId: TARGET_ROW, isActive: false }),
        ).resolves.toMatchObject({ isActive: false });
        expect(written()).toContainEqual(
          expect.objectContaining({
            userId: ADMIN_USER,
            action: "admin.update",
            resourceId: VOLUNTEER_USER,
          }),
        );
      });

      it("lets a plain admin delete a volunteer", async () => {
        const caller = asRole("admin");

        await expect(
          caller.admin.remove({ adminId: TARGET_ROW }),
        ).resolves.toEqual({ success: true });
        expect(mockDelete).toHaveBeenCalled();
        expect(written()).toContainEqual(
          expect.objectContaining({ action: "admin.remove" }),
        );
      });

      it("refuses a plain admin promoting a volunteer", async () => {
        const caller = asRole("admin");

        await expect(
          caller.admin.update({ adminId: TARGET_ROW, role: "admin" }),
        ).rejects.toThrow(/Super admin access required/);
        expect(mockUpdate).not.toHaveBeenCalled();
      });

      // Granting "volunteer" over a row that holds another role is a demotion.
      // It must not be a way past the rule for revoking one.
      it.each(["admin", "moderator", "super_admin"])(
        "refuses a plain admin demoting, deactivating or deleting a %s",
        async (held) => {
          const caller = asRole("admin", { role: held });

          await expect(
            caller.admin.update({ adminId: TARGET_ROW, role: "volunteer" }),
          ).rejects.toThrow(/Super admin access required/);
          await expect(
            caller.admin.update({ adminId: TARGET_ROW, isActive: false }),
          ).rejects.toThrow(/Super admin access required/);
          await expect(
            caller.admin.remove({ adminId: TARGET_ROW }),
          ).rejects.toThrow(/Super admin access required/);
          expect(mockUpdate).not.toHaveBeenCalled();
          expect(mockDelete).not.toHaveBeenCalled();
        },
      );

      it("lets a plain admin look up who they are about to add", async () => {
        const caller = asRole("admin");

        await expect(
          caller.admin.findUserByEmail({ email: "someone@gatech.edu" }),
        ).resolves.toBeDefined();
      });
    });
  });

  // =====================================================================
  describe("Day-of dashboard", () => {
    it("counts today's hackathon badge scans apart from club door check-ins", async () => {
      const caller = adminCaller({}, "admin");
      mockCount.mockImplementation((t: string) =>
        t === "hackathonEventAttendees" ? 7 : t === "eventCheckIns" ? 2 : 0,
      );

      const res = await caller.admin.analyticsOverview();

      expect(res.badgeScansToday).toBe(7);
      expect(res.doorCheckinsToday).toBe(2);
      expect(res.checkinsToday).toBe(9);
    });
  });
});
