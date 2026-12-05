import { z } from "zod";
import { and, eq } from "drizzle-orm";
import { hackathonVolunteerApplications as applications } from "@query/db";
import type { DrizzleDB } from "@query/db";
import { createTRPCRouter } from "../../trpc";
import { isAdmin } from "../../middleware/procedures";
import { recordAdminAction } from "../../middleware/audit";
import {
  markDiscordRolesPending,
  syncDiscordRoles,
} from "../../services/discord";
import { portalOrigin } from "../../services/judging/claims";
import {
  checkInVolunteer,
  checkInVolunteerByUser,
  undoVolunteerCheckIn,
} from "../../services/volunteer-check-in";
import {
  matchingVolunteers,
  volunteerCoverage,
  volunteerFilter,
} from "../../services/volunteer";
import { refuseBugTester } from "../hackathon/admin/roster";
import { toSlug } from "../hackathon/crud";
import { badRequest, conflict, notFound } from "../errors";

// Every application for an edition, with the person. One read: an edition
// has tens of volunteers, so filtering and counting happen on the rows
// rather than in several queries.
const loadRoster = (db: DrizzleDB, hackathonId: string) =>
  db.query.hackathonVolunteerApplications.findMany({
    where: { hackathonId },
    with: {
      user: { columns: { id: true, name: true, email: true, image: true } },
    },
    orderBy: { createdAt: "desc" },
  });

