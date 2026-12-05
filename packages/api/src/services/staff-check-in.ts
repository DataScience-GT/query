import { and, asc, eq, gt, isNull, ne, or, sql } from "drizzle-orm";
import {
  admins,
  hackathonVolunteerApplications as applications,
  judges,
  users,
} from "@query/db";
import type { DrizzleDB } from "@query/db";

// The registration desk's by-name list for judges and volunteers: who a staff
// member can check in without a pass. It names a person, what they are and
// whether they are in, and nothing else; contact details stay on the rosters.

export type StaffMatch = {
  /**
   * What the check-in takes: the judge row, the volunteer application, or for
   * "staff" the account itself, since it has no application to name.
   */
  id: string;
  /**
   * "staff" is someone who holds the volunteer role with no approved
   * application for this edition. Only an admin can check them in, which
   * approves (or creates) their application.
   */
  kind: "judge" | "volunteer" | "staff";
  name: string;
  checkedIn: boolean;
  /** For "staff": where their application stands, "none" if they never applied. */
  application?: "none" | "pending" | "declined" | "withdrawn";
};

const LIMIT = 20;

/**
 * Approved judges, and when asked approved volunteers and volunteer-role
 * holders without an approved application, of one edition whose name contains
 * the term. Name only: matching on email would let a search confirm that an
 * address belongs to someone on staff.
 */
export async function searchStaffCheckIn(
  db: DrizzleDB,
  input: { hackathonId: string; query: string; includeVolunteers: boolean },
): Promise<StaffMatch[]> {
  const term = input.query.trim();
  if (!term) return [];

  // Escaped so a literal % or _ searches for itself.
  const pattern = `%${term.replace(/[\\%_]/g, (c) => `\\${c}`)}%`;

  const judgeRows = await db
    .select({
      id: judges.id,
      name: judges.name,
      accountName: users.name,
      checkedInAt: judges.checkedInAt,
    })
    .from(judges)
    .innerJoin(users, eq(users.id, judges.userId))
    .where(
      and(
        eq(judges.hackathonId, input.hackathonId),
        eq(judges.isActive, true),
        sql`(${judges.name} ilike ${pattern} or ${users.name} ilike ${pattern})`,
      ),
    )
    .orderBy(asc(judges.name), asc(judges.id))
    .limit(LIMIT);

  const volunteerRows = input.includeVolunteers
    ? await db
        .select({
          id: applications.id,
          name: users.name,
          checkedInAt: applications.checkedInAt,
        })
        .from(applications)
        .innerJoin(users, eq(users.id, applications.userId))
        .where(
          and(
            eq(applications.hackathonId, input.hackathonId),
            eq(applications.status, "approved"),
            sql`${users.name} ilike ${pattern}`,
          ),
        )
        .orderBy(asc(users.name), asc(applications.id))
        .limit(LIMIT)
    : [];

  // Holders of the volunteer role the application list cannot show: no
  // application at all, or one that is not approved.
  const staffRows = input.includeVolunteers
    ? await db
        .select({
          id: users.id,
          name: users.name,
          status: applications.status,
        })
        .from(admins)
        .innerJoin(users, eq(users.id, admins.userId))
        .leftJoin(
          applications,
          and(
            eq(applications.userId, users.id),
            eq(applications.hackathonId, input.hackathonId),
          ),
        )
        .where(
          and(
            eq(admins.role, "volunteer"),
            eq(admins.isActive, true),
            or(isNull(admins.expiresAt), gt(admins.expiresAt, new Date())),
            or(isNull(applications.status), ne(applications.status, "approved")),
            sql`${users.name} ilike ${pattern}`,
          ),
        )
        .orderBy(asc(users.name), asc(users.id))
        .limit(LIMIT)
    : [];

  return [
    ...judgeRows.map((row) => ({
      id: row.id,
      kind: "judge" as const,
      name: row.name || row.accountName || "Unnamed judge",
      checkedIn: row.checkedInAt !== null,
    })),
    ...volunteerRows.map((row) => ({
      id: row.id,
      kind: "volunteer" as const,
      name: row.name || "Unnamed volunteer",
      checkedIn: row.checkedInAt !== null,
    })),
    ...staffRows.map((row) => ({
      id: row.id,
      kind: "staff" as const,
      name: row.name || "Unnamed volunteer",
      checkedIn: false,
      application: row.status === null ? ("none" as const) : (row.status as "pending" | "declined" | "withdrawn"),
    })),
  ];
}
