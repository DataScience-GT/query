# Judge portal

`JudgeService` (`packages/contract/proto/query/v1/judge.proto`, `apps/api/internal/rpc/judge/`) is the judge roster: people apply to judge an edition, organizers approve or add them, and approved judges get a Judge tab. Rooms, schedule, desk, scoring and results are the judging services: see [Judging](../judging/README.md).

## How it works

```mermaid
flowchart TD
  A["Signed-in user opens /judge"] --> B["JudgeService.Register"]
  B --> C["judge row, inactive, plus judge_assignment pending"]
  C --> D{"Organizer"}
  D -->|"SetActive true"| E["Approved: assignment approved, approval email asks them to accept"]
  D -->|"leave"| C
  F["Organizer adds by email: Create"] --> G["Active at once, added email"]
  E --> H["IsJudge true, Judge tab appears"]
  G --> H
  H --> I["Judging pages, see judging docs"]
  H --> J["Accept your spot on /judge: SetMyAttendance"]
```

1. **Apply.** `Register` creates a `judge` row with `is_active = false` and a `judge_assignment` with status `pending`.
2. **Approve.** An admin calls `SetActive`, and the assignment becomes `approved` (back to `pending` when revoked). The email goes out only when a judge changes from inactive to active. A failed email does not undo the approval.
3. **Walk-ins.** `Create` adds a sponsor or walk-in by email. They must have signed in once. They are active at once and get an "added as a judge" email.
4. **Accept the spot.** Judging is in person at Georgia Tech on Sunday, with no paid travel or lodging.
5. **Check in.** An approved judge cannot write at the judging desk until staff check them in.

### Accepting the spot

