"use client";

import { useState } from "react";
import { useSession } from "next-auth/react";
import { LoadingScreen } from "@/components/portal/LoadingScreen";
import { usePortalContext } from "@/lib/use-portal-context";
import { isStaffRole } from "@/lib/staff-role";
import { Alert } from "@query/ui/Alert";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import {
  adminPage,
  adminTitle,
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldHint,
  fieldLabel,
  input,
  meta,
  object,
  pageDek,
  sectionTitle,
  status,
} from "@query/ui/classes";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { AdminService } from "@query/contract/gen/query/v1/admin_pb";
import { useQueryClient } from "@tanstack/react-query";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import type { DateLike } from "@/lib/rpc/time";

/**
 * Staff and roles.
 *
 * `admin.create`/`update`/`list` have existed for a long time with nothing
 * calling them, so the only way to make somebody a volunteer was an INSERT
 * against production — while /scan's own rejection screen told them to "ask an
 * organiser to add you as event staff". This is that screen.
 */

const ROLES = [
  {
    id: "volunteer" as const,
    label: "Volunteer",
    hint: "Scans hackathon badges and club passes. No access to admin pages.",
  },
  {
    id: "bug_tester" as const,
    label: "Bug tester",
    hint: "Read-only QA. Opens every admin page to test it; the API refuses any change they try to save. No resume downloads.",
  },
  {
    id: "moderator" as const,
    label: "Moderator",
    hint: "Full staff access to the admin pages.",
  },
  {
    id: "admin" as const,
    label: "Admin",
    hint: "Full staff access to the admin pages.",
  },
  {
    id: "super_admin" as const,
    label: "Super admin",
    hint: "Also grants and revokes roles, and can delete an edition.",
  },
];

type Role = (typeof ROLES)[number]["id"];

/** The name people know a role by, not its database key. */
const roleLabel = (id: string) => ROLES.find((r) => r.id === id)?.label ?? id;

/** ISO day rather than a locale format: this renders on the server too, and a
 *  locale-dependent string mismatches on hydration. */
const termDate = (value: DateLike) => toDate(value).toISOString().slice(0, 10);

