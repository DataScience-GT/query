# Judge portal

`JudgeService` (`packages/contract/proto/query/v1/judge.proto`, handlers in `apps/api/internal/rpc/judge`) is the judge roster: people apply to judge an edition, organizers approve them (or add them directly), and the portal shows approved judges a Judge tab. It is small. Everything a judge does after approval (rooms, schedule, desk, scoring, results) lives in the judging services (`judging_*.proto`, handlers in `apps/api/internal/rpc/judging*`), covered in [Judging](../judging/README.md).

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

1. **Apply.** `JudgeService.Register` takes contact details, company, title, specialty, links, experience, dietary needs, shirt size, why they want to judge and a preferred track. It writes a `judge` row with `is_active = false` and a `judge_assignment` with status `pending`.
2. **Approve.** An admin calls `SetActive`. The assignment status mirrors it (`approved` or `pending`). The approval email is sent only on the transition from inactive to active, and a mail failure does not undo the approval.
   **Accept the spot.** Judging is in person at Georgia Tech in Atlanta on Sunday only, and we can't pay for travel or lodging. Until an approved judge accepts, `/judge` shows "Accept your spot" while the edition can still be edited. The answer goes through `SetMyAttendance`: yes sets `judge.spot_accepted_at`, no leaves it empty and records that they can't attend. A yes from a judge still waiting is attendance only. The stamp is cleared by `SetActive` false and by any answer other than yes (`UpdateMyApplication`, `Register`, `SetCanAttendInPerson`). Nothing is gated on it: judging, check-in and Discord work without it. The Judges tab shows accepted, not answered or declined, filters "Approved, not accepted" and exports it, and asks before approving a judge who has not said yes to attending.
3. **Walk-ins.** `Create` adds a sponsor or walk-in by email without an application. The person needs an account, which signing in once creates. The judge is active immediately and gets a separate "added as a judge" email.
4. **Use.** `IsJudge` returns whether the caller is an active judge for an edition. The portal shows the Judge tab from it.
5. **Check in.** An approved judge cannot write at the judging desk until staff check them in at the registration desk, like a hacker's badge scan. The judge's desk shows a QR pass (`{ type: "JUDGE_CHECK_IN", hackathonId, judgeId }`); staff scan it on the Staff check-in desk (`HackathonCheckInService.ScanJudgePass`, `method: "scan"`), tap their name there (the same method, `method: "manual"`), or press Check in on the Judges tab (`JudgeService.SetCheckedIn`, audited as manual). A volunteer cannot check in their own judge row. The hacker event scanner does not take it: it answers "This is a judge pass. Use Staff check-in." See [Judging day](../judging/judging-day.md#entering-the-desk).

## Methods

All on `JudgeService`, handled in `apps/api/internal/rpc/judge/judge.go`.

| Method | Who | Purpose |
| --- | --- | --- |
| `IsJudge` | signed in | Active judge for an edition? Defaults to the current edition. Cached 60 seconds. |
| `MyApplications` | signed in | The caller's applications with track, whether approved and when the spot was accepted. |
| `Register` | signed in, not banned | Apply (above). |
| `SetMyAttendance` | signed in, not banned | The in-person answer; from an approved judge a yes accepts the spot. |
| `List` | admin | Judges, optionally for one edition, with user and assignments. |
| `Create` | admin | Add a judge by email or user id. |
| `SetActive` | admin | Approve or revoke. |
| `SetCheckedIn` | admin | Check an approved judge in, or undo it. The check-in desk (`apps/api/internal/checkin/desk.go`) audits both: `judge.checkIn` (with `method`) and `judge.undoCheckIn` (with `previousCheckedInById` and `previousCheckedInAt`, since the undo clears the stamp). |
| `Remove` | super admin | Delete a judge. |

## Rules and edge cases

- **Which editions take applications.** The edition must be public and `announced`, `open`, `closed` or `in_progress`. Otherwise `not_found`.
- **Enough judges.** `hackathon.judge_applications_closed` stops new applications: `Register` answers `invalid_argument`, "Judge applications are closed. We already have the maximum number of judges." People already on the roster keep their answers and can still edit them and set attendance, and `Create` and `SetActive` work as before. Admins switch it with the Judge applications button on the hackathon card (`HackathonService.Update`). The portal then shows that message where it offered the application. It is set for Hacklytics: Digital Bloom. The public site has its own flag, `judges.applicationsClosed` (see [Event kit](../apps/event-kit.md)).
- **No double role.** A person registered as a participant in that edition cannot apply to judge it.
- **One application per edition.** A repeat returns `already_exists`. The `judge` row is unique per user and edition, and so is the assignment.
- **Preferred track.** It must match one of the edition's tracks or challenges (case-insensitive, stored in the edition's spelling) or `createX`. If the edition has none configured, leave it empty and an organizer places the judge.
- **Bans.** `Register` calls `rpc.RequireNotBanned`, so a hackathon ban stops judge applications. See [Hackathons](hackathons.md).
- **Removal protection.** `Remove` refuses a judge who has submitted votes, since the votes cascade. The vote table belongs to the retired pool-dispatch judging.
- **Cache.** Approval, creation and removal clear the per-user judge cache and the portal context, so the Judge tab appears (or goes) immediately instead of after the cache expires.
- **`judge.is_active` is the gate.** Judging methods read it. `judge_assignment.status` only mirrors it. Writes at the desk also need `checked_in_at`; guest judges are exempt, since an organizer letting them in is their check-in.
- **Check-in is once.** A second scan, or Check in on a checked-in judge, answers `already_exists` and keeps the first time. Only an approved (`is_active`) judge can be checked in. An undo and `SetActive` with `is_active` false both clear `checked_in_at` and `checked_in_by_id` and end the judge's open seats (`judging_presence`), and the audit log keeps who checked them in; approved again, they are seen at the desk again. A heartbeat from a member who is not checked in closes their seat instead of refreshing it, and the desk does not send one. A name is never replaced by the email: the strip says the roster name, the account name, or "This judge".

