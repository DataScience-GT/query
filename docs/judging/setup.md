# Judging setup

What an organiser does before judging day, in the console at `/admin/judging/[hackathonId]`.

The console sections are Checklist, Projects, Challenges, Rooms, Rubric, State and launch, Schedule, Claims, Results, Repo check, Announcements and Danger zone. Officer screens refresh every 10 seconds.

Organiser methods are in `JudgingAdminService` (`packages/contract/proto/query/v1/judging_admin.proto`, handlers in `apps/api/internal/rpc/judgingadmin/`) unless noted. Writes that change the shape of an edition lock its `judging_config` row, so two organisers cannot race.

## Config and state

`judging_config` has one row per edition, created on first use.

| Column | Meaning |
| --- | --- |
| `state` | `draft`, `open` or `closed` |
| `show_all_scores` | Member judges see every project's score, not only their own judged ones. Guests never do |
| `inventory_locked_at` | Set by the first room link or claim. After it a Devpost import only adds |
| `groups_initialized_at` | The starter groups were made |
| `itinerary_published` | Hackers see times and rooms |
| `emergency_mode` | For when the schedule fails: hackers get project lookup, and roster and feedback hide |
| `claims_started_at` | The first claim |
| `auto_rebalance` | Move presentations off judges who left or went quiet. Default on ([adaptive](./adaptive.md)) |

`SetState` changes the state:

- `draft` to `open` needs at least one rating question in the rubric.
- `open` and `closed` swap freely. `draft` cannot go to `closed`.
- Back to `draft` is refused once any evaluation or draft exists. Use `DropEvaluations` in the danger zone.

Judges submit and edit only while `open`. While closed, evaluations are read-only, but `ReopenGrade` and `SetPrizeEligibility` still work.

## Getting projects in

Projects land in `judging_entry` with a `source` of `devpost` or `portal`.

### Devpost import

`ImportDevpost` takes the CSV text (`intake/devpost.go` parses it, `intake/import.go` applies it, both under `apps/api/internal/judging/`).

- The export has one row per project and opt-in prize, grouped by `Submission Url`. Copies that disagree on submitter or content hold the project back.
- Required columns include `Project Title`, `Submission Url`, `Project Status`, `Submitter Email` and `Additional Team Member Count`.
- A missing column, a non-CSV file or an unclosed quote fails the whole file. The size limit is 10 MB.
- Each `Opt-In Prize` label becomes a challenge. A label containing a group's `import_label_match` (for example "MLH") goes under that group.
- Mode `automatic` replaces the Devpost projects until anything depends on them (a room link, claim, score or saved schedule). After that it only adds.
- Mode `replace` is refused once claims started, a schedule is saved or scores exist. If room links are out, it also needs the hackathon name typed, and it signs out every guest judge.
- A replacement may not leave an active room without projects.
- An import that only adds skips any project whose `Submission Url` is already there. Changed details are not updated.
- The audit log keeps counts and a short hash, never the file, which holds hackers' emails.

### Portal submissions

`PromoteSubmissions` copies projects with status `submitted`, `judging` or `winner` that an admin has not withdrawn. Re-run it for late submissions: already promoted projects are skipped, including ones an organiser removed. Team members arrive linked to their accounts, so they do not claim. See [hackathons](../features/hackathons.md) for submission.

### Managing entries

- `ListEntries` searches and filters.
- `RemoveEntry` is a soft delete, refused while the project is on the saved schedule. For a team that withdraws then, mark it ineligible for prizes instead. `RestoreEntry` undoes it, except for a portal submission the team withdrew.
- `SetPrizeEligibility` pulls a project from prizes. Judges still score it and the schedule is unchanged. Placements and public results leave it out.
- `DismissCheckInFlag` clears a check-in rule flag that judges see on a project.

## Challenges

A challenge is a prize a project is judged for. Challenges form a shallow tree: a group (for example "MLH Challenges") holds children, and a child is judged like its root.

