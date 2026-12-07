// The attendee filter shared by the roster and the CSV export.

import { z } from "zod";
import { PARTICIPANT_STATUSES as PARTICIPANT_STATUS_VALUES } from "@query/db/constants";
import { hackathonParticipants, users } from "@query/db";
import { eq, and, isNull, sql } from "drizzle-orm";
import type { SQLWrapper } from "drizzle-orm";

export const PARTICIPANT_STATUSES = z.enum(PARTICIPANT_STATUS_VALUES);

// The filter every roster procedure takes, so the list, the ids and the CSV
// cannot drift apart on what a filter field means.
export const attendeeFilterInput = z.object({
  hackathonId: z.string().uuid("Invalid hackathon ID"),
  search: z.string().trim().max(200).optional(),
  status: PARTICIPANT_STATUSES.optional(),
  unconfirmedOnly: z.boolean().optional(),
  // "" is the applicants who gave no school. Not trimmed here: schoolKey
  // trims it the way it trims the column, so the two cannot disagree. 300 is
  // the length registration accepts.
  school: z.string().max(300).optional(),
});
export type AttendeeFilterInput = z.infer<typeof attendeeFilterInput>;

// What String.prototype.trim strips, spelled out. Postgres trim() takes only
// spaces and [[:space:]] leaves NBSP out in most locales, so "Georgia Tech\t"
// would be its own college in the dropdown and still filter into the main
// one. The client trims with JS, so both sides need this same set.
export const EDGE_WHITESPACE =
  "[\\t\\n\\v\\f\\r \u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff]+";

export const trimSchool = (school: SQLWrapper | string) =>
  sql`regexp_replace(${school}, ${`^${EDGE_WHITESPACE}|${EDGE_WHITESPACE}$`}, '', 'g')`;

// School is free text, so "Georgia Tech" and " georgia tech " are one college.
// The filter and the dropdown's GROUP BY both go through this, which is what
// keeps a count equal to the rows behind it. A missing school and a blank one
// are the same group, "".
export const schoolKey = (school: SQLWrapper | string) =>
  sql`lower(${trimSchool(sql`coalesce(${school}, '')`)})`;

// The WHERE shared by the paged roster and the CSV export, so the downloaded
// file matches the list on screen. ILIKE rather than lower(...) LIKE because
// it reads as what it is; neither indexes at 2000 rows, which scans fine.
export const buildAttendeeWhere = (input: AttendeeFilterInput) => {
  const clauses = [eq(hackathonParticipants.hackathonId, input.hackathonId)];

  if (input.status) {
    clauses.push(eq(hackathonParticipants.registrationStatus, input.status));
  }

  // Accepted and silent: the people whose seats are worth chasing before the
  // event. Checked-in people are not "unconfirmed", they are here.
  if (input.unconfirmedOnly) {
    clauses.push(
      eq(hackathonParticipants.registrationStatus, "approved"),
      isNull(hackathonParticipants.attendanceConfirmedAt),
    );
  }

  if (input.school !== undefined) {
    clauses.push(
      sql`${schoolKey(hackathonParticipants.school)} = ${schoolKey(input.school)}`,
    );
  }

  const term = input.search?.trim();
  if (term) {
    // Escaped so a literal % or _ in a name searches for that character instead
    // of turning into a wildcard.
    const pattern = `%${term.replace(/[\\%_]/g, (c) => `\\${c}`)}%`;
    // The user table gets its own alias, written by hand. Inside the relational
    // roster query (db.query...findMany) Drizzle renders every column in this
    // template against the participants alias, so `${users.id}` came out as
    // "hackathonParticipants"."id" (a uuid) compared with user_id (text) and
    // every search answered 500.
    clauses.push(
      sql`(
        ${hackathonParticipants.firstName} ilike ${pattern}
        or ${hackathonParticipants.lastName} ilike ${pattern}
        or ${hackathonParticipants.school} ilike ${pattern}
        or ${hackathonParticipants.major} ilike ${pattern}
        or ${hackathonParticipants.whyAttend} ilike ${pattern}
        or exists (
          select 1 from ${users} as attendee_user
          where attendee_user."id" = ${hackathonParticipants.userId}
            and (attendee_user."name" ilike ${pattern} or attendee_user."email" ilike ${pattern})
        )
      )`,
    );
  }

  return and(...clauses);
};
