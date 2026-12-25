# Admin tools

Staff run the club from `/admin`. This page covers who counts as staff, how roles are granted, what the admin router and layout do, the audit trail, and an index of the staff pages with where each is documented. It is for officers who appoint volunteers and for developers adding a staff-only feature.

There is no public admin signup. The first super admin is granted in the database after signing in once; see [Getting started](../getting-started.md). The gates themselves are the `ACCESS_*` levels each method names in its proto (`ACCESS_ADMIN`, `ACCESS_SCANNER`, `ACCESS_SUPER_ADMIN`, ...), defined in `packages/contract/proto/query/v1/options.proto` and enforced in `apps/api/internal/rpc/access.go`.

## Roles

Stored in `admin.role` (table `admin`, defined in `apps/api/db/migrations/00001_baseline.sql`), one row per user, with `is_active` and an optional `expires_at`.

| Role | Staff? | What it can do |
| --- | --- | --- |
| `super_admin` | Yes | Everything, including granting any role, setting project leaders, and deleting hackathons |
| `admin` | Yes | Every staff method that is not super-admin only. May grant and revoke `volunteer` |
| `moderator` | Yes | Same gates as `admin` (the code treats the three as one tier, `staffRoles` in `apps/api/internal/auth/roles.go`) |
| `volunteer` | No | Scanner gate only: scan badges and club passes, sell at the store table. Rejected by `ACCESS_ADMIN`. No access to admin pages |
| `bug_tester` | Read-only | Opens every admin page and runs staff queries. Every write behind `ACCESS_ADMIN` or `ACCESS_SCANNER` is refused |

Details that matter:

- `expires_at` is a fixed-term appointment. `NULL` is standing. An expired row counts as no admin row everywhere, including inside the role cache (the gates keep the row 5 seconds), because the check runs after the cache read (`auth.Expired`). The staff page still lists it so the term can be renewed.
- `staffRoles` is an allow-list on purpose (mirrored for the browser in `apps/web/lib/staff-role.ts`). A role added later is not full staff by default.
- `permissions` is a text array stored on the row and returned by `AdminService.IsAdmin` and the portal context. No method reads it to allow or deny anything today.
- Bug testers are held read-only by the access check on a method's idempotency level (`isRead` in `apps/api/internal/rpc/access.go`: only a method marked `NO_SIDE_EFFECTS` passes), so a new write behind `ACCESS_ADMIN` is covered without its author remembering. They also cannot call `AdminService.List` or `AdminService.FindUserByEmail`, since `/admin/staff` is hidden from them and they cannot manage appointments or confirm accounts exist.

### Who may change roles (`mayManage`)

| Caller | May create, update or remove |
| --- | --- |
| `super_admin` | Any role, `permissions`, active flag, term |
| Any other staff | Only `volunteer` rows, and never `permissions` |

Both ends are checked on `update`: the role being set and the role the target holds. Without that, a plain admin could "grant volunteer" to a super admin and demote them. Also enforced:

- You cannot deactivate or remove your own account.
- The last active, unexpired super admin cannot be demoted, deactivated or have a term ended.

Note that the role methods sit behind `ACCESS_ADMIN` plus this check (`mayManage` in `apps/api/internal/rpc/admin/admin.go`), not behind `ACCESS_SUPER_ADMIN`. `ACCESS_SUPER_ADMIN` is used for `InitiativeService.SetLeader`, hackathon deletion (`HackathonService.Delete`) and judge removal (`JudgeService.Remove`).

## `AdminService` (`admin.proto`)

| Method | Gate | Purpose |
| --- | --- | --- |
| `IsAdmin` | signed in | `{ isAdmin, role, permissions }` for the caller. Cached 60s. `isAdmin` is false for volunteers, bug testers and expired rows |
| `List` | admin (not bug tester) | Full staff and volunteer roster with user details, newest first. Cached 60s |
| `FindUserByEmail` | admin (not bug tester) | Exact email match only, returns the user and any existing admin row. Not a search, so it cannot enumerate accounts |
| `Create` | admin + `mayManage` | Grants a role to an existing user. Optional `permissions` (max 50, 100 chars each) and `expiresAt`. `invalid_argument` if they already have a row |
| `Update` | admin + `mayManage` | Role, permissions, `isActive`, `expiresAt` (`null` makes it standing) |
| `Remove` | admin + `mayManage` | Deletes the row |
| `AnalyticsOverview` | admin | Participants, club events, live hackathons, and today's hackathon badge scans and club door check-ins. Today starts at midnight Eastern. Cached 15s |
| `HackathonLive` | admin | Per live edition counts (`metrics.LiveHackathons`). Cached 15s |
| `Growth` | admin | 12 months of new members and bootcamp enrolments, plus per-term bootcamp totals. Cached 300s |

Every change evicts the target's admin cache keys, `admins:list` and the portal context so the sidebar updates at once, then writes an audit row.

The staff page `/admin/staff` uses `create`, `findUserByEmail`, `list` and `update`. Nothing in the UI calls `remove`; staff are deactivated instead.

## The audit trail

`Recorder.Record(ctx, audit.Entry{UserID, Action, ResourceID, Severity, Metadata})` in `apps/api/internal/audit/audit.go` writes to `audit_logs` (defined in `apps/api/db/migrations/00001_baseline.sql`; insert in `apps/api/db/queries/audit.sql`).

