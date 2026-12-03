import { describe, it, expect, vi, beforeEach } from "vitest";
import { testCaller } from "./_caller";
import { cache } from "../middleware/cache";
import { hackathonInterest } from "@query/db";

/**
 * The interest list for an announced-but-not-open edition.
 *
 * The rules worth pinning down are the ones about WHICH editions accept
 * interest: a draft must be indistinguishable from a made-up id, and an edition
 * that has actually opened must send people to register rather than quietly
 * taking a second, weaker signal.
 */

const mockFindFirst = vi.fn();
const mockInsert = vi.fn();
const mockDelete = vi.fn();
const mockUpdate = vi.fn();
const mockSelectRows = vi.fn(() => [] as unknown[]);
const mockSendRegistrationOpen = vi.fn();

vi.mock("@query/auth/email", () => ({
  sendRegistrationOpenEmail: (...args: unknown[]) =>
    mockSendRegistrationOpen(...args),
}));

vi.mock("@query/db", async () => {
  const { updateStub, deleteStub, bootcampWorkshopColumns, eventColumns } = await import("./_fake-db");
  const selectChain = () => {
    const node: any = {
      from: () => node,
      innerJoin: () => node,
      where: () => node,
      orderBy: () => node,
      limit: () => Promise.resolve(mockSelectRows()),
      then: (ok: any, err: any) => Promise.resolve(mockSelectRows()).then(ok, err),
    };
    return node;
  };

  const table = (name: string) => ({
    findFirst: (...args: any[]) => mockFindFirst(name, ...args),
    findMany: async () => [],
  });

  return {
    db: {
      query: {
        admins: table("admins"),
        users: table("users"),
        hackathons: table("hackathons"),
        hackathonInterest: table("hackathonInterest"),
        members: table("members"),
        projectLeaders: table("projectLeaders"),
        judges: table("judges"),
      },
      select: selectChain,
      insert: (...insertArgs: any[]) => ({
        values: (...valArgs: any[]) => {
          const val = mockInsert("insert", insertArgs, valArgs);
          return Object.assign(Promise.resolve(val), {
            returning: vi.fn().mockResolvedValue(val),
            onConflictDoUpdate: (...conflictArgs: any[]) => {
              mockInsert("conflict", insertArgs, conflictArgs);
              return Object.assign(Promise.resolve(val), {
                returning: vi.fn().mockResolvedValue(val),
              });
            },
          });
        },
      }),
      delete: deleteStub((...a) => mockDelete(...a)),
      update: updateStub((...a) => mockUpdate(...a)),
    },
    admins: { userId: "user_id", isActive: "is_active", role: "role" },
    users: { id: "id", name: "name", email: "email" },
    hackathons: {
      id: "id",
      status: "status",
      isPublic: "is_public",
      startDate: "start_date",
    },
    bootcampWorkshops: bootcampWorkshopColumns,
    events: eventColumns,
    members: { userId: "user_id", hackathonId: "hackathon_id" },
    projectLeaders: { userId: "user_id", isActive: "is_active" },
    judges: { userId: "user_id", isActive: "is_active" },
    hackathonInterest: {
      id: "id",
      hackathonId: "hackathon_id",
      userId: "user_id",
      school: "school",
      country: "country",
      graduationYear: "graduation_year",
      experience: "experience",
      createdAt: "created_at",
    },
  };
});

import { db } from "@query/db";

const HACK = "22222222-2222-4222-8222-222222222222";
const VISITOR = "user_visitor";
const ADMIN = "user_admin";

const callerFor = (userId?: string) => testCaller(db, userId);

/**
 * Deliberately a made-up edition. Real names, dates and themes belong in the
 * database, not in a fixture in a public repository — an unannounced event
 * should not be readable from the test suite before it is announced.
 */
const announced = (overrides: Record<string, any> = {}) => ({
  id: HACK,
  name: "Example Hackathon",
  description: "A placeholder edition used only by this suite.",
  location: "Somewhere",
  startDate: new Date("2099-01-02T09:00:00Z"),
  endDate: new Date("2099-01-04T21:00:00Z"),
  theme: "Example Theme",
  websiteUrl: "https://example.com",
  status: "announced",
  isPublic: true,
  ...overrides,
});