export default function StaffPage() {
  const queryClient = useQueryClient();
  const { data: portalContext, isLoading: contextLoading } = usePortalContext();
  const { data: session } = useSession();
  const myUserId = session?.user?.id;

  const [email, setEmail] = useState("");
  const [searchedEmail, setSearchedEmail] = useState("");
  const [role, setRole] = useState<Role>("volunteer");
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const { data: staff, isLoading: staffLoading } = useQuery(
    AdminService.method.list,
  );

  const isSuperAdmin = portalContext?.role === "super_admin";
  // Any full staff member may add and remove volunteers, so check-in desks can
  // be staffed without a super admin; every other role stays theirs alone.
  const canManage = isStaffRole(portalContext?.role);
  const roleOptions = isSuperAdmin
    ? ROLES
    : ROLES.filter((option) => option.id === "volunteer");
  const mayChange = (held: string) => isSuperAdmin || held === "volunteer";

  const lookup = useQuery(
    AdminService.method.findUserByEmail,
    { email: searchedEmail },
    { enabled: canManage && searchedEmail.length > 0, retry: false },
  );

  const done = (message: string) => {
    setError(null);
    setNotice(message);
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: AdminService.method.list,
        cardinality: undefined,
      }),
    });
    lookup.refetch();
  };

  const createStaff = useMutation(AdminService.method.create, {
    onSuccess: () => done("Role granted."),
    onError: (e) => setError(errorText(e)),
  });

  const updateStaff = useMutation(AdminService.method.update, {
    onSuccess: () => done("Role updated."),
    onError: (e) => setError(errorText(e)),
  });

  if (contextLoading) return <LoadingScreen message="Loading…" />;

  // Granting a role is staff-only server-side; saying so beats rendering a
  // form whose every button is refused.
  if (!canManage) {
    return (
      <div className={adminPage}>
        <h1 className={adminTitle}>Staff &amp; roles</h1>
        <p className={pageDek}>
          Only staff can grant roles. Ask an admin to add you or the person
          you are trying to add.
        </p>
      </div>
    );
  }

  const found = lookup.data?.user;
  const heldRole = found?.existingRole?.role;
  const locked = !!heldRole && !mayChange(heldRole);
  const isSelf = !!myUserId && found?.id === myUserId;

  return (
    <div className={adminPage}>
      <h1 className={adminTitle}>Staff &amp; roles</h1>
      <p className={pageDek}>
        Grant the volunteer role before the event, not at the door.
        {!isSuperAdmin &&
          " You can add and remove volunteers; other roles need a super admin."}
      </p>

      <section className="mt-10 space-y-6">
        <div>
          <label htmlFor="staff-email" className={fieldLabel}>
            Their sign-in email
          </label>
          <div className="flex gap-3">
            <input
              id="staff-email"
              type="email"
              autoComplete="email"
              spellCheck={false}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              placeholder="them@gatech.edu"
              className={`${input} min-w-0 flex-1`}
            />
            <button
              type="button"
              onClick={() => {
                setNotice(null);
                setError(null);
                setSearchedEmail(email.trim().toLowerCase());
              }}
              disabled={!email.trim()}
              className={`shrink-0 ${btnSecondary}`}
            >
              Find
            </button>
          </div>
          <p className={fieldHint}>
            They must have signed in at least once. The role attaches to an
            existing account.
          </p>
        </div>

        {searchedEmail && !lookup.isPending && !found && (
          <p className="text-[13px] text-[var(--warning)]">
            No account for {searchedEmail}. Ask them to sign in once, then look
            again.
          </p>
        )}

        {found && (
          <div className={`${object} p-5 space-y-5`}>
            <div>
              <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                {found.name ?? "Unnamed account"}
              </p>
              <p className={meta}>{found.email}</p>
              {found.existingRole && (
                <p className="mt-2 text-[13px] text-[var(--text-secondary)]">
                  Already {roleLabel(found.existingRole.role).toLowerCase()}
                  {found.existingRole.isActive ? "" : " (deactivated)"}
                  {found.existingRole.expiresAt
                    ? ` until ${termDate(found.existingRole.expiresAt)}`
                    : ""}
                </p>
              )}
            </div>

            {roleOptions.length > 1 ? (
              <fieldset>
                <legend className={fieldLabel}>Role</legend>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                  {roleOptions.map((option) => (
                    <button
                      key={option.id}
                      type="button"
                      onClick={() => setRole(option.id)}
                      aria-pressed={role === option.id}
                      className={`p-3 text-left rounded-[var(--radius-sm)] border transition-colors ${
                        role === option.id
                          ? "border-accent ring-1 ring-accent"
                          : "border-[var(--border-medium)] hover:border-[var(--border-hover)]"
                      }`}
                    >
                      <p className="text-sm font-semibold text-[var(--text-primary)]">
                        {option.label}
                      </p>
                      <p className={`${meta} mt-1`}>{option.hint}</p>
                    </button>
                  ))}
                </div>
              </fieldset>
            ) : (
              <p className="text-[15px] leading-relaxed text-[var(--text-secondary)]">
                {roleOptions[0]?.hint}
              </p>
            )}

            <button
              type="button"
              onClick={async () => {
                const target = found;
                if (!target) return;
                if (target.existingRole) {
                  if (
                    !(await confirmDialog({
                      title: "Change role",
                      body: `Change ${target.name ?? target.email} from ${roleLabel(target.existingRole.role)} to ${roleLabel(role)}?`,
                      confirmLabel: "Change role",
                    }))
                  ) {
                    return;
                  }
                  updateStaff.mutate({
                    adminId: target.existingRole.id,
                    role,
                    isActive: true,
                  });
                } else {
                  createStaff.mutate({ userId: target.id, role });
                }
              }}
              disabled={
                locked ||
                isSelf ||
                createStaff.isPending ||
                updateStaff.isPending
              }
              title={
                isSelf
                  ? "You cannot change your own role."
                  : locked
                    ? "Only a super admin can change this role."
                    : undefined
              }
              className={btnPrimary}
            >
              {found.existingRole
                ? "Change role"
                : roleOptions.length > 1
                  ? "Grant role"
                  : "Grant volunteer role"}
            </button>
            {isSelf && (
              <p className={fieldHint}>
                You cannot change your own role. Ask another super admin.
              </p>
            )}
            {locked && (
              <p className={fieldHint}>
                Only a super admin can change the{" "}
                {roleLabel(heldRole ?? "").toLowerCase()} role.
              </p>
            )}
          </div>
        )}

        {error && (
          <Alert size={13}>
            {error}
          </Alert>
        )}
        {notice && (
          <p role="status" className="text-[13px] text-[var(--success)]">
            {notice}
          </p>
        )}
      </section>

      <section className="mt-12 border-t border-[var(--border-subtle)] pt-8">
        <h2 className={`${sectionTitle} mb-4`}>Current staff</h2>
        {staffLoading ? (
          <p className={meta}>Loading…</p>
        ) : (staff?.items.length ?? 0) === 0 ? (
          <p className={body}>
            Nobody has a staff role yet. Find someone above to grant one.
          </p>
        ) : (
          <div className="border-t border-[var(--border-subtle)] divide-y divide-[var(--border-subtle)]">
            {staff?.items.map((row) => (
              <div
                key={row.id}
                className="py-3 flex items-center justify-between gap-3"
              >
                <div className="min-w-0">
                  <p
                    className={`flex items-center gap-2 text-[15px] font-semibold ${
                      row.isActive
                        ? "text-[var(--text-primary)]"
                        : "text-[var(--text-muted)]"
                    }`}
                  >
                    <span className="truncate">
                      {row.user?.name ?? "Unnamed account"}
                    </span>
                    {!row.isActive && (
                      <span className={`shrink-0 ${status("neutral")}`}>
                        Deactivated
                      </span>
                    )}
                  </p>
                  <p className={`${meta} truncate`}>{row.user?.email}</p>
                  <p className={meta}>
                    {roleLabel(row.role)}
                    {row.expiresAt
                      // oxlint-disable-next-line react/purity
                      ? toDate(row.expiresAt) < new Date()
                        ? ` · expired ${termDate(row.expiresAt)}`
                        : ` · until ${termDate(row.expiresAt)}`
                      : ""}
                  </p>
                </div>
                {row.userId === myUserId ? (
                  <span className={`${meta} shrink-0`}>You</span>
                ) : (
                  mayChange(row.role) && (
                    <button
                      type="button"
                      onClick={async () => {
                        setNotice(null);
                        setError(null);
                        const who = row.user?.name ?? row.user?.email ?? "this person";
                        if (
                          row.isActive &&
                          !(await confirmDialog({
                            title: "Deactivate staff member",
                            body: `Deactivate ${who} (${roleLabel(row.role)})? They lose this role straight away.`,
                            confirmLabel: "Deactivate",
                            tone: "danger",
                          }))
                        ) {
                          return;
                        }
                        updateStaff.mutate({
                          adminId: row.id,
                          isActive: !row.isActive,
                        });
                      }}
                      disabled={updateStaff.isPending}
                      className={`${row.isActive ? btnDanger : btnSecondary} shrink-0`}
                    >
                      {row.isActive ? "Deactivate" : "Reactivate"}
                    </button>
                  )
                )}
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
