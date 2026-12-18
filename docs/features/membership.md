# Accounts, profiles and membership

Every person who signs in gets an account. Members are the subset who paid dues and still have time left on them. Signed-in users manage their profile in Settings. Staff grant or revoke memberships by hand when someone pays another way. The portal reads one cached payload, the portal context, to decide what each person sees.

Sign-in itself (Google, Discord, email code, sessions) is in [`@query/auth`](../packages/auth.md). Paying for dues is in [Payments](./payments.md). Tables are in the goose migrations in `apps/api/db/migrations` (`00001_baseline.sql`).

## Three separate things

| Thing | Table | Created by | Means |
| --- | --- | --- | --- |
| Account | `user`, `account`, `session` | Sign-in | You can use the portal and the hackathon side |
| Profile | `user_profile` (bio, website, location, `gt_email`) | `UserService.UpdateProfile` | Optional extras, nothing is gated on them |
| Membership | `member`, `membership_history` | A completed payment, or staff | Club benefits |

`MemberService.Register` writes a member row with `isActive: false` and no end date. It is a profile, not a membership. Only `membership.CreateOrUpdateMembership` (called after a payment) or a staff grant sets a term. A free `renew` method once let any signed-in user extend themselves, so there is none.

A person is a member when `isActive` is true and `membershipEndDate` is in the future. At least five places compute this and must agree: `portalctx.Fetch` (`apps/api/internal/portalctx/portalctx.go`), `MemberService.CheckStatus`, `MemberService.AdminSearch`, `ClubEventService.ScanMemberPass` and `ClubEventService.AttendanceMetrics`. A row whose date has passed is `hasLapsed`. A row switched off with a future date is a staff action, not a lapse.

Hackathon participation does not need membership. See [Hackathons](./hackathons.md).

## Joining and paying

```mermaid
flowchart TD
  A["Sign in: Google, Discord or email code"] --> B["MemberService.Register writes a profile<br/>isActive false, no end date"]
  B --> C["StripeService.CreatePaymentIntent<br/>price decided on the server"]
  C --> D["Stripe Payment Element in the browser"]
  D --> E["StripeService.ConfirmMembershipAfterPayment"]
  D --> F["Stripe webhook payment_intent.succeeded"]
  E --> G["stripe_payment row<br/>unique on session id"]
  F --> G
  G --> H["CreateOrUpdateMembership<br/>sets end date, history row"]
  H --> I["ClearMembershipCaches<br/>portal context refreshes"]
  J["Browser closed before confirm"] --> K["StripeService.ReconcileMyPayments<br/>searches Stripe by user id"]
  K --> G
  L["Paid as a guest or with another email"] --> M["SignInService.ClaimPayments,<br/>StripeService.AttemptAutoLink<br/>or LinkAccount"]
  M --> H
```

The confirm call and the webhook race on purpose. Both write the same synthetic session id (`pi_<intent id>`), so the unique index lets one win and the other do nothing. `PaymentGrantClaim` then inserts one `payment_grant` row per payment (`00003_payment_grant.sql`) and does nothing on conflict, so only one of those paths extends the term. Payments granted before that table existed have no row; reconcile still refuses a second grant of those through the `membership_history` check. Details of each path are in [Payments](./payments.md).

### What a payment grants

`membership.CreateOrUpdateMembership` in `apps/api/internal/membership/grant.go` is the one place a payment sets a term; staff grant/revoke (`MemberService.AdminGrant`, `MemberService.AdminRevoke`) are the only other writers. The sign-in claim (`SignInService.ClaimPayments`, through `LinkPaidPaymentByVerifiedEmail`), the email-code sign-in (`apps/api/internal/rpc/authjs/code.go`), `StripeService` and the Stripe webhook all reach it.

| Rule | Behaviour |
| --- | --- |
| Annual plan | End date is one year after the term start |
| Semester plan | End date is the end of the current semester (31 May or 31 Dec, 23:59:59.999 Eastern) |
| Renewing early | The new term starts where the old one ends, so no time is lost |
| Renewing after a lapse | The term starts today, with no credit for the gap |
| `AddOnOnly` ($10 bootcamp) | Stamps `bootcampMember` and `bootcampTerm` only. No new term, no history row. A no-op when there is no member row |
| No member row | Inserts the row with `memberType: "new"` and a `joined` history row |
| Any existing row, including a profile-only one from `MemberService.Register` | Sets `memberType: "continuous"`, adds 1 to `renewalCount`, adds a `renewed` history row |

A membership is keyed on the person, not on a hackathon edition. An older design tied it to an edition and every member read as lapsed the day a new edition opened. `membership_history` is the only record of which years someone was a member, because renewals overwrite `membershipEndDate`.