## How it connects to judging

The roster is what judging reads: `judge.is_active` gates the judging methods, and `judge_assignment.track` is read by the judging desk (`JudgingDeskService.Rooms`, `apps/api/internal/rpc/judgingdesk/seating.go`). Organizers see the preferred track when seating judges. See [Judging setup](../judging/setup.md) for judges and scope, and [Judging day](../judging/judging-day.md) for what a judge sees at the event.

Guest judges (invite links) are a judging feature, not part of `JudgeService`. `/judge/guest/[hackathonId]` renders JudgeDesk (`JudgingDeskService`); the route handler `/judge/activate/[linkId]` activates the room link and sets the guest cookie. Another page, `/hackathons/[id]/claim`, also uses `JudgingHackerService`.

## Judge interest leads

A short public form on the Hacklytics site collects people who might judge before they make an account. It is a lead list, separate from the roster above: nothing here gates judging.

- **Endpoint.** `POST /api/judge-interest` (`apps/web/app/(portal)/api/judge-interest/route.ts`), JSON body `name`, `email`, `company` (required), `title`, `expertise`, `linkedinUrl`, `message` (optional), `website` (honeypot). The route only forwards to the Go service's `POST /forms/judge-interest`; the validation, the insert and the origin list are in `apps/api/cmd/server/routes_forms.go`. Responses: `200 {ok:true}`, `400 {error, fields}`, `403` wrong origin, `413` body over 8 KB, `429` with `Retry-After`, `500`.
- **Protection.** CORS allows `hacklytics.io`, `www.hacklytics.io`, `hacklytics2027.web.app`, `hacklytics2027.firebaseapp.com` and the local dev ports; any other origin gets `403`. Rate limit is `ratelimit.TenPerHour` per client IP, plus one shared budget of 200 an hour across all addresses; it is shared across instances when Redis is configured and per instance otherwise. A filled honeypot gets `200` and stores nothing. Nothing from the body is logged.
- **Table.** `judge_interest`, unique on `(edition, email)` with the email lowercased; the first submission for an address wins and a resubmission changes nothing. `edition` is a slug (`hacklytics-2027`), not a foreign key, because the edition row may not exist yet.
- **Admin.** `JudgeService.InterestList` (admin) powers `/admin/judging/interest`: newest first, total count, Export CSV (cells that start with `=`, `+`, `-` or `@` are prefixed with `'`). It is linked from the Judging page. To bring someone in, send them the portal judge application.
- **Tests.** `apps/web/lib/__tests__/judge-interest-route.test.ts`, `apps/api/cmd/server/routes_forms_test.go`.

## Data

Schema: `apps/api/db/migrations/00001_baseline.sql` (`spot_accepted_at` is `00009_judge_spot_accepted.sql`); queries in `apps/api/db/queries/judge.sql`.

| Table | Holds |
| --- | --- |
| `judge` | One row per person per edition: contact and background fields, `is_active`, `spot_accepted_at`, and `checked_in_at` / `checked_in_by_id` (when and by whom staff checked them in). |
| `judge_assignment` | The application: edition, `track`, `status` (`pending`, `approved`, `rejected`), `is_lead`. |
| `judge_interest` | Public interest leads from the Hacklytics site (above). |

The same migration also declares `judging_project`, `judge_vote` and `hackathon_result` from the retired pool-dispatch judging. Nothing writes them now, but past editions' data stays, and `HackathonContentService.GetResults` still reads `hackathon_result` (`apps/api/db/queries/hackathon_content.sql`).

## Code and tests

- Service: `packages/contract/proto/query/v1/judge.proto`, `apps/api/internal/rpc/judge/judge.go`, queries in `apps/api/db/queries/judge.sql`.
- Portal pages under `apps/web/app/(portal)/judge/`: `page.tsx` (status and applications), `register/page.tsx` (form), `[hackathonId]/page.tsx` (renders the `JudgeDesk` component from judging), plus the guest pages above.
- Tests in `apps/api/internal/rpc/judge/`: `application_test.go`, `create_test.go`, `portal_test.go`, `roster_test.go`; the judge check-in is also covered in `apps/api/internal/rpc/judgingdesk/judgecheckin_test.go` and `apps/api/internal/checkin/desk_test.go`.
- The Hacklytics site footer has a Judge link that signs in and returns to `/judge`; see [Hacklytics 2027](../apps/hacklytics-2027.md).
