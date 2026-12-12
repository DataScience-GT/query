# Judging setup

Everything an organiser does before judging day: get projects in, sort them into challenges, build rooms and tables, fix a rubric, line up judges, and open judging. Used by staff admins in the judging console at `/admin/judging/[hackathonId]`. Back to the [judging overview](./README.md).

The console is one page with sections kept in the URL hash (`SECTIONS` in `sites/mainweb/components/admin/judging/shared.tsx`): Checklist, Projects, Challenges, Rooms, Rubric, State and launch, Schedule, Claims, Results, Announcements, Danger zone. Officer screens poll every 10 seconds (`OFFICER_POLL_MS`).

All organiser methods are `ACCESS_ADMIN` and live in `JudgingAdminService` (`packages/contract/proto/query/v1/judging_admin.proto`, handlers in `sites/backend/internal/rpc/judgingadmin/`) unless noted. Writes that change the shape of an edition first take a row lock on `judging_config` (`LockEdition` in `sites/backend/internal/judging/intake/challenges.go`), so two organiser screens cannot race each other.

## Config and state

`judging_config` has one row per edition, created on first use by `EnsureConfig` (`sites/backend/internal/judging/config.go`).

| Column | Meaning |
| --- | --- |
| `state` | `draft`, `open` or `closed` |
| `show_all_scores` | Member judges see every project's score, not only ones they judged. Guests never do. |
| `inventory_locked_at` | Set by the first room link or first claim. After it a Devpost import only adds. |
| `groups_initialized_at` | The starter groups were made once |
| `itinerary_published` | Hackers see times and rooms |
| `emergency_mode` | Schedule fell over: hackers get project lookup, roster and feedback hide |
| `claims_started_at` | The first claim |
| `auto_rebalance` | Move presentations off judges who left or went quiet. Default on. See [adaptive](./adaptive.md). |

State changes go through `SetState`, checked by `StateChangeProblem` (`sites/backend/internal/judging/checklist.go`):

- `draft` to `open` needs at least one rating question in the rubric.
- `open` and `closed` swap freely. `closed` cannot be reached from `draft`.
- Back to `draft` is refused once any evaluation or draft exists. Use `DropEvaluations` from the danger zone instead.

`open` is when judges may submit and edit. While closed, evaluations are read-only, though `ReopenGrade` and `SetPrizeEligibility` still work.

`JudgingAdminService.Overview` feeds the console header: counts of projects, challenges, rooms, evaluations, announcements and seated judges, plus the `locks` for challenge structure and rubric.

## Getting projects in

Two sources, both landing in `judging_entry` with a `source` of `devpost` or `portal`.

### Devpost import

`ImportDevpost` (`ACCESS_ADMIN`, with `INPUT_TEXT_UPLOAD`) takes the CSV text from the client. Parsing is pure and lives in `sites/backend/internal/judging/intake/devpost.go`; applying it is `intake/import.go` in the same folder.

- The export has one row per project and opt-in prize. Rows are grouped by `Submission Url`; copies must agree on submitter and content or the project is held back rather than guessed at.
- Required columns include `Project Title`, `Submission Url`, `Project Status`, `Submitter Email` and `Additional Team Member Count`. A missing column, a non-CSV file or an unclosed quote fails the whole file (`FileError`). The size cap is `DevpostMaxBytes` (10 MB).
- Each `Opt-In Prize` label becomes a challenge. A label containing a group's `import_label_match` (for example "MLH") is filed under that group.
- Mode `automatic` replaces the Devpost projects until anything depends on them (a room link, a claim, a score or a saved schedule), then only adds. Mode `replace` is refused once claims started, a schedule is saved, or scores exist. If room links are out it also needs the hackathon name typed and signs every guest judge out (`PlanImport`).
- A replacement may not leave an active room without projects (`assertRoomsKeepProjects`).
- Re-importing the same file finds its rows again through the unique index on `(hackathon_id, submission_url)`. The audit log records counts and a short hash of the file, never the file, since it holds hackers' emails.

### Portal submissions

`PromoteSubmissions` copies hackathon projects with status `submitted`, `judging` or `winner` that an admin has not withdrawn. It is safe to re-run as late submissions land. A project already promoted is skipped, including one an organiser removed. Team members arrive already linked to their accounts, so nobody has to claim. Team submission itself is covered in [hackathons](../features/hackathons.md).

### Managing entries

`ListEntries` searches and filters (source, live or removed). `RemoveEntry` is a soft delete (`deleted_at`): evaluations keep pointing at it. It is refused while the project is on the saved schedule. `RestoreEntry` brings it back. A portal submission the team withdrew cannot be restored. `SetPrizeEligibility` pulls a project from prizes without touching judging: judges still score it, the schedule is unchanged, only placements and public results leave it out. `DismissCheckInFlag` clears a check-in rule flag that judges see on a project (flags come from `sites/backend/internal/checkin/flags.go`).