| Field | Effect |
| --- | --- |
| `mode` | `scheduled`, `unscheduled` or `remote` ([two judging styles](./README.md#two-judging-styles)) |
| `is_group` | Holds children |
| `is_general` | Every project is in it, opted in or not |
| `import_label_match` | New imported labels containing this text go under this group |

Methods: `InitializeGroups` (General and MLH Challenges, once per edition, even if you delete them later), `ListChallenges`, `CreateChallenge`, `UpdateChallenge`, `DeleteChallenge`, `SetEntryChallenges` (a project's opt-ins). Membership of groups and general challenges is rebuilt automatically, never edited by hand.

Limits:

- Regrouping, mode and general changes are refused once a schedule is saved or any evaluation or draft exists. Renaming still works.
- `DeleteChallenge` is refused while projects opted in, or rooms, appointments, evaluations or drafts use it.
- Labels are trimmed, whitespace is collapsed, and they compare case-insensitively.

## Rooms, tables and QR links

A station is a `judging_room` of `kind` `room` (own door) or `table` (numbered table in a hall). Both are judged and scheduled the same way, and each serves one top-level challenge or group. A building is a hall. The scheduler uses it for walking time.

| Method | Does |
| --- | --- |
| `CreateBuilding`, `RenameBuilding`, `DeleteBuilding` | Halls |
| `CreateRoom`, `UpdateRoom`, `DeleteRoom`, `ReorderRooms` | Single stations. Names are unique per building among active ones |
| `CreateTables` | Up to 200 tables at once, in number order. Numbering starts after the hall's highest "Table N" (archived included) unless `firstNumber` is given. A number an active table already uses is skipped, so fewer than `count` can be made |
| `SetRoomArchived`, `ArchiveRooms` | Archive. Refused while presentations are scheduled there ([adaptive](./adaptive.md)) |
| `GenerateRoomLink`, `GenerateRoomLinks`, `RevokeRoomLink` | A room's QR link |

Moving a station to another challenge or building is refused while presentations are scheduled in it. A new challenge changes what its guests may judge, so it retires a live link, and you must type the room's name.

### QR links

A room has at most one live link. Print them at `/admin/judging/[hackathonId]/qr`.

- **`GenerateRoomLink` retires the old link and signs out every guest in the room.** Printed copies of the old code stop working.
- `GenerateRoomLinks` only fills rooms that have no link, so printed codes keep working.
- The first link anywhere sets `inventory_locked_at`.

The QR encodes `/judge/activate/<linkId>?sig=...`. The signature is an HMAC of the link id keyed from `AUTH_SECRET`, and generation fails without it. Revoking the link is what ends it. The origin is `NEXTAUTH_URL` or `AUTH_URL`, otherwise `https://datasciencegt.org`.

What a scan does:

1. A signed-out scanner is sent to sign in first. Any account works.
2. A member judge is sent to `/judge/<hackathonId>`, and seated in the room if checked in.
3. Anyone else gets a guest session, gives a name and waits. Organisers see waiting guests and their accounts on the Rooms tab and press "Let in" (`AdmitGuest`). Let in only people you expect, because the code is on the room's door.
4. A revoked link, an archived room or a bad signature goes to `/judge/guest/invalid-link`.

Guest sessions:

- A session lasts 8 hours, in the cookie `query_judging_guest`. Only the sha256 of its value is stored.
- The cookie lasts 4 hours longer. A guest who scans another room's code in that time, on the same account, stays the same judge and keeps admission.
- The desk answers a guest only while they are signed in as the account that scanned. Signing out removes the cookie; signing in again and scanning starts a new guest session.
- A guest cannot grade a project their account is on.

## Judges

- Member judges apply and are approved in the [judge portal](../features/judge-portal.md). The desk accepts a user with an active `judge` row for the edition, or any active staff admin. Rooms matching the track on their application are highlighted.
- Guest judges need only a room QR link. An organiser lets each one in.

The scheduler decides who grades each presentation (`AssignJudges`, `SetAssignedJudge` on `JudgingScheduleService`, [scheduler](./scheduler.md)).

## Rubric

`SaveRubric` replaces the rubric (up to 30 items):

- `rating`: 1 to 5, always required.
- `response`: short text, required or not, with a `guest_visibility` of `public`, `optional` (the guest chooses) or `private` (organisers only). Member judges' responses are always public.

Teams see public responses in their feedback. A guest response with `private`, or with no guest setting, is never shown to the team.

The rubric is locked once any evaluation exists, judging leaves draft, or a schedule is saved. To unlock it, reset to draft, drop the schedule, or drop evaluations, as the message says.

## Launch switches and announcements

- `SetState` opens judging.
- `SetLaunch` sets `itinerary_published` and `emergency_mode`. **Turning the itinerary on emails the teams**, once per off-to-on change. Off and on again sends again. A failed send is only logged.
- `SetShowAllScores`, and `SetAutoRebalance` (on `JudgingScheduleService`).
- `SetAnnouncement` and `ClearAnnouncement` pin one message to all judges or one room, with `includeGuests` and `isUrgent`. There is one current message globally and one per room.

## Claims

A hacker needs a place on a project to see its itinerary. Portal submissions are linked already. Devpost teammates are listed by their Devpost email:

- A checked-in hacker whose portal email matches claims in one click (`MyClaim`, `ClaimByEmail`).
- `SendClaimEmails` (admin, batches of 5) emails a one-time link to the Devpost address of people whose portal email differs. `ClaimByToken` uses it.
- `ClaimLink` issues a link for an organiser to copy. It is a credential for someone's place, so it is audited.
- Links expire at the event end date.
- `Invite` lets a claimed teammate add another, up to 4, counted as the larger of Devpost's number and the roster.
- `ClaimOverview` shows progress in the Claims section.

Claim and itinerary calls require hackathon check-in. Claiming and inviting also refuse banned hackers.

## Launch checklist

`JudgingAdminService.Checklist` returns these in order:

| Item | Done when |
| --- | --- |
| Projects imported | At least one live project |
| Rubric and challenge groups ready | Starter groups created and at least one rating question |
| Rooms or tables set up for scheduled challenges | Every scheduled top-level challenge with projects has at least one station, and all its stations have a building and a live QR link. Also done when no scheduled challenge has projects, once any project exists |
| Schedule saved | A schedule exists |
| Judging open | `state` is `open` |
| Claims started | A claim happened, or there are projects and none came from Devpost |
| Itinerary published | `itinerary_published` |

## Resets

**Resets delete data and cannot be undone.** Each needs the hackathon's exact name typed, runs in one transaction and is audited at `critical`: `DropEvaluations`, `ResetProjects`, `DropRooms`, `ResetSetup`, `ResetLaunch`, `ResetAll`. Projects are deleted outright, not soft-deleted.

## Tests

Tests sit beside the code in `apps/api/internal/judging/`, `apps/api/internal/rpc/judgingadmin/`, `apps/api/internal/rpc/judginghacker/` and `apps/web/components/admin/judging/__tests__/`.
