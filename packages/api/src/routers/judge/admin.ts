import { z } from "zod";
import { TRPCError } from "@trpc/server";
import { createTRPCRouter } from "../../trpc";
import {
  judges,
  judgeAssignments,
  judgeInterest,
} from "@query/db";
import { eq, and, sql, desc } from "drizzle-orm";
import { isAdmin, isSuperAdmin } from "../../middleware/procedures";
import { recordAdminAction } from "../../middleware/audit";
import {
  checkInJudge,
  closeJudgeSeats,
  undoJudgeCheckIn,
} from "../../services/judging/check-in";
import { CacheKeys, invalidatePortalContext } from "../../middleware/cache";
import { portalOrigin } from "../../services/judging/claims";
import { syncDiscordRoles } from "../../services/discord";
import type { DrizzleDB } from "@query/db";
import { badRequest, notFound } from "../errors";

// The organiser's side of the judge roster: who applied, who is approved, and
// adding or removing someone. Judging itself lives in routers/judging.
export const judgeAdminRouter = createTRPCRouter({
  // Judges, optionally scoped to one hackathon. A judges row belongs to exactly
  // one edition.
  list: isAdmin
    .input(
      z
        .object({ hackathonId: z.string().uuid().optional() })
        .optional(),
    )
    .query(async ({ ctx, input }) => {
      const allJudges = await (ctx.db as DrizzleDB).query.judges.findMany({
        // {} is "no filter"; rc.6 throws on undefined.
        where: input?.hackathonId ? { hackathonId: input.hackathonId } : {},
        with: {
          user: {
            columns: {
              id: true,
              name: true,
              email: true,
              image: true,
            },
          },
          assignments: {
            with: {
              hackathon: {
                columns: {
                  id: true,
                  name: true,
                },
              },
            },
          },
        },
        orderBy: (judges, { desc }) => [desc(judges.createdAt)],
      });

      return allJudges;
    }),

  // Adds a judge directly — a sponsor or a walk-in — rather than waiting for
  // them to apply. By email, because that is what an organiser has; the
  // person needs an account, which signing in once creates.
  create: isAdmin
    .input(
      z
        .object({
          userId: z.string().min(1).max(255).optional(),
          email: z.string().trim().email().max(255).optional(),
          hackathonId: z.string().uuid(),
          name: z.string().max(255).optional(),
        })
        .refine((input) => !!input.userId || !!input.email, {
          message: "Give the judge's email address.",
          path: ["email"],
        }),
    )
    .mutation(async ({ ctx, input }) => {
      const user = await (ctx.db as DrizzleDB).query.users.findFirst({
        where: input.userId
          ? { id: input.userId }
          : {
              RAW: (table, { sql }) =>
                sql`lower(${table.email}) = lower(${input.email!})`,
            },
      });

      if (!user) {
        throw new TRPCError({
          code: "NOT_FOUND",
          message: input.userId
            ? "User not found"
            : "No account uses that email. Ask them to sign in to the portal once, then add them.",
        });
      }

      const existing = await (ctx.db as DrizzleDB).query.judges.findFirst({
        where: { userId: user.id, hackathonId: input.hackathonId },
      });

      if (existing) {
        throw badRequest("User is already a judge for this hackathon");
      }

      const result = await (ctx.db as DrizzleDB)
        .insert(judges)
        .values({
          userId: user.id,
          hackathonId: input.hackathonId,
          name: input.name || user.name,
          email: user.email,
          isActive: true, // Manually created judges are active by default
        })
        .returning();

      // Same as approval: the role lookup and the sidebar both cache, so the
      // new judge would otherwise wait out a 5-minute TTL for the Judge tab.
      ctx.cache.deletePattern(`${CacheKeys.judge(user.id)}*`);
      invalidatePortalContext(user.id);

      // Someone already linked to Discord gets the judge role without linking
      // again.
      await syncDiscordRoles(ctx.db as DrizzleDB, user.id);

      // There was no application, so nothing else tells them they are a judge.
      // Its own copy rather than the approval's. Best-effort: a mail failure
      // must not undo a judge already in the database.
      if (user.email) {
        try {
          const hackathon = await (
            ctx.db as DrizzleDB
          ).query.hackathons.findFirst({
            where: { id: input.hackathonId },
            columns: { name: true },
          });

          const { sendJudgeAddedEmail } = await import("@query/auth/email");
          await sendJudgeAddedEmail({
            email: user.email,
            hackathonName: hackathon?.name ?? "the hackathon",
            host: portalOrigin(),
          });
        } catch (error) {
          // Deliberate operational logging: the judge stands and this is the only
          // record that the notice did not go out.
          // oxlint-disable-next-line no-console
          console.error(
            `[Email Service] Judge added notice failed for user ${user.id}:`,
            error,
          );
        }
      }

      return result[0];
    }),

  setActive: isAdmin
    .input(
      z.object({
        judgeId: z.string().uuid(),
        isActive: z.boolean(),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      // Read first, because `.returning()` hands back the row as it now is — the
      // approval email has to know whether this click was the transition.
      const before = await (ctx.db as DrizzleDB).query.judges.findFirst({
        where: { id: input.judgeId },
        columns: { isActive: true, checkedInAt: true, checkedInById: true },
      });

      // Taking approval away takes the check-in with it: a judge approved again
      // later has to be seen at the desk again, and the stamp would otherwise
      // wait there to be inherited.
      const [updated] = await (ctx.db as DrizzleDB)
        .update(judges)
        .set(
          input.isActive
            ? { isActive: true }
            : { isActive: false, checkedInAt: null, checkedInById: null },
        )
        .where(eq(judges.id, input.judgeId))
        .returning({
          userId: judges.userId,
          hackathonId: judges.hackathonId,
          email: judges.email,
        });

      if (!updated) {
        throw notFound("Judge not found");
      }

      if (!input.isActive) {
        await closeJudgeSeats(ctx.db as DrizzleDB, updated);
        if (before?.checkedInAt) {
          await recordAdminAction(ctx.db as DrizzleDB, {
            userId: ctx.userId,
            action: "judge.undoCheckIn",
            resourceId: input.judgeId,
            metadata: {
              hackathonId: updated.hackathonId,
              reason: "deactivated",
              previousCheckedInById: before.checkedInById,
              previousCheckedInAt: before.checkedInAt.toISOString(),
            },
          });
        }
      }

      // Keeps the application's own status column honest. judges.isActive is
      // what every judging gate reads; this column only mirrors it.
      await (ctx.db as DrizzleDB)
        .update(judgeAssignments)
        .set({ status: input.isActive ? "approved" : "pending" })
        .where(
          and(
            eq(judgeAssignments.judgeId, input.judgeId),
            eq(judgeAssignments.hackathonId, updated.hackathonId),
          ),
        );

      // judge.isJudge caches the role for 60s per user per hackathon; approval
      // has to take effect now, not a minute from now.
      ctx.cache.deletePattern(`${CacheKeys.judge(updated.userId)}*`);
      // The sidebar reads portal context, which lives 5 minutes — without this the
      // approved judge waits out that TTL before the Judge tab appears.
      invalidatePortalContext(updated.userId);

      // Approval and removal of approval both move the Discord role: the judge
      // role is granted or taken back on their linked account.
      await syncDiscordRoles(ctx.db as DrizzleDB, updated.userId);

      // Tells the judge they were approved — the register success screen
      // promises this. Only on the transition. Best-effort: a mail failure must
      // not undo an approval already in the database.
      if (input.isActive && before?.isActive !== true && updated.email) {
        try {
          const hackathon = await (
            ctx.db as DrizzleDB
          ).query.hackathons.findFirst({
            where: { id: updated.hackathonId },
            columns: { name: true },
          });

          const { sendJudgeApprovedEmail } = await import("@query/auth/email");
          await sendJudgeApprovedEmail({
            email: updated.email,
            hackathonName: hackathon?.name ?? "the hackathon",
            host: portalOrigin(),
          });
        } catch (error) {
          // Deliberate operational logging: the approval stands and this is the only
          // record that the notice did not go out.
          // oxlint-disable-next-line no-console
          console.error(
            `[Email Service] Judge approval notice failed for judge ${input.judgeId}:`,
            error,
          );
        }
      }

      return { success: true, isActive: input.isActive };
    }),

  // The registration desk by hand, for a judge with no phone: the same check-in
  // as scanning their pass, audited as a manual one since no pass was read.
  // Both directions write the audit row (judge.checkIn, judge.undoCheckIn): the
  // stamp does not keep who vouched once it is undone, the log does. Admin
  // only, like the rest of this roster; desk volunteers scan the pass.
  setCheckedIn: isAdmin
    .input(
      z.object({
        hackathonId: z.string().uuid(),
        judgeId: z.string().uuid(),
        checkedIn: z.boolean(),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      const db = ctx.db as DrizzleDB;
      const actor = { id: ctx.userId, role: ctx.admin.role };
      const { name } = input.checkedIn
        ? await checkInJudge(db, { ...input, actor, method: "manual" })
        : await undoJudgeCheckIn(db, { ...input, actor });

      return { success: true, name, checkedIn: input.checkedIn };
    }),

  // Sets the in-person answer for a judge who replied by email. null puts it
  // back to "not asked".
  setCanAttendInPerson: isAdmin
    .input(
      z.object({
        judgeId: z.string().uuid(),
        canAttendInPerson: z.boolean().nullable(),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      const [updated] = await (ctx.db as DrizzleDB)
        .update(judges)
        .set({ canAttendInPerson: input.canAttendInPerson })
        .where(eq(judges.id, input.judgeId))
        .returning({ id: judges.id });
      if (!updated) {
        throw notFound("Judge not found");
      }
      return { success: true, canAttendInPerson: input.canAttendInPerson };
    }),

  remove: isSuperAdmin
    .input(z.object({ judgeId: z.string().uuid() }))
    .mutation(async ({ ctx, input }) => {
      // judge_vote.judge_id cascades on delete, so removing a judge who scored
      // in a past edition would erase those scores.
      const existingVote = await (
        ctx.db as DrizzleDB
      ).query.judgeVotes.findFirst({
        where: { judgeId: input.judgeId },
      });

      if (existingVote) {
        throw badRequest(
          "This judge has already submitted votes and cannot be removed without discarding them.",
        );
      }

      const [removed] = await (ctx.db as DrizzleDB)
        .delete(judges)
        .where(eq(judges.id, input.judgeId))
        .returning({ userId: judges.userId });

      // Or the removed judge keeps a Judge tab every procedure behind it refuses.
      if (removed) {
        ctx.cache.deletePattern(`${CacheKeys.judge(removed.userId)}*`);
        invalidatePortalContext(removed.userId);
        await syncDiscordRoles(ctx.db as DrizzleDB, removed.userId);
      }
      return { success: true };
    }),

  // The public "I might judge" leads from the Hacklytics site, newest first.
  // Nobody here has an account: this is the list to invite to the full judge
  // application from. `total` is the real count, `rows` is capped.
  interestList: isAdmin.query(async ({ ctx }) => {
    const db = ctx.db as DrizzleDB;
    const [rows, [{ total }]] = await Promise.all([
      db
        .select()
        .from(judgeInterest)
        .orderBy(desc(judgeInterest.createdAt))
        .limit(2000),
      db.select({ total: sql<number>`count(*)::int` }).from(judgeInterest),
    ]);
    return { total, rows };
  }),
});