| Severity | Used for |
| --- | --- |
| `info` | Routine staff actions, such as a positive points adjustment |
| `warn` | Role changes, mass emails, negative adjustments, store voids |
| `critical` | Irreversible or forced actions: hand grant/revoke of membership, hackathon delete, deleting an event with check-ins, withdrawing a project in judging, Devpost replace import, reopening a grade, judging resets |

Rules:

- Written **after** the action, never inside its transaction. A failed audit insert inside a Postgres transaction would turn the commit into a silent rollback.
- Best effort. A logging failure is printed to the server log and never fails the action.
- Retention is tied to writes. At most once an hour per process, a write also deletes non-critical rows older than 90 days and critical rows older than 365 days.
- The rate limiter's security events share the table (`apps/api/internal/guard/events.go`).

There is no audit service and no admin page that reads this table. Staff read it with SQL.

Actions recorded include `admin.create`, `admin.update`, `admin.remove`, `member.adminGrant`, `member.adminRevoke`, `points.adjust`, `points.store.voidPurchase`, `points.store.deleteItem`, `hackathon.acceptWave`, `hackathon.sendMassAcceptanceEmails`, and judging actions such as `judging.dismissCheckInFlag`.

## The admin layout

`apps/web/app/(portal)/admin/layout.tsx` renders `components/portal/AdminLayout.tsx`, which wraps every `/admin` page. It reads the portal context, sends signed-out users to login and anyone for whom `canViewAdmin` is false (not staff and not a bug tester) back to `/dashboard`, and shows a "Read-only QA access" banner to bug testers. This is a convenience, not security: every method is gated on the server.

The sidebar for staff and bug testers is built in `apps/web/lib/portal-nav.ts`. Bug testers get the same links minus `/lead` and `/admin/staff`.

## Staff pages

| Route | Purpose | Documented in |
| --- | --- | --- |
| `/admin` | Club hub: create and edit events, QR, toggle check-in | [Club events](./events.md) |
| `/admin/attendees` | Redirects to `/admin?event=`: attendees live in Club events | [Club events](./events.md) |
| `/scan/club` | Club attendance charts and the pass scanner | [Club events](./events.md) |
| `/admin/members` | Search, grant, revoke, history | [Membership](./membership.md) |
| `/admin/staff` | Appoint staff, volunteers, bug testers, terms | this page |
| `/admin/analytics` | Overview, live editions, membership growth | this page |
| `/admin/initiatives` | Review proposals, appoint leaders, edit the website's project cards | [Teams](./teams.md) |
| `/admin/subteams` | Subteams and their applicants | [Teams](./teams.md) |
| `/admin/projects` | Hackathon submissions | [Teams](./teams.md) |
| `/admin/hackathons`, `/admin/hackathons/[id]` | Editions, attendees, waves, announcements, events, points and store | [Hackathons](./hackathons.md), [Points](./points.md), [Email](./email.md) |
| `/admin/judging` | Room judging | [Judging](../judging/README.md) |
| `/admin/bootcamp` | Bootcamp attendance and materials | [Bootcamp materials](../bootcamp-materials.md) |
| `/admin/semester` | When the next semester starts, what to get ready, and the switch that opens its projects | [New semester](../new-semester.md) |
| `/admin/resumes` | Resume book | [Resume book](../resume-book.md) |
| `/admin/setup` | Redirects to `/admin/judging` | none |
| `/scan` | Hackathon door desk, open to volunteers | [Points](./points.md) |

## Adding a staff-only feature

1. Give the method `option (query.v1.access) = ACCESS_ADMIN` (or `ACCESS_SCANNER` for door work, `ACCESS_SUPER_ADMIN` for destructive tier). Never use a bare `ACCESS_SIGNED_IN` for staff data; an admin-named procedure that was open to all once shipped. The server refuses to start when a method names no access level.
2. Mark a read `option idempotency_level = NO_SIDE_EFFECTS` and leave a write unmarked. Bug testers rely on that: they pass the staff levels for marked methods only.
3. Call `audit.Recorder.Record` after any change that cannot be undone or that grants something.
4. Evict the caches the change touches: name the key patterns in the method's `option (query.v1.evicts)`, and use `portalctx.ClearMembershipCaches` (`apps/api/internal/portalctx`) or `auth.ForgetAdmin` for a write the contract cannot name.
5. Add a Go test next to the handler, such as `apps/api/internal/rpc/admin/roster_test.go`. Each service's `access.golden` lists its methods with access level, read or write, and evictions, so a change to any of them shows as a diff.

## Code and tests

| What | Where |
| --- | --- |
| Service | `packages/contract/proto/query/v1/admin.proto`, `apps/api/internal/rpc/admin/admin.go`, queries in `apps/api/db/queries/admin.sql` |
| Gates | `packages/contract/proto/query/v1/options.proto`, `apps/api/internal/rpc/access.go`, `apps/api/internal/auth/roles.go`, `apps/api/internal/portalctx/portalctx.go` |
| Audit | `apps/api/internal/audit/audit.go`, `apps/api/db/queries/audit.sql` |
| Schema | tables `admin` and `audit_logs` in `apps/api/db/migrations/00001_baseline.sql` |
| Pages | `apps/web/app/(portal)/admin/`, `components/portal/AdminLayout.tsx` |
| Tests | `apps/api/internal/rpc/admin/` (`roster_test.go`, `refusals_test.go`, `list_test.go`, `analytics_test.go`, `growth_test.go`, `access_test.go`), `apps/api/internal/rpc/access_test.go`, `apps/api/internal/audit/audit_test.go`, `apps/api/internal/auth/` (`auth_test.go`, `cache_test.go`) |
