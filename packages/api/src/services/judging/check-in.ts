import { TRPCError } from "@trpc/server";
import { and, eq, inArray, isNotNull, isNull } from "drizzle-orm";
import { judges, judgingJudges, judgingPresence, users } from "@query/db";
import type { DrizzleDB } from "@query/db";
import { recordAdminAction } from "../../middleware/audit";
import { assertNotSelfCheckIn } from "../volunteer-check-in";
import type { Actor, CheckInMethod } from "../volunteer-check-in";

// Checking a judge in at the registration desk. A pass scan and an organizer's
// manual check-in are this same write; only the caller's permission differs.
// What a check-in unlocks is in principal.ts (assertJudgeCheckedIn).

type JudgeRef = { hackathonId: string; judgeId: string };

async function loadJudge(db: DrizzleDB, input: JudgeRef) {
  const [judge] = await db
    .select({
      userId: judges.userId,
      name: judges.name,
      accountName: users.name,
      isActive: judges.isActive,
      checkedInAt: judges.checkedInAt,
      checkedInById: judges.checkedInById,
    })
    .from(judges)
    .leftJoin(users, eq(users.id, judges.userId))
    .where(
      and(
        eq(judges.id, input.judgeId),
        eq(judges.hackathonId, input.hackathonId),
      ),
    )
    .limit(1);
  if (!judge) {
    throw new TRPCError({
      code: "NOT_FOUND",
      message: "Judge not found for this hackathon.",
    });
  }
  // Never the email: this reaches the strip on a shared desk screen.
  return {
    ...judge,
    label: judge.name?.trim() || judge.accountName?.trim() || "This judge",
  };
}

const notApproved = (label: string) =>
  new TRPCError({
    code: "FORBIDDEN",
    message: `${label} is not an approved judge for this hackathon.`,
  });

/**
 * Ends a member judge's open seats for one edition. A judge who is no longer
 * checked in (or no longer approved) has no business showing as in a room, and
 * organizers read presence to move presentations.
 */
export async function closeJudgeSeats(
  db: DrizzleDB,
  input: { hackathonId: string; userId: string },
) {
  await db
    .update(judgingPresence)
    .set({ leftAt: new Date() })
    .where(
      and(
        isNull(judgingPresence.leftAt),
        inArray(
          judgingPresence.judgeId,
          db
            .select({ id: judgingJudges.id })
            .from(judgingJudges)
            .where(
              and(
                eq(judgingJudges.hackathonId, input.hackathonId),
                eq(judgingJudges.userId, input.userId),
                eq(judgingJudges.kind, "member"),
              ),
            ),
        ),
      ),
    );
}

/**
 * Stamps the judge as arrived. Once only: a second scan of the same pass is a
 * CONFLICT, like a hacker's, and keeps the time of the first. Audited with how
 * the person was identified: a pass scan, or a name picked by hand.
 */
export async function checkInJudge(
  db: DrizzleDB,
  input: JudgeRef & { actor: Actor; method: CheckInMethod },
) {
  const judge = await loadJudge(db, input);
  assertNotSelfCheckIn(input.actor, judge.userId);
  if (!judge.isActive) throw notApproved(judge.label);

  const [updated] = await db
    .update(judges)
    .set({ checkedInAt: new Date(), checkedInById: input.actor.id })
    .where(
      and(
        eq(judges.id, input.judgeId),
        eq(judges.isActive, true),
        isNull(judges.checkedInAt),
      ),
    )
    .returning({ id: judges.id });
  if (!updated) {
    // Say why it missed: someone beat this scan to it, or the judge was taken
    // off the roster between the read and the write.
    const now = await loadJudge(db, input);
    if (!now.isActive) throw notApproved(now.label);
    throw new TRPCError({
      code: "CONFLICT",
      message: now.checkedInAt
        ? `${now.label} is already checked in.`
        : `${now.label} could not be checked in just now. Try again.`,
    });
  }

  await recordAdminAction(db, {
    userId: input.actor.id,
    action: "judge.checkIn",
    resourceId: input.judgeId,
    metadata: { hackathonId: input.hackathonId, method: input.method },
  });
  return { name: judge.label };
}

/**
 * Takes a check-in back: a pass scanned for the wrong person, or a judge who
 * left. Their open seats close with it, so a judge who is out does not keep
 * showing in a room. The stamp is cleared, so the audit row is where whose
 * check-in it was, and when, survives.
 */
export async function undoJudgeCheckIn(
  db: DrizzleDB,
  input: JudgeRef & { actor: Actor },
) {
  const judge = await loadJudge(db, input);

  await db.transaction(async (tx) => {
    const [updated] = await tx
      .update(judges)
      .set({ checkedInAt: null, checkedInById: null })
      .where(and(eq(judges.id, input.judgeId), isNotNull(judges.checkedInAt)))
      .returning({ id: judges.id });
    if (!updated) {
      throw new TRPCError({
        code: "CONFLICT",
        message: `${judge.label} is not checked in.`,
      });
    }
    await closeJudgeSeats(tx as unknown as DrizzleDB, {
      hackathonId: input.hackathonId,
      userId: judge.userId,
    });
  });

  await recordAdminAction(db, {
    userId: input.actor.id,
    action: "judge.undoCheckIn",
    resourceId: input.judgeId,
    metadata: {
      hackathonId: input.hackathonId,
      previousCheckedInById: judge.checkedInById,
      previousCheckedInAt: judge.checkedInAt?.toISOString() ?? null,
    },
  });
  return { name: judge.label };
}
