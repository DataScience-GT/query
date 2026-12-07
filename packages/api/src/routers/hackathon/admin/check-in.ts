// Event check-in at the door: scans, manual admits and attendance fixes.

import { z } from "zod";
import {
  hackathonScanner,
  isAdmin,
  isScanner,
} from "../../../middleware/procedures";
import { recordAdminAction } from "../../../middleware/audit";
import {
  fullName,
  personName,
  recordEventAttendance,
  searchParticipants,
} from "../../../services/points";
import { flaggingRuleBreaks } from "../../../services/check-in-flags";
import { checkInJudge } from "../../../services/judging/check-in";
import { searchStaffCheckIn } from "../../../services/staff-check-in";
import { isStaffRole } from "../../../types/portal-context";
import {
  assertNotSelfCheckIn,
  checkInVolunteer,
  volunteerShift,
} from "../../../services/volunteer-check-in";
import { hackathonEventAttendees, hackathonParticipants } from "@query/db";
import { eq, and, inArray, sql } from "drizzle-orm";
import type { DrizzleDB } from "@query/db";
import { checkInParticipant } from "./check-in-participant";
import { forbidden, notFound } from "../../errors";

// How the staffer knew who was in front of them. Defaults to a pass read, which
// is what a camera scan sends.
const checkInMethod = z.enum(["scan", "manual"]).default("scan");

// Scoped through the event's own hackathonId rather than the pair in the
// input, so an eventId from another edition returns nothing.
async function assertEventInHackathon(
  db: DrizzleDB,
  input: { hackathonId: string; eventId: string },
) {
  const event = await db.query.hackathonEvents.findFirst({
    where: { id: input.eventId, hackathonId: input.hackathonId },
    columns: { id: true },
  });

  if (!event) {
    throw notFound("Event not found.");
  }
}

