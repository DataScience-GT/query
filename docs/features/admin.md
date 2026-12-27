# Admin tools

Staff run the club from `/admin`. Each server method names its access level in its proto (`ACCESS_ADMIN`, `ACCESS_SCANNER`, `ACCESS_SUPER_ADMIN`, ..., defined in `packages/contract/proto/query/v1/options.proto`), and `apps/api/internal/rpc/access.go` enforces it.

There is no public admin signup. The first super admin is granted in the database after they sign in once: see [Getting started](../getting-started.md).

## Roles

One row per user in the `admin` table (`apps/api/db/migrations/00001_baseline.sql`), with `role`, `is_active` and an optional `expires_at`.

| Role | Staff? | What it can do |
| --- | --- | --- |
| `super_admin` | Yes | Everything, including granting any role |
| `admin` | Yes | Every staff method that is not super-admin only. May grant and revoke `volunteer` |
| `moderator` | Yes | Same as `admin` (`staffRoles` in `apps/api/internal/auth/roles.go`) |
| `volunteer` | No | Scanner access for a hackathon, once an organizer has approved them and checked them in for that edition. No admin pages, no club door |
| `bug_tester` | Read-only | Opens every admin page except `/admin/staff` and runs staff reads. Every write behind `ACCESS_ADMIN` or `ACCESS_SCANNER` is refused |

- `expires_at` sets a fixed term; `NULL` is standing. An expired row counts as no row. The staff page still lists it so the term can be renewed.
- `staffRoles` is an allow-list, copied for the browser in `apps/web/lib/staff-role.ts`. A new role is not staff until it is added.
- `permissions` is stored and returned by `AdminService.IsAdmin` and the portal context. No method uses it to allow or deny anything.
- A method is a read only if it is marked `idempotency_level = NO_SIDE_EFFECTS`. Bug testers pass the staff levels for reads only, so a new unmarked write is closed to them by default.
- Bug testers cannot call `AdminService.List` or `FindUserByEmail`, so they cannot confirm which accounts exist.
- Judging results are for admins: bug testers cannot read them.
- Bug testers are refused lists of people (resume book, subteam applicants and roster, hackathon bans, event attendees, store lookup). Attendance, claim, check-in and waiting-guest views leave the addresses out for them.

### Who may change roles

The role methods need `ACCESS_ADMIN` plus `mayManage` (`apps/api/internal/rpc/admin/admin.go`):

| Caller | May create, update or remove |
| --- | --- |
| `super_admin` | Any role, `permissions`, active flag, term |
| Other staff | Only `volunteer` rows, and never `permissions` |

`Update` checks both the role being set and the role the target already holds, so a plain admin cannot demote a super admin. Also refused:

- Changing your own role. Ask another super admin.
- Deactivating or removing your own account.
- Demoting, deactivating or ending the term of the last active, unexpired super admin.

Only `InitiativeService.SetLeader`, `HackathonService.Delete` and `JudgeService.Remove` need `ACCESS_SUPER_ADMIN`.

## `AdminService`

| Method | Gate | Purpose |
| --- | --- | --- |
| `IsAdmin` | signed in | `isAdmin`, `role` and `permissions` for the caller. `isAdmin` is false for volunteers, bug testers and expired rows. Cached 60s |
| `List` | admin, not bug tester | All staff and volunteers, newest first. Cached 60s |
| `FindUserByEmail` | admin, not bug tester | Exact email match only. Returns the user and any admin row |
| `Create` | admin + `mayManage` | Gives an existing user a role. Optional `permissions` (up to 50, 100 characters each) and `expiresAt`. `invalid_argument` if they already have a row |
| `Update` | admin + `mayManage` | Role, permissions, `isActive`, `expiresAt` (`null` makes it standing) |
| `Remove` | admin + `mayManage` | Deletes the row. The portal does not use it; `/admin/staff` deactivates instead |
| `AnalyticsOverview` | admin | Hackathon participants, club events, open and running hackathons, and today's badge scans and club check-ins (from midnight Eastern). Cached 15s |
| `HackathonLive` | admin | Counts for each live hackathon. Cached 15s |
| `Growth` | admin | 12 months of new members and bootcamp joins, and bootcamp totals per term. Cached 300s |

A role change clears the person's cached access at once and is written to the audit trail. A volunteer change also updates their Discord volunteer role.

## The audit trail

`audit.Recorder.Record` (`apps/api/internal/audit/audit.go`) writes to the `audit_logs` table. No admin page shows it; read it with SQL.