## Challenges

A challenge is a prize a project is judged for. Challenges form a shallow tree: a group (for example "MLH Challenges") holds children, and a child is judged the way its root is.

| Field | Effect |
| --- | --- |
| `mode` | `scheduled`, `unscheduled` or `remote`, see [two judging styles](./README.md#two-judging-styles) |
| `is_group` | Holds children |
| `is_general` | Every project is in it whether or not it opted in |
| `import_label_match` | New imported labels containing this text land under this group |

Methods: `InitializeGroups` (General and MLH Challenges, once per edition, even if an organiser later deletes them), `ListChallenges`, `CreateChallenge`, `UpdateChallenge`, `DeleteChallenge`, `SetEntryChallenges` (a project's opt-ins). Membership of a challenge's group and of every general challenge is derived and rebuilt (`RebuildDerivedMemberships`), never edited by hand.

Limits:

- `AssertStructureEditable` refuses regrouping, mode and general changes once a schedule is saved or any evaluation or draft exists. Renaming is still allowed.
- `DeleteChallenge` is refused while projects opted in, or rooms, appointments, evaluations or drafts reference it.
- Labels are trimmed, whitespace collapsed and compared case-insensitively.

## Rooms, tables and QR links

A station is a `judging_room` row with `kind` of `room` (own door) or `table` (a numbered table in a hall). Both are judged and scheduled the same way. Each serves one top-level challenge or group (`assertRoomChallenge`). A building (`judging_building`) is a hall; the scheduler needs it to plan walking time between presentations.

| Method | Does |
| --- | --- |
| `CreateBuilding`, `RenameBuilding`, `DeleteBuilding` | Halls |
| `CreateRoom`, `UpdateRoom`, `DeleteRoom`, `ReorderRooms` | Single stations. Names are unique per building among active stations. |
| `CreateTables` | Up to 200 tables in one call, slotted in number order. Numbering starts one past the hall's highest "Table N", archived tables included, unless `firstNumber` is given. Numbers already used by an active table are skipped and not made up at the end, so fewer than `count` tables can be created. |
| `SetRoomArchived`, `ArchiveRooms` | Archive a station. Refused while presentations are scheduled in it. See [adaptive](./adaptive.md). |
| `GenerateRoomLink`, `GenerateRoomLinks`, `RevokeRoomLink` | The QR link for a room |

Moving a room to another challenge or building is refused while presentations are scheduled in it. A new challenge changes what its guests may judge, so a live link is retired, which takes the room's name typed out.

### QR links

A room has at most one live link (`judging_room_link`). `GenerateRoomLink` retires the old link and revokes every unrevoked guest session in the room, whichever link those guests used; `GenerateRoomLinks` only fills rooms with none, so printed codes keep working. The first link anywhere calls `LockInventory` (`sites/backend/internal/judging/config.go`). The printable sheet is `/admin/judging/[hackathonId]/qr`.

The QR encodes `/judge/activate/<linkId>?sig=...` (`Signer` in `sites/backend/internal/judging/roomlink.go`). The signature is an HMAC of the link id keyed from `AUTH_SECRET`, with a domain prefix. It proves the link came from "generate link"; revoking the row is what ends it. `AUTH_SECRET` unset makes generation fail. The origin comes from `NEXTAUTH_URL` or `AUTH_URL` so a printed code does not depend on the host the organiser used.

Scanning is handled by `JudgingDeskService.ActivateRoomLink` (`ActivateRoomLink` in `sites/backend/internal/judging/principal.go`):

- A signed-in member judge is seated in the room and sent to `/judge/<hackathonId>`.
- Anyone else gets a guest session. The cookie `query_judging_guest` holds 32 random bytes; only the sha256 is stored in `judging_guest_session`. The session lasts 8 hours (`GuestSession`), and the cookie outlives it by 4 hours so a named guest scanning another room's code stays the same judge.
- The code is on the room's door, so a guest session cannot judge until an organizer lets that guest in. The guest gives a name, then waits on `GuestWaiting`. The Rooms tab lists named guests waiting, with the account each scanned on if they were signed in, and `AdmitGuest` (the "Let in" button) sets `admitted_at` on the session. A guest who scans another room's code keeps their admission unless they sign in as a different account.
- A signed-in scan stores the account on the session (`user_id`). A guest is refused any project that account is on, or the one signed in at the time of the request, by the same check member judges get.
- A revoked link, an archived room or a bad signature goes to `/judge/guest/invalid-link`.

## Judges

Judges are tracked per edition in `judging_judge` with a `kind`.

- Member judges apply and are approved in the judge portal; the roster lives in the `judge` and `judge_assignment` tables (see [judge-portal](../features/judge-portal.md)). The desk accepts a user with an active `judge` row for the edition, or any active staff admin (`ResolveMemberJudge` in `sites/backend/internal/judging/principal.go`). The `judging_judge` row is created the first time they reach the desk. A judge's preferred track from their application is used to highlight matching rooms in the room list.
- Guest judges need no setup beyond a room QR link. An organizer lets each one in on the Rooms tab.

Who grades which presentation is the scheduler's job: `AssignJudges` and `SetAssignedJudge` on `JudgingScheduleService`. See [scheduler](./scheduler.md).

## Rubric

`SaveRubric` replaces the rubric (up to 30 items). Items are either:

- `rating`: 1 to 5, always required.
- `response`: short text, required or not, with a `guest_visibility` of `public`, `optional` (the guest chooses) or `private` (organisers only). Member judges' responses are always public.

`JudgingHackerService.Feedback` returns every response whose stored public flag is set, from member and guest evaluations alike. A guest's response is public when the item is `public`, or `optional` and the guest ticked it. `private` responses, and items with no guest setting, are never shown to the team.

`RubricLockReason` fixes the rubric when any evaluation exists, when judging is no longer in draft, or while a schedule is saved. The reasons name the way out: reset to draft, drop the schedule, or drop evaluations.

## Launch switches and announcements

- `SetState` opens judging.
- `SetLaunch` sets `itinerary_published` and `emergency_mode`. Turning the itinerary on emails the teams once per off-to-on change (`Notifier.ItineraryPosted`, `sites/backend/internal/judging/notify.go`), decided by the row update (guarded by `itinerary_published = false`) so two clicks send once. Turning it off and on again sends again. It runs without being awaited and logs failures rather than returning them.
- `SetShowAllScores` and `SetAutoRebalance` (the latter on `JudgingScheduleService`).
- `SetAnnouncement` / `ClearAnnouncement` pin one message to all judges, or one room, with `includeGuests` and `isUrgent` flags. One current message globally and one per room.

## Claims

Hackers need a place on a project to see its itinerary. Portal submissions are linked already. Devpost projects list teammates by Devpost email (`sites/backend/internal/judging/claims.go`):

- `JudgingHackerService.MyClaim` and `ClaimByEmail`: a checked-in hacker whose portal email matches a listed teammate claims in one click.
- `SendClaimEmails` (admin, batches of 5): emails a one-time link to the Devpost address for people whose portal email differs. `ClaimByToken` consumes it. `ClaimLink` (admin) issues one for an organiser to copy into a message (audited, since it is a credential for someone's place). Links expire at the event end date.
- `Invite`: a claimed teammate adds another person, up to `MaxTeamSize` (4), counted as the larger of Devpost's number and the roster.
- `ClaimOverview` shows the organiser progress. The Claims section of the console is `components/admin/judging/claims/ClaimsPanel.tsx`.

Claim and itinerary calls require the hacker to be checked in to the hackathon. Claiming and inviting also refuse banned hackers (`RequireNotBanned` in `sites/backend/internal/rpc/access.go`).

## Launch checklist

`JudgingAdminService.Checklist` (`BuildChecklist` in `sites/backend/internal/judging/checklist.go`) returns these, in order:

| Item | Done when |
| --- | --- |
| Projects imported | At least one live project |
| Rubric and challenge groups ready | Starter groups created and at least one rating question |
| Rooms or tables set up for scheduled challenges | Every scheduled top-level challenge with projects has stations that each have a building and a live QR link; one station of such a challenge missing either fails the item. True when no scheduled challenge has projects, once any project exists. |
| Schedule saved | A `judging_schedule` row exists |
| Judging open | `state` is `open` |
| Claims started | A claim happened, or there are projects and none came from Devpost |
| Itinerary published | `itinerary_published` |

## Resets

The danger zone methods each need the hackathon's exact name typed and run in one transaction (`sites/backend/internal/judging/intake/resets.go`): `DropEvaluations`, `ResetProjects`, `DropRooms`, `ResetSetup`, `ResetLaunch`, `ResetAll`. Each is audit logged at `critical`. Entries are deleted outright, not soft-deleted.

## Tests

Go tests sit next to the code in `sites/backend/internal/judging/` and `sites/backend/internal/judging/intake/` (`devpost_test.go`, `import_test.go`, `challenges_test.go`, `rooms_test.go`, `resets_test.go`, `roomlink_test.go`, `checklist_test.go`, `claims_test.go`, `config_test.go`, `principal_test.go`); the handlers are tested in `sites/backend/internal/rpc/judgingadmin/` and `sites/backend/internal/rpc/judginghacker/`. They build their database from the goose migrations through `internal/testdb`. Console tests: `sites/mainweb/components/admin/judging/DangerZone.test.tsx` and `EntriesList.test.tsx`.