- `/judge` shows "Accept your spot" to an approved judge while the edition can still be edited.
- `SetMyAttendance` with yes sets `judge.spot_accepted_at`. No leaves it empty and records that they cannot attend. A yes before approval records attendance only.
- An organizer's yes (`SetCanAttendInPerson`) for an approved judge sets it too.
- `SetActive` false, or any later answer other than yes (`UpdateMyApplication`, `Register`, `SetCanAttendInPerson`), clears it.
- Nothing is gated on it. Judging, check-in and Discord work without it.
- An approved judge who has not answered is reminded by email, at most four times: see [Reminders to accept a spot](./hackathons.md#reminders-to-accept-a-spot). `judge.approved_at` is stamped on each new approval and cleared by `SetActive` false.
- The admin Judges tab shows who accepted, filters "Approved, not accepted" and exports it, and asks before approving someone who has not said they can attend.

### Checking judges in

The judge's desk shows a QR pass. Staff can:

- scan it on the Judges and volunteers desk (`HackathonCheckInService.ScanJudgePass`, `method: "scan"`),
- pick the judge's name there (`method: "manual"`), or
- press Check in on the Judges tab (`SetCheckedIn`, `manual`).

Rules:

- Only an approved judge can be checked in. A volunteer cannot check in their own judge row.
- A second check-in answers `already_exists` and keeps the first time.
- The hacker scanner refuses the pass: "This is a judge pass. Check judges and volunteers in on the judge and volunteer desk."
- Undoing a check-in, or `SetActive` false, clears `checked_in_at` and ends the judge's open seats. The audit log keeps who had checked them in.

See [Judging day](../judging/judging-day.md#entering-the-desk).

## Methods

| Method | Who | Purpose |
| --- | --- | --- |
| `IsJudge` | signed in | Whether the caller is an active judge; defaults to the current edition. Cached 60 seconds |
| `MyApplications`, `MyApplication` | signed in | The caller's applications, and the saved one to edit |
| `Register` | signed in, not banned | Apply |
| `UpdateMyApplication` | signed in, not banned | Edit the application. A blank optional field clears it |
| `SetMyAttendance` | signed in, not banned | The in-person answer, which accepts the spot |
| `List` | admin, not bug tester | Judges with user and assignment |
| `Create` | admin | Add a judge by email or user id |
| `SetActive` | admin | Approve or revoke |
| `ScheduleApprovals` | admin | Set or clear the date an approval takes effect |
| `SetCanAttendInPerson` | admin | Record an answer that came by email |
| `SetCheckedIn` | admin | Check in or undo. Audited as `judge.checkIn` and `judge.undoCheckIn` |
| `Remove` | super admin | Delete a judge |
| `InterestList` | admin, not bug tester | [Judge interest leads](#judge-interest-leads) |

## Rules

- **Editions that take applications.** Public and `announced`, `open`, `closed` or `in_progress`. Otherwise `not_found`.
- **Closing applications.** The Judge applications button on the hackathon card sets `hackathon.judge_applications_closed`. New applicants get "Judge applications are closed. We already have the maximum number of judges." People already on the roster can still edit and answer, and `Create` and `SetActive` still work. A migration turned it on for Hacklytics: Digital Bloom. The public site has its own flag, `judges.applicationsClosed` ([Event kit](../apps/event-kit.md)).
- **No double role.** A participant in an edition cannot apply to judge it.
- **One application per edition.** A repeat returns `already_exists`.
- **Preferred track.** Must match one of the edition's tracks or challenges, or `createX`. Leave it empty if the edition has none.
- **Bans.** A hackathon ban stops judge applications. See [Hackathons](./hackathons.md).
- **Removal.** `Remove` refuses a judge who has submitted votes, because deleting them would delete the votes.
- **The gate is `judge.is_active`.** `judge_assignment.status` only mirrors it. Writing at the desk also needs `checked_in_at`, except for guest judges.

Approval, creation and removal clear the judge and portal caches, so the Judge tab updates at once.

Guest judges join by invite link and are not part of `JudgeService`: see [Judging](../judging/README.md). Their pages are `/judge/guest/[hackathonId]` and `/judge/activate/[linkId]`, which sets the guest cookie.

## Judge interest leads

A short form on the Hacklytics site collects people who might judge, before they have an account. It is a lead list only: nothing about judging depends on it.

- **Endpoint.** `POST /api/judge-interest` with `name`, `email`, `company` (required), `title`, `expertise`, `linkedinUrl`, `message` (optional) and `website` (honeypot). The route forwards to the Go service (`apps/api/cmd/server/routes_forms.go`).
- **Responses.** `200`, `400` with `fields`, `403` wrong origin, `413` body over 8 KB, `429` with `Retry-After`, `500`.
- **Origins.** `hacklytics.io`, `www.hacklytics.io`, `hacklytics2027.web.app`, `hacklytics2027.firebaseapp.com` and local dev ports.
- **Limits.** 10 an hour per IP and 200 an hour in total, shared across instances when Redis is configured. A filled honeypot gets `200` and stores nothing. Nothing from the body is logged.
- **Table.** `judge_interest`, unique on `(edition, email)`. The first submission for an address wins. `edition` is a slug (`hacklytics-2027`), not a foreign key.
- **Admin.** `/admin/judging/interest` lists them newest first with a total and CSV export. To bring someone in, send them the portal judge application.

## Data

| Table | Holds |
| --- | --- |
| `judge` | One row per person per edition: contact and background, `is_active`, `approved_at`, `spot_accepted_at`, `spot_reminded_at`, `spot_reminder_count`, `checked_in_at`, `checked_in_by_id` |
| `judge_assignment` | The application: edition, `track`, `status` (`pending`, `approved`, `rejected`), `is_lead` |
| `judge_interest` | Interest leads |

The migration also creates `judging_project`, `judge_vote` and `hackathon_result` from the old pool-dispatch judging. Nothing writes them, but they hold past editions' data and `HackathonContentService.GetResults` still reads `hackathon_result`.

## Code and tests

- Service: `apps/api/internal/rpc/judge/`, queries in `apps/api/db/queries/judge.sql`, schema in `apps/api/db/migrations/`.
- Pages: `apps/web/app/(portal)/judge/`.
- Tests: `apps/api/internal/rpc/judge/`, `apps/api/internal/rpc/judgingdesk/judgecheckin_test.go`, `apps/api/internal/checkin/desk_test.go`, `apps/api/cmd/server/routes_forms_test.go`, `apps/web/lib/__tests__/judge-interest-route.test.ts`.
- The Hacklytics site footer has a Judge link that signs in and returns to `/judge`: see [Hacklytics 2027](../apps/hacklytics-2027.md).