| Severity | Used for |
| --- | --- |
| `info` | Routine staff actions, such as adding points |
| `warn` | Role changes, mass emails, removing points, voiding a sale |
| `critical` | Irreversible or forced actions: granting or revoking membership by hand, deleting a hackathon or an event with check-ins, withdrawing a project in judging, a Devpost replace import, reopening a grade, judging resets |

- Call it after the action, never inside its transaction. A failed audit insert inside a transaction turns the commit into a silent rollback.
- A logging failure goes to the server log and does not fail the action.
- Non-critical rows are deleted after 90 days and critical rows after 365. The cleanup runs during a write, at most once an hour per process.
- The rate limiter's security events share the table (`apps/api/internal/guard/events.go`).

## The admin layout

`components/portal/AdminLayout.tsx` wraps every `/admin` page. It sends signed-out users to login and everyone who is neither staff nor a bug tester to `/dashboard`, and shows bug testers a "Read-only QA access" banner. It is not security: the server checks every method. Staff links are built in `apps/web/lib/portal-nav.ts`.

## Staff pages

| Route | Purpose | Documented in |
| --- | --- | --- |
| `/admin` | Club events: create, edit, QR, check-in switch, attendees | [Club events](./events.md) |
| `/admin/attendees` | Redirects to `/admin` | [Club events](./events.md) |
| `/scan/club` | Club door: scan passes or enter an email | [Club events](./events.md) |
| `/admin/members` | Search, grant, revoke, history | [Membership](./membership.md) |
| `/admin/staff` | Staff, volunteers, bug testers, terms | this page |
| `/admin/analytics` | Overview, live hackathons, growth, club attendance | this page |
| `/admin/initiatives` | Proposals, project leaders, website project cards | [Teams](./teams.md) |
| `/admin/subteams` | Subteams and applicants | [Teams](./teams.md) |
| `/admin/projects` | Hackathon submissions | [Teams](./teams.md) |
| `/admin/hackathons`, `/admin/hackathons/[id]` | Editions, attendees, waves, announcements, events, points, store | [Hackathons](./hackathons.md), [Points](./points.md), [Email](./email.md) |
| `/admin/judging` | Room judging | [Judging](../judging/README.md) |
| `/admin/judging/interest` | Judge interest sign-ups | [Judge portal](./judge-portal.md#judge-interest-leads) |
| `/admin/bootcamp` | Bootcamp attendance and materials | [Bootcamp materials](../bootcamp-materials.md) |
| `/admin/semester` | Next semester dates, checklist, opening its projects | [New semester](../new-semester.md) |
| `/admin/resumes` | Resume book | [Resume book](../resume-book.md) |
| `/admin/setup` | Redirects to `/admin/judging` | |
| `/scan` | Hackathon check-in desk, volunteers included | [Points](./points.md) |

## Adding a staff-only feature

1. Give the method `option (query.v1.access) = ACCESS_ADMIN`, or `ACCESS_SCANNER` for door work, or `ACCESS_SUPER_ADMIN` for destructive actions. Never use `ACCESS_SIGNED_IN` for staff data. The server refuses to start if a method names no access level.
2. Mark a read `option idempotency_level = NO_SIDE_EFFECTS`. Leave a write unmarked, or bug testers can run it.
3. Call `audit.Recorder.Record` after any change that cannot be undone or that grants something.
4. Clear the caches the change touches: list the key patterns in `option (query.v1.evicts)`, and use `portalctx.ClearMembershipCaches` or `auth.ForgetAdmin` for keys the proto cannot name.
5. Add a Go test next to the handler. Each service's `access.golden` lists every method's access level, read or write, and cache evictions, so changing one shows in the diff.

## Code and tests

| What | Where |
| --- | --- |
| Service | `packages/contract/proto/query/v1/admin.proto`, `apps/api/internal/rpc/admin/`, `apps/api/db/queries/admin.sql` |
| Gates | `apps/api/internal/rpc/access.go`, `apps/api/internal/auth/roles.go`, `apps/api/internal/portalctx/portalctx.go` |
| Audit | `apps/api/internal/audit/audit.go`, `apps/api/db/queries/audit.sql` |
| Pages | `apps/web/app/(portal)/admin/`, `apps/web/components/portal/AdminLayout.tsx` |
| Tests | `apps/api/internal/rpc/admin/`, `apps/api/internal/rpc/access_test.go`, `apps/api/internal/audit/`, `apps/api/internal/auth/` |
