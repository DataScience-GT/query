import { TRPCError } from "@trpc/server";
import { and, eq, isNotNull, isNull } from "drizzle-orm";
import {
  admins,
  hackathonVolunteerApplications as applications,
  users,
} from "@query/db";
import type { DrizzleDB } from "@query/db";
import type { VolunteerAnswers } from "@query/db/constants";
import { recordAdminAction } from "../middleware/audit";
import { isHackathonBanned } from "../middleware/hackathon-ban";
import { isExpiredAdmin } from "../types/portal-context";
import { markDiscordRolesPending, syncDiscordRoles } from "./discord";

// A volunteer who holds the scanner role works the hackathon's staff tools only
// once an organizer has seen them at the registration desk. The check is
// assertVolunteerCheckedIn, run by every hackathon-scoped scanner procedure
// (hackathonScanner in middleware/procedures.ts). Admins, moderators and super
// admins are not held to it: they are who checks volunteers in.

export const VOLUNTEER_NOT_CHECKED_IN =
  "Check in at the registration desk before you start your shift.";

export const VOLUNTEER_NOT_APPROVED =
  "You have no approved volunteer application for this hackathon, so you can't staff it yet. Ask an organizer.";

export const SELF_CHECK_IN =
  "You can't check yourself in. Ask another staff member.";

type ShiftRef = { userId: string; hackathonId: string };

/** Who is at the desk: the audit trail and the self check-in rule both read it. */
export type Actor = { id: string; role: string };

/** How the staff member knew who was in front of them. */
export type CheckInMethod = "scan" | "manual";

/**
 * A volunteer is not the one to vouch for themselves: the desk would otherwise
 * let a checked-in volunteer check themselves in again after an organizer
 * undid it. Full staff are exempt, being who the check-in is for.
 */
export function assertNotSelfCheckIn(actor: Actor, subjectUserId: string) {
  if (actor.role === "volunteer" && subjectUserId === actor.id) {
    throw new TRPCError({ code: "FORBIDDEN", message: SELF_CHECK_IN });
  }
}

/**
 * Where a person stands for one edition's shift. Checked in means approved and
 * seen at the desk: a decline after the check-in ends it.
 */
export async function volunteerShift(db: DrizzleDB, input: ShiftRef) {
  const [row] = await db
    .select({
      id: applications.id,
      status: applications.status,
      checkedInAt: applications.checkedInAt,
    })
    .from(applications)
    .where(
      and(
        eq(applications.userId, input.userId),
        eq(applications.hackathonId, input.hackathonId),
      ),
    )
    .limit(1);

  const approved = row?.status === "approved";
  return {
    applicationId: row?.id ?? null,
    approved,
    checkedIn: approved && !!row?.checkedInAt,
  };
}

/**
 * Refuses a volunteer who is not checked in for this edition. Every other staff
 * role passes without a read. A volunteer with no application row, or one that
 * is not approved, is refused too: they hold the role but have no pass to be
 * checked in with, so an organizer has to approve them first (or check them in
 * by name, which does it for them: checkInVolunteerByUser).
 */
export async function assertVolunteerCheckedIn(
  db: DrizzleDB,
  admin: { role: string },
  input: ShiftRef,
) {
  if (admin.role !== "volunteer") return;
  const shift = await volunteerShift(db, input);
  if (shift.checkedIn) return;
  throw new TRPCError({
    code: "FORBIDDEN",
    message: shift.approved ? VOLUNTEER_NOT_CHECKED_IN : VOLUNTEER_NOT_APPROVED,
  });
}

type ApplicationRef = { hackathonId: string; applicationId: string };

async function loadApplication(db: DrizzleDB, input: ApplicationRef) {
  const [row] = await db
    .select({
      status: applications.status,
      name: users.name,
      checkedInAt: applications.checkedInAt,
      checkedInById: applications.checkedInById,
    })
    .from(applications)
    .innerJoin(users, eq(users.id, applications.userId))
    .where(
      and(
        eq(applications.id, input.applicationId),
        eq(applications.hackathonId, input.hackathonId),
      ),
    )
    .limit(1);
  if (!row) {
    throw new TRPCError({
      code: "NOT_FOUND",
      message: "Volunteer application not found for this hackathon.",
    });
  }
  // Never the email: this reaches the strip on a shared desk screen.
  return { ...row, label: row.name?.trim() || "This volunteer" };
}

const notApproved = (label: string, status: string) =>
  new TRPCError({
    code: "FORBIDDEN",
    message: `Only approved volunteers can be checked in (${label}'s application is ${status}).`,
  });

/** Stamps an approved volunteer as arrived, once. A repeat scan is a CONFLICT. */
export async function checkInVolunteer(
  db: DrizzleDB,
  input: ApplicationRef & { actorId: string; method: CheckInMethod },
) {
  const application = await loadApplication(db, input);
  if (application.status !== "approved") {
    throw notApproved(application.label, application.status);
  }

  const [updated] = await db
    .update(applications)
    .set({ checkedInAt: new Date(), checkedInById: input.actorId })
    .where(
      and(
        eq(applications.id, input.applicationId),
        eq(applications.status, "approved"),
        isNull(applications.checkedInAt),
      ),
    )
    .returning({ id: applications.id });
  if (!updated) {
    // Say why it missed: someone beat this scan to it, or the application was
    // declined or withdrawn between the read and the write.
    const now = await loadApplication(db, input);
    if (now.status !== "approved") throw notApproved(now.label, now.status);
    throw new TRPCError({
      code: "CONFLICT",
      message: now.checkedInAt
        ? `${now.label} is already checked in.`
        : `${now.label} could not be checked in just now. Try again.`,
    });
  }

  await recordAdminAction(db, {
    userId: input.actorId,
    action: "volunteer.checkIn",
    resourceId: input.applicationId,
    metadata: { hackathonId: input.hackathonId, method: input.method },
  });
  return { name: application.label };
}