const lookups = (opts: {
  hackathon?: Record<string, any>;
  interest?: Record<string, any>;
  isAdmin?: boolean;
}) => {
  mockFindFirst.mockImplementation((tableName: string) => {
    if (tableName === "hackathons") return opts.hackathon;
    if (tableName === "hackathonInterest") return opts.interest;
    if (tableName === "admins")
      return opts.isAdmin ? { id: "ad_1", role: "admin", isActive: true } : undefined;
    return undefined;
  });
};

describe("Hackathon interest list", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    mockFindFirst.mockReset();
    mockInsert.mockReset().mockReturnValue([]);
    mockDelete.mockReset().mockReturnValue([]);
    mockUpdate.mockReset().mockReturnValue([]);
    mockSelectRows.mockReset().mockReturnValue([]);
    mockSendRegistrationOpen.mockReset().mockResolvedValue(undefined);
    cache.clear();
  });

  describe("1. The announced edition", () => {
    it("is readable without signing in", async () => {
      // A signed-out stranger is the whole audience for this page.
      lookups({ hackathon: announced() });

      const res = await callerFor().hackathon.getUpcoming();
      expect(res?.name).toBe("Example Hackathon");
      expect(res?.theme).toBe("Example Theme");
    });

    it("answers null when nothing is announced", async () => {
      lookups({ hackathon: undefined });
      await expect(callerFor().hackathon.getUpcoming()).resolves.toBeNull();
    });

    /**
     * /hacklytics is the only public entrance to the hackathon — the 2027
     * site's single CTA and the navbar both land there. Filtering to
     * `announced` alone meant the page went blank the moment registration
     * opened, which is the moment it matters most.
     */
    it("still renders once registration opens, and says so", async () => {
      lookups({ hackathon: announced({ status: "open" }) });

      const res = await callerFor().hackathon.getUpcoming();
      expect(res?.name).toBe("Example Hackathon");
      expect(res?.registrationOpen).toBe(true);
    });

    it("reports an announced edition as not yet open", async () => {
      lookups({ hackathon: announced() });

      const res = await callerFor().hackathon.getUpcoming();
      expect(res?.registrationOpen).toBe(false);
    });

    /**
     * `register` refuses any status but `open`, so reporting a running event
     * as open put a Register button on the funnel that failed for everybody
     * who pressed it. The page still renders — it just stops advertising.
     */
    it("stops advertising registration once the event is under way", async () => {
      lookups({ hackathon: announced({ status: "in_progress" }) });

      const res = await callerFor().hackathon.getUpcoming();
      expect(res?.name).toBe("Example Hackathon");
      expect(res?.registrationOpen).toBe(false);
    });

    /** `register` refuses a passed deadline too, so the CTA has to agree. */
    it("stops advertising registration once the deadline has passed", async () => {
      lookups({
        hackathon: announced({
          status: "open",
          registrationDeadline: new Date(Date.now() - 60_000),
        }),
      });

      const res = await callerFor().hackathon.getUpcoming();
      expect(res?.registrationOpen).toBe(false);
    });

    it("still advertises while the deadline is in the future", async () => {
      lookups({
        hackathon: announced({
          status: "open",
          registrationDeadline: new Date(Date.now() + 60_000),
        }),
      });

      const res = await callerFor().hackathon.getUpcoming();
      expect(res?.registrationOpen).toBe(true);
    });

    /**
     * The page has to resolve after the event too, so a registered hacker lands
     * on something that points at their results instead of "Nothing announced
     * yet". A finished edition only stands in when none is ahead of it.
     */
    it("falls back to the finished edition once nothing is ahead of it", async () => {
      // The first lookup (editions ahead) finds nothing; the second does.
      let editionLookups = 0;
      mockFindFirst.mockImplementation((tableName: string) => {
        if (tableName !== "hackathons") return undefined;
        editionLookups += 1;
        return editionLookups === 1
          ? undefined
          : announced({ status: "completed" });
      });

      const res = await callerFor().hackathon.getUpcoming();
      expect(res?.name).toBe("Example Hackathon");
      expect(res?.status).toBe("completed");
      expect(res?.registrationOpen).toBe(false);
    });

    it("prefers an edition that is ahead over a finished one", async () => {
      lookups({ hackathon: announced({ status: "open" }) });

      const res = await callerFor().hackathon.getUpcoming();
      expect(res?.status).toBe("open");
      // Answered by the first lookup; the finished-edition fallback never ran.
      expect(
        mockFindFirst.mock.calls.filter(([name]) => name === "hackathons"),
      ).toHaveLength(1);
    });
  });

  describe("5. Telling the list registration opened", () => {
    /**
     * The list exists for this one moment and nothing sent it — the runbook
     * told organisers to hand-compose an announcement instead.
     */
    /**
     * Claimed with one atomic update before anything is sent: two overlapping
     * requests would otherwise both select the same pending rows and both mail
     * them.
     */
    it("claims, emails everyone pending, and marks each one as it goes", async () => {
      lookups({ hackathon: announced({ status: "open" }), isAdmin: true });
      mockUpdate.mockReturnValueOnce([{ id: "int_1" }, { id: "int_2" }]);
      mockSelectRows
        // The claim's own subquery is built (and this mock's `limit` resolves
        // eagerly) before the recipient lookup runs.
        .mockReturnValueOnce([])
        .mockReturnValueOnce([
          { id: "int_1", email: "ada@example.com" },
          { id: "int_2", email: "grace@example.com" },
        ])
        .mockReturnValue([{ count: 0 }]);

      const res = await callerFor(ADMIN).hackathon.notifyRegistrationOpen({
        hackathonId: HACK,
      });

      expect(res).toMatchObject({ sent: 2, done: true });
      expect(mockSendRegistrationOpen).toHaveBeenCalledTimes(2);
      // One claim, then one marker per recipient — a marker written once at the
      // end would leave a closed tab re-mailing everyone already reached.
      expect(mockUpdate).toHaveBeenCalledTimes(3);
      expect(
        mockUpdate.mock.calls[0]![2][0].registrationOpenEmailClaimedAt,
      ).toBeInstanceOf(Date);
      expect(
        mockUpdate.mock.calls[1]![2][0].registrationOpenEmailSentAt,
      ).toBeInstanceOf(Date);
    });

    // The URL becomes the email button's href, so a script or data scheme would
    // ship a clickable payload to every interested hacker.
    it.each([
      "javascript:alert(1)",
      "javascript://x.test/%0Aalert(1)",
      "data:text/html,x",
      "mailto:a@b.test",
    ])(
      "refuses a %s registerUrl before sending anything",
      async (registerUrl) => {
        lookups({ hackathon: announced({ status: "open" }), isAdmin: true });
        await expect(
          callerFor(ADMIN).hackathon.notifyRegistrationOpen({
            hackathonId: HACK,
            registerUrl,
          }),
        ).rejects.toMatchObject({ code: "BAD_REQUEST" });
        expect(mockSendRegistrationOpen).not.toHaveBeenCalled();
      },
    );

    // Everyone who acts on the mail would land on a closed registration page.
    it("refuses while registration is still closed", async () => {
      lookups({ hackathon: announced({ status: "announced" }), isAdmin: true });

      await expect(
        callerFor(ADMIN).hackathon.notifyRegistrationOpen({
          hackathonId: HACK,
        }),
      ).rejects.toMatchObject({ code: "BAD_REQUEST" });
      expect(mockSendRegistrationOpen).not.toHaveBeenCalled();
    });

    // Out of quota is the account, not the address: marking them failed would
    // drop the whole list from every later send.
    it("stops at the mail quota, marks no one failed, and releases the claim", async () => {
      vi.stubEnv("EMAIL_MAX_CONNECTIONS", "1");
      try {
        lookups({ hackathon: announced({ status: "open" }), isAdmin: true });
        mockUpdate.mockReturnValueOnce([{ id: "int_1" }, { id: "int_2" }]);
        mockSelectRows
          .mockReturnValueOnce([])
          .mockReturnValueOnce([
            { id: "int_1", email: "ada@example.com" },
            { id: "int_2", email: "grace@example.com" },
          ])
          .mockReturnValue([{ count: 2 }]);
        mockSendRegistrationOpen.mockRejectedValueOnce(
          Object.assign(new Error("Mail command failed"), {
            command: "MAIL FROM",
            responseCode: 550,
            response: "550-5.4.5 Daily user sending quota exceeded.",
          }),
        );

        const res = await callerFor(ADMIN).hackathon.notifyRegistrationOpen({
          hackathonId: HACK,
        });

        expect(mockSendRegistrationOpen).toHaveBeenCalledTimes(1);
        expect(res).toMatchObject({
          limited: true,
          sent: 0,
          failed: [],
          remaining: 2,
          done: false,
        });
        const written = mockUpdate.mock.calls.slice(1).map((c) => c[2][0]);
        expect(
          written.some((row) => "registrationOpenEmailFailedAt" in row),
        ).toBe(false);
        expect(written).toContainEqual({
          registrationOpenEmailClaimedAt: null,
        });
      } finally {
        vi.unstubAllEnvs();
      }
    });

    // A rejected address must not stop the rest of the batch, and must not be
    // marked as sent — otherwise it is silently never retried.
    /**
     * A rejected address is marked failed rather than left pending: left
     * pending it is retried on every batch and the send can never report
     * itself finished.
     */
    it("keeps going when one address is rejected, and records the failure", async () => {
      lookups({ hackathon: announced({ status: "open" }), isAdmin: true });
      mockUpdate.mockReturnValueOnce([{ id: "int_1" }, { id: "int_2" }]);
      mockSelectRows
        .mockReturnValueOnce([])
        .mockReturnValueOnce([
          { id: "int_1", email: "bounces@example.com" },
          { id: "int_2", email: "grace@example.com" },
        ])
        .mockReturnValue([{ count: 0 }]);
      mockSendRegistrationOpen.mockRejectedValueOnce(new Error("550 rejected"));
      const logged = vi.spyOn(console, "error").mockImplementation(() => {});

      const res = await callerFor(ADMIN).hackathon.notifyRegistrationOpen({
        hackathonId: HACK,
      });

      expect(logged).toHaveBeenCalled();
      logged.mockRestore();
      expect(res.sent).toBe(1);
      expect(res.failed).toEqual(["bounces@example.com"]);
      const written = mockUpdate.mock.calls.slice(1).map((c) => c[2][0]);
      expect(
        written.some((row) => "registrationOpenEmailFailedAt" in row),
      ).toBe(true);
      expect(written.some((row) => "registrationOpenEmailSentAt" in row)).toBe(
        true,
      );
    });

    it("is refused to a caller who is not an admin", async () => {
      lookups({ hackathon: announced({ status: "open" }), isAdmin: false });

      await expect(
        callerFor(VISITOR).hackathon.notifyRegistrationOpen({
          hackathonId: HACK,
        }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });
  });

  describe("2. Which editions take interest", () => {
    it("hides a draft edition behind NOT_FOUND", async () => {
      // Confirming a draft exists would leak that staff are planning something.
      lookups({ hackathon: announced({ status: "draft" }) });

      await expect(
        callerFor(VISITOR).hackathon.registerInterest({ hackathonId: HACK }),
      ).rejects.toMatchObject({ code: "NOT_FOUND" });
      expect(mockInsert).not.toHaveBeenCalled();
    });

    it("hides a non-public edition the same way", async () => {
      lookups({ hackathon: announced({ isPublic: false }) });

      await expect(
        callerFor(VISITOR).hackathon.registerInterest({ hackathonId: HACK }),
      ).rejects.toMatchObject({ code: "NOT_FOUND" });
    });

    it("sends people to register once the edition is open", async () => {
      // Taking interest here would collect a weaker signal from somebody who
      // could have had an actual place.
      lookups({ hackathon: announced({ status: "open" }) });

      await expect(
        callerFor(VISITOR).hackathon.registerInterest({ hackathonId: HACK }),
      ).rejects.toMatchObject({
        code: "BAD_REQUEST",
        message: expect.stringContaining("Registration is open"),
      });
    });

    it("refuses once the edition is over", async () => {
      lookups({ hackathon: announced({ status: "completed" }) });

      await expect(
        callerFor(VISITOR).hackathon.registerInterest({ hackathonId: HACK }),
      ).rejects.toMatchObject({ code: "BAD_REQUEST" });
    });

    it("requires signing in", async () => {
      lookups({ hackathon: announced() });

      await expect(
        callerFor().hackathon.registerInterest({ hackathonId: HACK }),
      ).rejects.toMatchObject({ code: "UNAUTHORIZED" });
    });
  });

  describe("3. Joining and leaving", () => {
    it("upserts, so a second submit edits one entry", async () => {
      lookups({ hackathon: announced() });

      const res = await callerFor(VISITOR).hackathon.registerInterest({
        hackathonId: HACK,
        school: "Georgia Institute of Technology",
        country: "United States",
        graduationYear: 2029,
        experience: "first",
      });

      expect(res.onList).toBe(true);
      const [insert] = mockInsert.mock.calls;
      expect(insert![2][0]).toMatchObject({
        hackathonId: HACK,
        userId: VISITOR,
        school: "Georgia Institute of Technology",
        country: "United States",
        graduationYear: 2029,
        experience: "first",
      });
      // The unique index is what makes a double submit safe, so the write has
      // to actually name it rather than relying on the earlier read.
      const conflict = mockInsert.mock.calls.find((c) => c[0] === "conflict");
      expect(conflict).toBeDefined();
    });

    it("stores a blank answer as null rather than an empty string", async () => {
      lookups({ hackathon: announced() });

      await callerFor(VISITOR).hackathon.registerInterest({
        hackathonId: HACK,
        school: "",
        country: "",
      });

      const [insert] = mockInsert.mock.calls;
      expect(insert![2][0].school).toBeNull();
      expect(insert![2][0].country).toBeNull();
      expect(insert![2][0].graduationYear).toBeNull();
    });

    it("lets somebody leave the list", async () => {
      lookups({ hackathon: announced() });

      const res = await callerFor(VISITOR).hackathon.withdrawInterest({
        hackathonId: HACK,
      });

      expect(res.onList).toBe(false);
      expect(mockDelete.mock.calls[0]![1][0]).toBe(hackathonInterest);
    });

    it("makes leaving twice a no-op rather than an error", async () => {
      lookups({ hackathon: announced() });
      mockDelete.mockReturnValue([]);

      await expect(
        callerFor(VISITOR).hackathon.withdrawInterest({ hackathonId: HACK }),
      ).resolves.toEqual({ onList: false });
    });
  });

  describe("4. The list itself", () => {
    it("is refused to a caller who is not an admin", async () => {
      lookups({ hackathon: announced(), isAdmin: false });

      await expect(
        callerFor(VISITOR).hackathon.listInterest({ hackathonId: HACK }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });

    it("is returned to an admin", async () => {
      lookups({ hackathon: announced(), isAdmin: true });
      mockSelectRows.mockReturnValue([
        { userId: VISITOR, email: "ada@example.com", school: null },
      ]);

      const rows = await callerFor(ADMIN).hackathon.listInterest({
        hackathonId: HACK,
      });
      expect(rows).toHaveLength(1);
      // Read through the join rather than a stored copy, so somebody who
      // changes their address stays reachable.
      expect(rows[0]!.email).toBe("ada@example.com");
    });

    it("counts this edition's interest rows for staff", async () => {
      lookups({ hackathon: announced(), isAdmin: true });
      mockSelectRows.mockReturnValue([{ count: 34 }]);

      await expect(
        callerFor(ADMIN).hackathon.interestCount({ hackathonId: HACK }),
      ).resolves.toBe(34);
    });

    it("hides the count from a caller who is not staff", async () => {
      lookups({ hackathon: announced(), isAdmin: false });

      await expect(
        callerFor(VISITOR).hackathon.interestCount({ hackathonId: HACK }),
      ).rejects.toMatchObject({ code: "FORBIDDEN" });
    });
  });
});
