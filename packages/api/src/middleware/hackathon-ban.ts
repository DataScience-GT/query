import type { DrizzleDB } from "@query/db";

/**
 * Whether this email is banned from hackathons. The one matching rule: bans are
 * stored trimmed and lowercased, so the address is too. Behind
 * `notHackathonBanned` and the Discord roles.
 */
export async function isHackathonBanned(
  db: DrizzleDB,
  email: string,
): Promise<boolean> {
  const ban = await db.query.hackathonBans.findFirst({
    where: { email: email.trim().toLowerCase() },
    columns: { id: true },
  });
  return !!ban;
}