/**
 * Takes a check-in back. The stamp is cleared, so the audit row is where whose
 * check-in it was, and when, survives.
 */
export async function undoVolunteerCheckIn(
  db: DrizzleDB,
  input: ApplicationRef & { actorId: string },
) {
  const application = await loadApplication(db, input);

  const [updated] = await db
    .update(applications)
    .set({ checkedInAt: null, checkedInById: null })
    .where(
      and(
        eq(applications.id, input.applicationId),
        eq(applications.hackathonId, input.hackathonId),
        isNotNull(applications.checkedInAt),
      ),
    )
    .returning({ id: applications.id });
  if (!updated) {
    throw new TRPCError({
      code: "CONFLICT",
      message: `${application.label} is not checked in.`,
    });
  }

  await recordAdminAction(db, {
    userId: input.actorId,
    action: "volunteer.undoCheckIn",
    resourceId: input.applicationId,
    metadata: {
      hackathonId: input.hackathonId,
      previousCheckedInById: application.checkedInById,
      previousCheckedInAt: application.checkedInAt?.toISOString() ?? null,
    },
  });
  return { name: application.label };
}

// Nothing was asked of a volunteer added at the desk, so nothing is recorded:
// blanks rather than guesses, because a made-up shirt size would be ordered.
const DESK_ANSWERS = {
  mode: "in_person",
  affiliation: "",
  acknowledged: false,
  availability: [],
  roles: [],
  shirtSize: "",
  dietary: [],
  phone: "",
} as unknown as VolunteerAnswers;

/**
 * Checks in a person who holds the volunteer role but never applied (or whose
 * application was never approved): the role was granted by hand on the Staff
 * page, and without an approved application the gate would hold them out for
 * good. One transaction approves their application, making one if there is
 * none, and stamps it, so there is no half-state where they are approved but
 * not in. Full staff only; the router enforces it.
 */
export async function checkInVolunteerByUser(
  db: DrizzleDB,
  input: { hackathonId: string; userId: string; actorId: string },
) {
  const result = await db.transaction(async (tx) => {
    const [person] = await tx
      .select({
        name: users.name,
        email: users.email,
        role: admins.role,
        isActive: admins.isActive,
        expiresAt: admins.expiresAt,
      })
      .from(users)
      .innerJoin(admins, eq(admins.userId, users.id))
      .where(eq(users.id, input.userId))
      .limit(1);
    if (
      !person ||
      person.role !== "volunteer" ||
      !person.isActive ||
      isExpiredAdmin(person)
    ) {
      throw new TRPCError({
        code: "FORBIDDEN",
        message:
          "Only people who hold the volunteer role can be checked in without an application.",
      });
    }
    const label = person.name?.trim() || "This volunteer";

    // Approving someone a hackathon ban turned away would undo the ban.
    if (await isHackathonBanned(tx as unknown as DrizzleDB, person.email)) {
      throw new TRPCError({
        code: "FORBIDDEN",
        message: `${label} is banned from hackathons and can't be checked in.`,
      });
    }

    const [existing] = await tx
      .select({
        id: applications.id,
        status: applications.status,
        checkedInAt: applications.checkedInAt,
      })
      .from(applications)
      .where(
        and(
          eq(applications.userId, input.userId),
          eq(applications.hackathonId, input.hackathonId),
        ),
      )
      .limit(1)
      .for("update");

    if (existing?.status === "approved" && existing.checkedInAt) {
      throw new TRPCError({
        code: "CONFLICT",
        message: `${label} is already checked in.`,
      });
    }

    const now = new Date();
    const stamp = { checkedInAt: now, checkedInById: input.actorId };
    // Approval grants the Discord volunteer role, so a linked account is owed
    // a sync, as when an organizer approves from the list.
    await markDiscordRolesPending(tx as unknown as DrizzleDB, [input.userId]);
    if (existing) {
      await tx
        .update(applications)
        .set({
          ...stamp,
          status: "approved",
          reviewedById: input.actorId,
          reviewedAt: now,
          updatedAt: now,
        })
        .where(eq(applications.id, existing.id));
      return { id: existing.id, label, created: false, from: existing.status };
    }

    const [created] = await tx
      .insert(applications)
      .values({
        userId: input.userId,
        hackathonId: input.hackathonId,
        status: "approved",
        mode: "in_person",
        answers: DESK_ANSWERS,
        reviewedById: input.actorId,
        reviewedAt: now,
        ...stamp,
      })
      .returning({ id: applications.id });
    if (!created) throw new Error("The volunteer application was not created.");
    return { id: created.id, label, created: true, from: null };
  });
  await syncDiscordRoles(db, input.userId);

  await recordAdminAction(db, {
    userId: input.actorId,
    action: "volunteer.checkIn",
    resourceId: result.id,
    metadata: {
      hackathonId: input.hackathonId,
      method: "manual",
      byUser: true,
      applicationCreated: result.created,
      previousStatus: result.from,
    },
  });
  return { name: result.label, created: result.created };
}
