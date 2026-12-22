# Accounts, profiles and membership

Every person who signs in gets an account. Members are the subset who joined the club and still have time left on their membership. Membership is free: a signed-in person joins with one click, and the bootcamp is a free optional add-on. Signed-in users manage their profile in Settings, and staff can grant or revoke a membership by hand. The portal reads one cached payload, the portal context, to decide what each person sees.

Sign-in itself (Google, Discord, email code, sessions) is in [`@query/auth`](../packages/auth.md). Tables are in the goose migrations in `apps/api/db/migrations` (`00001_baseline.sql`).

## Three separate things

| Thing | Table | Created by | Means |
| --- | --- | --- | --- |
| Account | `user`, `account`, `session` | Sign-in | You can use the portal and the hackathon side |
| Profile | `user_profile` (bio, website, location, `gt_email`) | `UserService.UpdateProfile` | Optional extras, nothing is gated on them |
| Membership | `member`, `membership_history` | `MemberService.Join`, or staff | Club benefits |

`MemberService.Register` writes a member row with `isActive: false` and no end date. It is a profile, not a membership. Only `MemberService.Join` or a staff grant sets a term.

A person is a member when `isActive` is true and `membershipEndDate` is in the future. At least five places compute this and must agree: `portalctx.Fetch` (`apps/api/internal/portalctx/portalctx.go`), `MemberService.CheckStatus`, `MemberService.AdminSearch`, `ClubEventService.ScanMemberPass` and `ClubEventService.AttendanceMetrics`. A row whose date has passed is `hasLapsed`. A row switched off by staff is not a lapse.

Hackathon participation does not need membership. See [Hackathons](./hackathons.md).

## Joining

```mermaid
flowchart TD
  A["Sign in: Google, Discord or email code"] --> B["MemberService.Join<br/>one click, bootcamp optional"]
  B --> C{"Member row"}
  C -->|"none"| D["Insert the row, a year from today<br/>history: joined"]
  C -->|"profile only"| E["Switch it on, a year from today<br/>history: joined"]
  C -->|"lapsed"| F["A year from today<br/>history: renewed"]
  C -->|"running, 30 days or less left"| G["A year from the current end<br/>history: renewed"]
  C -->|"running, more than 30 days left"| H["Term unchanged<br/>returns the end date held"]
  C -->|"ended by staff"| I["permission_denied"]
```

| State of the member row | What `Join` does |
| --- | --- |
| No row | Inserts one with `memberType: "new"`, the names split from the account name by `membership.SplitName`, and a `joined` history row |
| Profile only (`isActive` false, no end date) | Switches it on. This is a first membership: `joined`, `memberType: "new"`, `renewalCount` unchanged |
| Lapsed | The new term starts today, with no credit for the gap. `renewed` history row, `memberType: "continuous"`, `renewalCount` up by one |
| Running, 30 days or less left | Adds a year to the current end date, so no time is lost. `renewed` history row, `memberType: "continuous"`, `renewalCount` up by one |
| Running, more than 30 days left | Leaves the term alone and returns the end date already held, so a double click cannot stack years |
| Ended by staff (`isActive` false with an end date) | Refused with `permission_denied` "An officer ended this membership. Contact an officer to rejoin." |

The rules are `membership.Join` in `apps/api/internal/membership/grant.go`. It is one transaction with the member row locked, and two first joins at once still produce one row and one history row. A successful call clears the membership caches.

Staff grant and revoke (`MemberService.AdminGrant`, `MemberService.AdminRevoke`) are the other writers of a term. A revoke, or a grant of negative months that leaves no time, switches the row off, so `Join` refuses it until staff grant months again.

A membership is keyed on the person, not on a hackathon edition. An older design tied it to an edition and every member read as lapsed the day a new edition opened. `membership_history` is the only record of which years someone was a member, because renewals overwrite `membershipEndDate`.

## The bootcamp add-on