Bootcamp access is per semester. `membership.CurrentTerm` (`apps/api/internal/membership/terms.go`) returns `YYYY-spring` for January to May and `YYYY-fall` for June to December, in Eastern time. Bootcamp check-in compares `bootcampTerm` against the session's own term (`event.BootcampTerm`, else `CurrentTerm`, in `ClubEventService.CheckIn`), not the current term. See [Bootcamp materials](../bootcamp-materials.md).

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

It is cached 300 seconds per user under `portalctx.Key` (`user:<id>:portal`). Every method that changes membership, a staff role or a leader appointment evicts it: the membership writers (`MemberService`, `StripeService`, the Stripe webhook) call `portalctx.ClearMembershipCaches`, and `AdminService`, `JudgeService` and `InitiativeService` delete `portalctx.Key(userID)` themselves. The sign-in hook reaches Go through `SignInService.ClaimPayments`, which calls `ClearMembershipCaches` itself after it links a payment.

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
| `Update` | signed in | Phone, school, major and the URLs clear with an empty string and graduation year with `clear_graduation_year`; names, skills and interests are optional only |
| `CheckStatus` | signed in | The status object, cached 30s |
| `History` | signed in | Own last 50 `membership_history` rows. Cached 60s |
| `MyPass` | signed in | `passCode`, the UUID in the member's QR |
| `RotatePass` | signed in | New `passCode` via `gen_random_uuid()`. Kills a shared or photographed pass |
| `List`, `GetById` | admin | `List` is the active members directory (filters `isActive`), cached 60s per page, max 100 per page. `GetById` returns any member row, active or not. Both omit phone numbers |
| `AdminSearch` | admin | By email or name, up to 50 results. Refuses bug testers, since a hit confirms an account exists |
| `AdminHistory` | admin | Up to 100 history rows for one user |
| `AdminGrant` | admin | `months` from -24 to 24 (not 0) and a required `note`. Adds to whatever term is left. In one transaction under a row lock. Audit severity `critical` |
| `AdminRevoke` | admin | Sets `isActive` false and the end date to now. The row and history stay. Audit severity `critical` |

"admin" means `ACCESS_ADMIN`: full staff, plus read-only bug testers on reads (methods marked `NO_SIDE_EFFECTS`). Volunteers are rejected. `AdminGrant` on a user with no member row creates one (`firstName` and `lastName` are split from the account name by `membership.SplitName`) and refuses a negative `months` there.

## Pages

| Route | What |
| --- | --- |
| `/login` | Sign-in. One page for everyone, whatever `callbackUrl` says. Hides the Discord button when that provider is not registered |
| `/dashboard` | Home: a hackathon panel and a club panel, never mixed. Membership state links to `/club#membership`; no payment here |
| `/settings` | Tabs: profile (name, photo, bio, resume), membership, appearance, account. `MembershipTab` reads `MemberService` `Me`, `CheckStatus` and `History` and calls `Register` and `Update` |
| `/club` | The club page for everyone signed in: up next, check in (member pass for members, event QR scan for all), membership at `#membership` (status, or the folded pay or link block, `LinkStripeAccount`, which calls `StripeService.AttemptAutoLink`), your club, upcoming events, recent check-ins. `/checkin` redirects here and keeps `?code=` |
| `/admin/members` | Staff search, history, grant and revoke (`app/(portal)/admin/members/page.tsx`) |

Resume upload and the resume book are in [Resume book](../resume-book.md).

## Limits and edge cases

- A lapsed member keeps the member row and history. They see a renew prompt, not a join prompt.
- Months removed by `AdminGrant` can leave the term in the past. The row then reads as lapsed.
- A member with a year left who buys the bootcamp pays $10 and gets no extension. The server decides this from their own row, never from a client flag.
- A person can have one `member` row (`unique_member_per_user`).
- Staff reads of the member table drop `phoneNumber`.

## Code and tests

| What | Where |
| --- | --- |
| Protos and handlers | `packages/contract/proto/query/v1/user.proto` and `member.proto`; `apps/api/internal/rpc/user/` and `apps/api/internal/rpc/member/` |
| Portal context | `apps/api/internal/portalctx/portalctx.go`, query `PortalContextRows` in `apps/api/db/queries/user.sql` |
| Membership rules | `apps/api/internal/membership/` (`grant.go`, `terms.go`, `hackathon.go`), queries in `apps/api/db/queries/membership.sql` and `member.sql` |
| Schema | `apps/api/db/migrations/00001_baseline.sql` (`user`, `member`, `membership_history` and the rest) |
| Tests | Go tests next to the code under `apps/api/internal/`: `portalctx/portalctx_test.go`, `rpc/user/portal_test.go`, `membership/` (`grant_test.go`, `terms_test.go`, `link_test.go`), `rpc/member/` (`status_test.go`, `admin_test.go`, `profile_test.go`, `pass_test.go`, `directory_test.go`), `rpc/stripe/` (`webhook_test.go`, `reconcile_test.go`, `linking_test.go`, `race_test.go`) |