// The organisers' side: who offered, what they can cover, and the decision.
// Approving does NOT grant the "volunteer" staff tier (check-in scanner
// access). That is a deliberate grant on the Staff page.
export const volunteerAdminRouter = createTRPCRouter({
  // The roster, filtered, with coverage over everyone so the counts do not
  // move as the filters do. Phones are in the answers, so bug testers are
  // turned away like they are from the attendee roster.
  list: isAdmin.input(volunteerFilter).query(async ({ ctx, input }) => {
    refuseBugTester(ctx.admin.role);
    const roster = await loadRoster(ctx.db as DrizzleDB, input.hackathonId);
    return {
      applications: matchingVolunteers(roster, input),
      coverage: volunteerCoverage(roster),
    };
  }),

  // The filtered roster again for the CSV, as its own endpoint so the one call
  // that hands over every volunteer's phone is explicit and audited.
  exportApplications: isAdmin
    .input(volunteerFilter)
    .query(async ({ ctx, input }) => {
      refuseBugTester(ctx.admin.role);
      const roster = await loadRoster(ctx.db as DrizzleDB, input.hackathonId);
      const rows = matchingVolunteers(roster, input);

      await recordAdminAction(ctx.db as DrizzleDB, {
        userId: ctx.userId,
        action: "volunteer.export",
        resourceId: input.hackathonId,
        severity: "warn",
        metadata: {
          rowCount: rows.length,
          status: input.status ?? null,
          role: input.role ?? null,
          block: input.block ?? null,
          mode: input.mode ?? null,
          topic: input.topic ?? null,
          onlineBlock: input.onlineBlock ?? null,
        },
      });

      return rows;
    }),

  // Approves or declines. Either can follow the other, so a mistaken click is
  // undone; a withdrawn application is the person's own choice and is left
  // alone. The email goes out on the transition only, so a second click on the
  // same button neither mails nor writes another audit row.
  decide: isAdmin
    .input(
      z.object({
        applicationId: z.string().uuid(),
        decision: z.enum(["approved", "declined"]),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      const db = ctx.db as DrizzleDB;

      const before = await db.query.hackathonVolunteerApplications.findFirst({
        where: { id: input.applicationId },
        columns: {
          status: true,
          hackathonId: true,
          userId: true,
          mode: true,
          checkedInAt: true,
          checkedInById: true,
        },
        with: { user: { columns: { email: true } } },
      });
      if (!before) {
        throw notFound("Application not found");
      }
      if (before.status === "withdrawn") {
        throw badRequest(
          "The applicant withdrew, so there is nothing to decide.",
        );
      }
      if (before.status === input.decision) {
        return { success: true, status: input.decision, changed: false };
      }

      // Conditional on the status read above: two organisers deciding at once
      // cannot both win, and neither can overwrite a withdrawal that landed
      // in between.
      const updated = await db.transaction(async (tx) => {
        const [row] = await tx
          .update(applications)
          .set({
            status: input.decision,
            reviewedById: ctx.userId,
            reviewedAt: new Date(),
            updatedAt: new Date(),
            // A declined volunteer is out of the shift; approving them again
            // means seeing them at the desk again.
            ...(input.decision === "declined"
              ? { checkedInAt: null, checkedInById: null }
              : {}),
          })
          .where(
            and(
              eq(applications.id, input.applicationId),
              eq(applications.status, before.status),
            ),
          )
          .returning({ id: applications.id });
        // The volunteer role follows the decision, so a linked Discord account
        // is owed a sync for as long as the decision stands.
        if (row) {
          await markDiscordRolesPending(tx as unknown as DrizzleDB, [
            before.userId,
          ]);
        }
        return row;
      });
      if (!updated) {
        throw conflict(
          "This application changed while you were looking at it. Reload and try again.",
        );
      }

      await recordAdminAction(db, {
        userId: ctx.userId,
        action:
          input.decision === "approved"
            ? "volunteer.approve"
            : "volunteer.decline",
        resourceId: input.applicationId,
        metadata: {
          hackathonId: before.hackathonId,
          applicantId: before.userId,
          from: before.status,
          // The decline clears the check-in stamp; the log keeps whose it was.
          ...(input.decision === "declined" && before.checkedInAt
            ? {
                previousCheckedInById: before.checkedInById,
                previousCheckedInAt: before.checkedInAt.toISOString(),
              }
            : {}),
        },
      });

      // Approving grants the volunteer role to a linked Discord account and
      // declining takes it back, with no new link needed.
      await syncDiscordRoles(db, before.userId);

      // Best-effort: the decision stands if the mail does not go out, and the
      // log is the only record that it did not.
      const email = before.user?.email;
      if (email) {
        try {
          const hackathon = await db.query.hackathons.findFirst({
            where: { id: before.hackathonId },
            columns: { name: true },
          });
          const hackathonName = hackathon?.name ?? "the hackathon";
          const mail = await import("@query/auth/email");
          if (input.decision === "approved") {
            await mail.sendVolunteerApprovedEmail({
              email,
              hackathonName,
              mode: before.mode,
              volunteerUrl: `${portalOrigin()}/hackathons/${toSlug(hackathonName) || before.hackathonId}/volunteer`,
            });
          } else {
            await mail.sendVolunteerDeclinedEmail({ email, hackathonName });
          }
        } catch (error) {
          // oxlint-disable-next-line no-console
          console.error(
            `[Email Service] Volunteer ${input.decision} notice failed for application ${input.applicationId}:`,
            error,
          );
        }
      }

      return { success: true, status: input.decision, changed: true };
    }),

  // The registration desk by hand, for a volunteer with no phone: the same
  // check-in as scanning their pass, audited as a manual one. Undo takes it
  // back and logs whose it was. Only an approved volunteer can be checked in.
  setCheckedIn: isAdmin
    .input(
      z.object({
        hackathonId: z.string().uuid(),
        applicationId: z.string().uuid(),
        checkedIn: z.boolean(),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      const db = ctx.db as DrizzleDB;
      const { name } = input.checkedIn
        ? await checkInVolunteer(db, {
            ...input,
            actorId: ctx.userId,
            method: "manual",
          })
        : await undoVolunteerCheckIn(db, { ...input, actorId: ctx.userId });

      return { success: true, name, checkedIn: input.checkedIn };
    }),

  // For a person who holds the volunteer role but has no approved application
  // for this edition (the role is granted by hand on the Staff page). Without
  // one the gate holds them out for good, and there is no application to scan.
  // Approves theirs, or creates it, and checks them in, in one transaction.
  checkInByUser: isAdmin
    .input(
      z.object({
        hackathonId: z.string().uuid(),
        userId: z.string().min(1).max(255),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      const { name } = await checkInVolunteerByUser(ctx.db as DrizzleDB, {
        ...input,
        actorId: ctx.userId,
      });
      return { success: true, name };
    }),
});

