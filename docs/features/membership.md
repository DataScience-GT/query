# Accounts, profiles and membership

Everyone who signs in gets an account. A member is someone who joined the club and still has time left. Membership is free: a signed-in person joins with one click, and the bootcamp is a free optional add-on. Staff can also grant or revoke a membership by hand.

Sign-in (Google, Discord, email code, sessions) is in [`@query/auth`](../packages/auth.md). Tables are in `apps/api/db/migrations`.

## Three separate things

| Thing | Table | Created by | Means |
| --- | --- | --- | --- |
| Account | `user`, `account`, `session` | Sign-in | You can use the portal and the hackathon side |
| Profile | `user_profile` (bio, website, location, `gt_email`) | `UserService.UpdateProfile` | Optional extras, nothing is gated on them |
| Membership | `member`, `membership_history` | `MemberService.Join`, or staff | Club benefits |

`MemberService.Register` writes a member row with `isActive: false` and no end date. That is a profile, not a membership. Only `Join` or a staff grant sets a term.

A person is a member when `isActive` is true and `membershipEndDate` is in the future. A row whose date has passed is `hasLapsed`. A row switched off by staff is not a lapse. Several places compute this in SQL and Go: search for `membership_end_date` before you change the rule.

Hackathons do not need membership. See [Hackathons](./hackathons.md).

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

| Member row | What `Join` does |
| --- | --- |
| None | Inserts one with `memberType: "new"`, names split from the account name, and a `joined` history row |
| Profile only | Switches it on: `joined`, `memberType: "new"`, `renewalCount` unchanged |
| Lapsed | New year from today, no credit for the gap. `renewed`, `memberType: "continuous"`, `renewalCount` up by one |
| Running, 30 days or less left | Adds a year to the current end date. `renewed`, `memberType: "continuous"`, `renewalCount` up by one |
| Running, more than 30 days left | Nothing changes and the current end date is returned, so a double click cannot stack years |
| Ended by staff (inactive, with an end date) | `permission_denied` "An officer ended this membership. Contact an officer to rejoin." |

The rules are `membership.Join` in `apps/api/internal/membership/grant.go`: one transaction with the member row locked. Two first joins at once still produce one row and one history row.

A staff revoke, or a grant of negative months that leaves no time, switches the row off. `Join` then refuses until staff grant months again.

Renewals overwrite `membershipEndDate`, so `membership_history` is the only record of which years someone was a member.

## The bootcamp add-on

