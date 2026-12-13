// Full staff, as opposed to a volunteer or a bug tester. An allow-list, not
// "anything but volunteer": a role added later must not become full staff by
// default. Mirrors the backend's check, which is the one that enforces it.
const STAFF_ROLES = ["super_admin", "admin", "moderator"] as const;

export const isStaffRole = (role: string | null | undefined) =>
  !!role && (STAFF_ROLES as readonly string[]).includes(role);