The bootcamp is free and optional, one semester at a time. A member adds it from `/club/bootcamp`, or with their first join. Fall is taught in person. Spring is the recordings of the fall before, one week opening every week; see [Fall and spring](../bootcamp-materials.md#fall-and-spring).

- `BootcampService.SetEnrolled(true)` needs an active membership, else `permission_denied` "Join the club first. It is free." It sets `member.bootcamp_member` and stamps `member.bootcamp_term` with the current term.
- `BootcampService.SetEnrolled(false)` takes off this semester's enrollment: it clears both columns when `bootcamp_term` is the current term, and otherwise changes nothing, so an earlier semester's material stays.
- `MemberService.Join` with `bootcamp: true` adds it in the same transaction, including when the term is left unchanged. `bootcamp: false` never removes it.
- In spring, somebody whose `bootcamp_term` is the fall just before already has every week. `SetEnrolled(true)` refuses them with `failed_precondition` "You already have every Fall 2026 week.", and `Join` with `bootcamp: true` leaves the row as it is.
- Both directions are safe to repeat, lock the member row and clear the membership and bootcamp caches.
- A staff revoke, or a grant that leaves no time, clears it.

The semester comes from the date alone. `membership.CurrentTerm` (`apps/api/internal/membership/terms.go`) returns `YYYY-spring` from January 5 and `YYYY-fall` from July 25, at midnight Atlanta time, so January 1 to 4 is still last year's fall and summer is still spring. Nothing is stored or scheduled, and a change of semester moves no member into the next bootcamp and resets no membership. Staff can prepare the next semester ahead ([New semester](../new-semester.md)).

Bootcamp check-in compares `bootcampTerm` against the session's own term (`event.BootcampTerm`, else `CurrentTerm`, in `ClubEventService.CheckIn`), not the current term. What the enrollment opens is in [Bootcamp materials](../bootcamp-materials.md).

## Portal context

`UserService.GetPortalContext` returns what the sidebar, dashboard and admin layout gate on. `portalctx.Fetch` reads the `admin` row, the `judge` row, the `project_leader` row and the `member` row in one query (`PortalContextRows` in `apps/api/db/queries/user.sql`).

| Field | Source |
| --- | --- |
| `isAdmin` | Active, unexpired `admin` row with role `super_admin`, `admin` or `moderator` |
| `isScanner` | Any active, unexpired `admin` row, volunteers included |
| `isBugTester` | Role `bug_tester` (read-only QA) |
| `isJudge`, `judgeId`, `judgeName` | Active `judge` row |
| `isProjectLeader` | Active `project_leader` row, or staff |
| `member` | `isMember`, `isActive`, `hasLapsed`, `expiresAt`, `daysRemaining`, `memberType`, `renewalCount` |

It is cached 300 seconds per user under `portalctx.Key` (`user:<id>:portal`). Every method that changes membership, a staff role or a leader appointment evicts it: the membership writers call `portalctx.ClearMembershipCaches`, and `AdminService`, `JudgeService` and `InitiativeService` delete `portalctx.Key(userID)` themselves.

`portalctx.ResolveHackathonID` (same file) picks the default hackathon when none is named: the edition running now (status not draft or announced, start <= now <= end), else the newest by start date whose status is not draft or announced, cached 60 seconds.

## Methods

Gates are the `ACCESS_*` values of the `(query.v1.access)` option on each method (`packages/contract/proto/query/v1/options.proto`), enforced in `apps/api/internal/rpc/access.go`. In the tables, "signed in" is `ACCESS_SIGNED_IN` and "admin" is `ACCESS_ADMIN`.

### `UserService` (`apps/api/internal/rpc/user/`)

| Method | Gate | Notes |
| --- | --- | --- |
| `Me` | signed in | Name, image, profile fields. Cached 120s |
| `GetPortalContext` | signed in | See above. Cached 300s |
| `UpdateProfile` | signed in | At least one field. `image` and `website` must be valid URLs. The schemes `javascript:`, `data:`, `vbscript:` and `file:` are refused (a denylist, so an old `mailto:` entry does not block saving other fields). `gt_email` must end in `gatech.edu` (subdomains allowed), is lowercased, and is unique across accounts. `""` clears `website` and `gt_email`. A duplicate `gt_email` returns `already_exists` |
| `UpdateProfileImage` | signed in, `INPUT_UPLOAD` (2MB cap) | Base64 data URL, JPEG, PNG or WebP. The file signature is read, not trusted. Max 2000 x 2000 pixels. Stored in the `user.image` column |

Text limits: name 100, bio 500, website 500, location 200.

### `MemberService` (`apps/api/internal/rpc/member/`)

| Method | Gate | Notes |
| --- | --- | --- |
| `Me` | signed in | Own member row or `null`. Cached 60s, negatives included |
| `Register` | signed in | Creates the profile row. `invalid_argument` if one exists. Names allow letters from any script, spaces, hyphens, apostrophes. Graduation year 2024 to 2035. Up to 20 skills and 20 interests, 50 chars each |
| `Join` | signed in | See [Joining](#joining). Takes `bootcamp`, returns `membership_end_date` |
| `Update` | signed in | Phone, school, major and the URLs clear with an empty string and graduation year with `clear_graduation_year`; names, skills and interests are optional only |
| `CheckStatus` | signed in | The status object, cached 30s |
| `History` | signed in | Own last 50 `membership_history` rows. Cached 60s |
| `MyPass` | signed in | `passCode`, the UUID in the member's QR |
| `RotatePass` | signed in | New `passCode` via `gen_random_uuid()`. Kills a shared or photographed pass |
| `List`, `GetById` | admin | `List` is the active members directory (`isActive` and `membershipEndDate` in the future), cached 60s per page, max 100 per page. `GetById` returns any member row, active or not. Both omit phone numbers |
| `AdminSearch` | admin | By email or name, up to 50 results. Refuses bug testers, since a hit confirms an account exists |
| `AdminHistory` | admin | Up to 100 history rows for one user |
| `AdminGrant` | admin | `months` from -24 to 24 (not 0) and a required `note`. Adds to whatever term is left. In one transaction under a row lock. Audit severity `critical` |
| `AdminRevoke` | admin | Sets `isActive` false and the end date to now, and takes off the bootcamp. The row and history stay. Audit severity `critical` |

"admin" means `ACCESS_ADMIN`: full staff, plus read-only bug testers on reads (methods marked `NO_SIDE_EFFECTS`). Volunteers are rejected. `AdminGrant` on a user with no member row creates one (`firstName` and `lastName` are split from the account name by `membership.SplitName`) and refuses a negative `months` there.

## Pages

| Route | What |
| --- | --- |
| `/login` | Sign-in. One page for everyone, whatever `callbackUrl` says. Hides the Discord button when that provider is not registered |
| `/dashboard` | Home: a hackathon panel and a club panel, never mixed. A non-member gets a "Join the club" (or "Renew") button to `/club#membership`. The sidebar adds Club once they are a member, lapsed or a project leader |
| `/settings` | Tabs: profile (name, photo, bio, resume), membership, appearance, account. `?tab=membership` opens the membership tab. `MembershipTab` reads `MemberService` `Me` and `History` and calls `Register` and `Update`, which also sets the member's first and last name |
| `/club` | The club page for everyone signed in: up next, check in (member pass for members, event QR scan for all), membership at `#membership` (status, plus the free join, or renewal in the last 30 days), your club, upcoming events, recent check-ins. `/checkin` redirects here and keeps `?code=` |
| `/club/bootcamp` | Add or remove this semester's bootcamp. Then, in fall, the meeting details, attendance and materials; in spring, the recordings opened so far |
| `/admin/members` | Staff search, history, grant and revoke (`app/(portal)/admin/members/page.tsx`) |

Resume upload and the resume book are in [Resume book](../resume-book.md).

## Limits and edge cases

- A lapsed member keeps the member row and history. They see a renew prompt, not a join prompt.
- Months removed by `AdminGrant` can leave the term in the past. The row is then switched off.
- A person can have one `member` row (`unique_member_per_user`).
- Staff reads of the member table drop `phoneNumber`.
- Officers who want someone out use "End membership". Shortening a term to a few days instead lets the person renew.
- Ending a membership is per account.

## Historical tables

`stripe_payment`, `payment_grant` and `user_account_link` are in the database with their rows. No code reads or writes them. They are the record of money the club has taken, so no migration drops them.

## Code and tests

| What | Where |
| --- | --- |
| Protos and handlers | `packages/contract/proto/query/v1/user.proto`, `member.proto` and `bootcamp.proto`; `apps/api/internal/rpc/user/`, `member/` and `bootcamp/` |
| Portal context | `apps/api/internal/portalctx/portalctx.go`, query `PortalContextRows` in `apps/api/db/queries/user.sql` |
| Membership rules | `apps/api/internal/membership/` (`grant.go`, `terms.go`, `hackathon.go`), queries in `apps/api/db/queries/membership.sql` and `member.sql` |
| Schema | `apps/api/db/migrations/00001_baseline.sql` (`user`, `member`, `membership_history` and the rest) |
| Tests | Go tests next to the code under `apps/api/internal/`: `portalctx/portalctx_test.go`, `rpc/user/portal_test.go`, `membership/`, `rpc/member/`, `rpc/bootcamp/` |