The bootcamp is free, optional and one semester at a time. A member adds it on `/club/bootcamp` or with their first join. Fall is taught in person. Spring is the recordings of the previous fall, one week opening each week: see [Fall and spring](../bootcamp-materials.md#fall-and-spring).

- `BootcampService.SetEnrolled(true)` sets `member.bootcamp_member` and `member.bootcamp_term` to the current term. Without an active membership: `permission_denied` "Join the club first. It is free."
- `SetEnrolled(false)` removes this semester's enrollment only. An earlier semester's enrollment stays, with its material.
- `MemberService.Join` with `bootcamp: true` adds it in the same transaction, even when the term is unchanged. `bootcamp: false` never removes it.
- In spring, someone enrolled in the fall just before already has every week. `SetEnrolled(true)` refuses with `failed_precondition` "You already have every Fall 2026 week.", and `Join` leaves their row as it is.
- A staff revoke, or a grant that leaves no time, removes it.

The semester comes from the date alone (`membership.CurrentTerm` in `apps/api/internal/membership/terms.go`):

- `YYYY-spring` from January 5, `YYYY-fall` from July 25, midnight Atlanta time.
- January 1 to 4 is still last year's fall. Summer is still spring.
- Nothing is stored or scheduled. A new semester enrolls nobody and resets no membership.

Staff can prepare the next semester ahead: see [New semester](../new-semester.md). Bootcamp check-in compares `bootcampTerm` with the session's own term, not the current one. What enrollment opens is in [Bootcamp materials](../bootcamp-materials.md).

## Portal context

`UserService.GetPortalContext` tells the portal what to show a person. One query (`PortalContextRows` in `apps/api/db/queries/user.sql`) reads the `admin`, `judge`, `project_leader` and `member` rows.

| Field | Source |
| --- | --- |
| `isAdmin` | Active, unexpired `admin` row with role `super_admin`, `admin` or `moderator` |
| `isScanner` | Any active, unexpired `admin` row, volunteers included |
| `isBugTester` | Role `bug_tester` |
| `isJudge`, `judgeId`, `judgeName` | Active `judge` row |
| `isProjectLeader` | Active `project_leader` row, or staff |
| `member` | `isMember`, `isActive`, `hasLapsed`, `expiresAt`, `daysRemaining`, `memberType`, `renewalCount` |

It is cached 300 seconds per user under `portalctx.Key`. Any method that changes membership, a staff role or a leader appointment must clear it: membership writers call `portalctx.ClearMembershipCaches`, others delete `portalctx.Key(userID)`.

`portalctx.ResolveHackathonID` picks the hackathon when none is named: the one running now, else the newest by start date, never a `draft` or `announced` one. Cached 60 seconds.

## Methods

In these tables "signed in" is `ACCESS_SIGNED_IN` and "admin" is `ACCESS_ADMIN`: full staff, plus bug testers on reads. Volunteers are refused. See [Admin tools](./admin.md#roles).

### `UserService`

| Method | Gate | Notes |
| --- | --- | --- |
| `Me` | signed in | Name, image and profile fields. Cached 120s |
| `GetPortalContext` | signed in | See above. Cached 300s |
| `UpdateProfile` | signed in | At least one field. `image` and `website` must be valid URLs, and `javascript:`, `data:`, `vbscript:` and `file:` are refused. `gt_email` must end in `gatech.edu` (subdomains allowed), is lowercased and is unique across accounts (`already_exists`). `""` clears `website` and `gt_email` |
| `UpdateProfileImage` | signed in | Base64 data URL (2MB cap), JPEG, PNG or WebP, at most 2000 x 2000 pixels. The file header is read, not trusted. [Stored](#profile-photos) in the photo bucket, or in `user.image` without one |

Text limits: name 100, bio 500, website 500, location 200.

### `MemberService`

| Method | Gate | Notes |
| --- | --- | --- |
| `Me` | signed in | Own member row or `null`. Cached 60s |
| `Register` | signed in | Creates the profile row; `invalid_argument` if one exists. Names allow letters of any script, spaces, hyphens and apostrophes. Graduation year 2024 to 2035. Up to 20 skills and 20 interests, 50 characters each |
| `Join` | signed in | See [Joining](#joining). Takes `bootcamp`, returns `membership_end_date` |
| `Update` | signed in | A field left out is unchanged. `""` clears phone, school, major and the links, `clear_graduation_year` clears the year, and an empty list clears skills or interests |
| `CheckStatus` | signed in | Membership status. Cached 30s |
| `History` | signed in | Own last 50 history rows. Cached 60s |
| `MyPass` | signed in | `passCode`, the UUID in the member's QR |
| `RotatePass` | signed in | New `passCode`. Use it when a pass was shared or photographed |
| `List` | admin | The directory of active members, 100 per page at most, cached 60s. No phone numbers |
| `AdminSearch` | admin | By email or name, up to 50 results. Refuses bug testers, since a hit confirms an account exists |
| `AdminHistory` | admin | Up to 100 history rows for one user |
| `AdminGrant` | admin | `months` from -24 to 24, not 0, and a required `note`. Adds to the time left. With no member row it creates one, and negative months are refused. Audit severity `critical` |
| `AdminRevoke` | admin | Ends the membership now and removes the bootcamp. The row and history stay. Audit severity `critical` |

To put someone out, use "End membership" (`AdminRevoke`). A membership that is only shortened can be renewed by the person.

## Pages

| Route | What |
| --- | --- |
| `/login` | Sign-in. Hides the Discord button when that provider is not set up |
| `/dashboard` | Home. Someone in neither the club nor a hackathon gets the Join page. Someone with only a hackathon gets one "Join the club" line |
| `/settings` | Tabs: profile (with resume), membership, appearance, account. `?tab=membership` opens the membership tab. Someone with only a hackathon sees no membership tab unless the link asks for it |
| `/club` | Upcoming events, check-in (member pass and event QR scan), membership (`#membership`: status, free join, renewal in the last 30 days), your club, recent check-ins |
| `/checkin` | With `?code=`, confirms a door QR. Without it, redirects to `/club#checkin` |
| `/club/bootcamp` | Add or remove this semester's bootcamp. In fall: meeting details, attendance and materials. In spring: the recordings opened so far |
| `/admin/members` | Staff search, history, grant and revoke |

Resume upload and the resume book are in [Resume book](../resume-book.md).

## Profile photos

With `PHOTO_BUCKET` set, `UpdateProfileImage` writes the photo to `photos/<owner>-<random>.<type>` in that bucket and stores `/api/photo/<name>` in `user.image`, so the queries that read the column carry a short link and not the picture. Without it, the data URL goes into the column. Older data URLs keep showing either way, as do Google and other provider URLs. [`queryctl move-photos`](../operations/deployment.md#profile-photo-bucket) moves the old ones.

- `/api/photo/<name>` forwards to the Go route `/files/photo/<name>`, which reads the bucket and never the database.
- Anyone who has a link can open it, signed in or not. The name holds 128 random bits and is only handed out where the photo was before, which includes the public project rosters (`HackathonContentService.Projects`).
- Browsers cache a photo for a year. Shared caches do not keep it.
- Every upload gets a new name. Replacing a photo writes the row first and then deletes the old object, so a failure leaves an unused object. A list cached from before the change can show a missing photo until it expires, a few minutes at most.
- `<owner>` comes from the user id, and only that user's own photos are ever deleted.

| What | Where |
| --- | --- |
| Storage, serving, the move | `apps/api/internal/photos` |
| Web route | `apps/web/app/(portal)/api/photo/[name]/route.ts` |

## Historical tables

Migration `00017_drop_unused_tables` drops the old payment tables: `stripe_payment`, `payment_grant` and `user_account_link`. The club decided on 2027-01-01 that it doesn't need a copy of the rows.

## Code and tests

| What | Where |
| --- | --- |
| Protos and handlers | `packages/contract/proto/query/v1/user.proto`, `member.proto`, `bootcamp.proto`; `apps/api/internal/rpc/user/`, `member/`, `bootcamp/` |
| Portal context | `apps/api/internal/portalctx/portalctx.go` |
| Membership rules | `apps/api/internal/membership/`, queries in `apps/api/db/queries/membership.sql` and `member.sql` |
| Schema | `apps/api/db/migrations/00001_baseline.sql` |
| Tests | Next to the code: `apps/api/internal/portalctx/`, `membership/`, `rpc/user/`, `rpc/member/`, `rpc/bootcamp/` |