export const checkInProcedures = {
  // Who scanned into one event. The scanner writes these rows and nothing ever
  // read them, so a station left on the wrong event produced dozens of check-ins
  // an organiser could count but not inspect.
  getEventAttendees: hackathonScanner
    .input(
      z.object({
        hackathonId: z.string().uuid("Invalid hackathon ID"),
        eventId: z.string().uuid("Invalid event ID"),
        limit: z.number().int().min(1).max(200).default(50),
        offset: z.number().int().min(0).default(0),
      }),
    )
    .query(async ({ ctx, input }) => {
      const db = ctx.db as DrizzleDB;

      await assertEventInHackathon(db, input);

      const [rows, [totals]] = await Promise.all([
        db.query.hackathonEventAttendees.findMany({
          where: { eventId: input.eventId },
          with: {
            participant: {
              columns: { id: true, firstName: true, lastName: true },
              with: { user: { columns: { name: true, email: true } } },
            },
          },
          orderBy: (attendees, { desc }) => [desc(attendees.checkedInAt)],
          limit: input.limit,
          offset: input.offset,
        }),
        db
          .select({ count: sql<number>`count(*)::int` })
          .from(hackathonEventAttendees)
          .where(eq(hackathonEventAttendees.eventId, input.eventId)),
      ]);

      return { attendees: rows, matching: totals?.count ?? 0 };
    }),

  // Undoes one scan. The scan path is hard to fool — duplicates CONFLICT, ended
  // events are FORBIDDEN — but none of that helps when the mistake is the event
  // itself. Somebody has to be able to take a row back out.
  removeEventAttendance: hackathonScanner
    .input(
      z.object({
        hackathonId: z.string().uuid("Invalid hackathon ID"),
        eventId: z.string().uuid("Invalid event ID"),
        participantId: z.string().uuid("Invalid participant ID"),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      const db = ctx.db as DrizzleDB;

      await assertEventInHackathon(db, input);

      // The participant row is locked first, the way recordEventAttendance and a
      // store purchase lock it. A sale sums this person's points under that lock;
      // deleting the scan without it let a purchase spend points from an
      // attendance row that was being removed.
      const deleted = await db.transaction(async (tx) => {
        await tx
          .select({ id: hackathonParticipants.id })
          .from(hackathonParticipants)
          .where(eq(hackathonParticipants.id, input.participantId))
          .for("update");

        // RETURNING rather than a preceding existence check: it names the row this
        // statement removed, so a scan already undone reads as "nothing to undo".
        return await tx
          .delete(hackathonEventAttendees)
          .where(
            and(
              eq(hackathonEventAttendees.eventId, input.eventId),
              eq(hackathonEventAttendees.participantId, input.participantId),
            ),
          )
          .returning({
            id: hackathonEventAttendees.id,
            pointsAwarded: hackathonEventAttendees.pointsAwarded,
          });
      });

      if (deleted.length === 0) {
        throw notFound("That participant is not checked into this event.");
      }

      // Volunteers reach this, so it is the widest-held destructive action in the
      // product — worth a record of who undid which scan.
      await recordAdminAction(db, {
        userId: ctx.userId,
        action: "hackathon.removeEventAttendance",
        resourceId: input.participantId,
        severity: "warn",
        metadata: {
          eventId: input.eventId,
          hackathonId: input.hackathonId,
          // The row carried the points, so undoing it takes them back.
          pointsRemoved: deleted[0]?.pointsAwarded ?? 0,
        },
      });

      ctx.cache.delete(`hackathon:${input.hackathonId}:events`);

      return { success: true };
    }),

  scanParticipantPass: hackathonScanner
    .input(
      z.object({
        hackathonId: z.string().uuid("Invalid hackathon ID"),
        eventId: z.string().uuid("Invalid event ID"),
        participantId: z.string().uuid("Invalid participant ID"),
      }),
    )
    .mutation(({ ctx, input }) =>
      checkInParticipant(
        {
          db: ctx.db as DrizzleDB,
          cache: ctx.cache,
          userId: ctx.userId,
          role: ctx.admin.role,
        },
        input,
        "scan",
      ),
    ),

  // The desk for a hacker with no phone: staff look at a photo ID, find the
  // person by name and admit them. The same check-in as a pass scan, recorded
  // as a manual one, with a trail of who vouched for whom since no pass was
  // read.
  admit: hackathonScanner
    .input(
      z.object({
        hackathonId: z.string().uuid("Invalid hackathon ID"),
        eventId: z.string().uuid("Invalid event ID"),
        participantId: z.string().uuid("Invalid participant ID"),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      const db = ctx.db as DrizzleDB;

      const result = await checkInParticipant(
        { db, cache: ctx.cache, userId: ctx.userId, role: ctx.admin.role },
        input,
        "manual",
      );

      await recordAdminAction(db, {
        userId: ctx.userId,
        action: "hackathon.admit",
        resourceId: input.participantId,
        metadata: {
          eventId: input.eventId,
          hackathonId: input.hackathonId,
          checkedIn: result.checkedIn,
        },
      });

      return result;
    }),

  // The station without a camera: staff type part of a name or email. Each
  // match says whether that person is already in this event, so the list
  // answers "did I get them?" without a second lookup.
  searchEventCheckIn: hackathonScanner
    .input(
      z.object({
        hackathonId: z.string().uuid("Invalid hackathon ID"),
        eventId: z.string().uuid("Invalid event ID"),
        query: z.string().trim().min(1).max(120),
      }),
    )
    .query(async ({ ctx, input }) => {
      const db = ctx.db as DrizzleDB;

      await assertEventInHackathon(db, input);

      const matches = await searchParticipants(db, {
        hackathonId: input.hackathonId,
        query: input.query,
        limit: 20,
      });

      const attended =
        matches.length === 0
          ? []
          : await db
              .select({ participantId: hackathonEventAttendees.participantId })
              .from(hackathonEventAttendees)
              .where(
                and(
                  eq(hackathonEventAttendees.eventId, input.eventId),
                  inArray(
                    hackathonEventAttendees.participantId,
                    matches.map((match) => match.id),
                  ),
                ),
              );
      const inEvent = new Set(attended.map((row) => row.participantId));

      return matches.map((match) => ({
        ...match,
        checkedIntoEvent: inEvent.has(match.id),
      }));
    }),

  // Checks one person in by name. Unlike the pass scan it never admits anyone
  // to the hackathon: arrival happens at the registration desk, and a name in
  // a search box is not proof somebody is in the building.
  manualEventCheckIn: hackathonScanner
    .input(
      z.object({
        hackathonId: z.string().uuid("Invalid hackathon ID"),
        eventId: z.string().uuid("Invalid event ID"),
        participantId: z.string().uuid("Invalid participant ID"),
      }),
    )
    .mutation(async ({ ctx, input }) => {
      const db = ctx.db as DrizzleDB;

      const [participant, event] = await Promise.all([
        db.query.hackathonParticipants.findFirst({
          where: { id: input.participantId, hackathonId: input.hackathonId },
          columns: {
            id: true,
            firstName: true,
            lastName: true,
            registrationStatus: true,
            userId: true,
          },
          with: { user: { columns: { name: true, email: true } } },
        }),
        db.query.hackathonEvents.findFirst({
          where: { id: input.eventId, hackathonId: input.hackathonId },
          columns: {
            id: true,
            name: true,
            type: true,
            points: true,
            startTime: true,
            endTime: true,
          },
        }),
      ]);

      if (!participant) {
        throw notFound("That person is not registered for this hackathon.");
      }

      if (!event) {
        throw notFound("Event not found.");
      }

      // A volunteer who is also a hacker does not credit their own points.
      assertNotSelfCheckIn(
        { id: ctx.userId, role: ctx.admin.role },
        participant.userId,
      );

      const name = fullName(
        personName({ ...participant, accountName: participant.user.name }),
        participant.user.email,
      );

      if (participant.registrationStatus !== "checked_in") {
        throw forbidden(
          `${name} has not checked in at the registration desk yet. Send them there first.`,
        );
      }

      // Same bound as the pass scan, for the same reason: a station left on
      // a finished event keeps handing out its points.
      if (event.endTime < new Date()) {
        throw forbidden(
          `${event.name} has already ended. Credit somebody who was there with a points adjustment.`,
        );
      }

      const { pointsAwarded } = await flaggingRuleBreaks(
        db,
        input.hackathonId,
        () =>
          recordEventAttendance(db, {
            event,
            participant: { id: participant.id, name },
            method: "manual",
            actorId: ctx.userId,
          }),
      );

      ctx.cache.delete(`hackathon:${input.hackathonId}:events`);

      return { name, eventName: event.name, pointsAwarded };
    }),

  // A judge's check-in at the registration desk. Unlocks their grading at the
  // judge desk, and nothing else: it is no event attendance. A second scan is a
  // CONFLICT, as for a hacker. `method` says how the staffer knew who it was:
  // "scan" for a pass read by the camera, "manual" for a name picked from the
  // list (the client declares it, as for hackathon.admit). Either way the
  // check-in is audited, and a volunteer cannot check themselves in.
  scanJudgePass: hackathonScanner
    .input(
      z.object({
        judgeId: z.string().uuid("Invalid judge ID"),
        method: checkInMethod,
      }),
    )
    .mutation(({ ctx, input }) =>
      checkInJudge(ctx.db as DrizzleDB, {
        hackathonId: input.hackathonId,
        judgeId: input.judgeId,
        actor: { id: ctx.userId, role: ctx.admin.role },
        method: input.method,
      }),
    ),

  // A volunteer's check-in, by pass or by name. Full staff only: a volunteer
  // cannot vouch for another volunteer, and until they are checked in
  // themselves they cannot reach this desk anyway.
  scanVolunteerPass: isAdmin
    .input(
      z.object({
        hackathonId: z.string().uuid("Invalid hackathon ID"),
        applicationId: z.string().uuid("Invalid application ID"),
        method: checkInMethod,
      }),
    )
    .mutation(({ ctx, input }) =>
      checkInVolunteer(ctx.db as DrizzleDB, {
        hackathonId: input.hackathonId,
        applicationId: input.applicationId,
        actorId: ctx.userId,
        method: input.method,
      }),
    ),

  // The by-name list behind the staff check-in: approved judges, and approved
  // volunteers for full staff, whose scan is the only one that can check them
  // in. Name, kind and whether they are in; no contact details.
  searchStaffCheckIn: hackathonScanner
    .input(z.object({ query: z.string().trim().min(2).max(120) }))
    .query(({ ctx, input }) =>
      searchStaffCheckIn(ctx.db as DrizzleDB, {
        hackathonId: input.hackathonId,
        query: input.query,
        includeVolunteers: isStaffRole(ctx.admin.role),
      }),
    ),

  // Whether this station is locked for the caller and which pass opens it. On
  // bare isScanner on purpose: it is how the desk learns why its other calls
  // are refused, so it cannot sit behind the check.
  myShift: isScanner
    .input(z.object({ hackathonId: z.string().uuid("Invalid hackathon ID") }))
    .query(async ({ ctx, input }) => {
      if (ctx.admin.role !== "volunteer") {
        return {
          gated: false,
          applicationId: null,
          approved: false,
          checkedIn: true,
        };
      }
      return {
        gated: true,
        ...(await volunteerShift(ctx.db as DrizzleDB, {
          userId: ctx.userId,
          hackathonId: input.hackathonId,
        })),
      };
    }),
};
