# Hackathons

A hackathon is one edition (for example Hacklytics 2027), stored as a `hackathon` row. Judging is covered in [Judging](../judging/README.md). The marketing site [`apps/hacklytics-2027`](../apps/hacklytics-2027.md) has no database and sends visitors to this portal.

## The hacker's path

```mermaid
flowchart TD
  A["Public edition page, status announced"] --> B["RegisterInterest"]
  B --> C["Organizer sets status open"]
  C --> D["NotifyRegistrationOpen emails the interest list"]
  D --> E["Register, participant is pending"]
  E --> F{"Organizer decision"}
  F -->|"AcceptWave or status update"| G["approved"]
  F -->|"rejected"| X["rejected"]
  F -->|"hold"| W["waitlisted"]
  W --> G
  G --> H["Acceptance email"]
  H --> I["ConfirmAttendance"]
  I --> J["First scan or admit, checked_in"]
  G --> K["CreateTeam or JoinTeam"]
  J --> L["SubmitProject"]
  K --> L
  L --> M["Judging"]
```

Methods are on `HackathonService` unless noted.

1. **Interest.** `RegisterInterest` stores a `hackathon_interest` row, `WithdrawInterest` removes it, `MyInterest` says whether you are on the list. `GetUpcoming` is public. Banned users are refused.
2. **Register.** `Register` needs status `open`, a deadline not yet passed and no earlier registration. It writes a `pending` participant and needs a resume (uploaded or linked) and three consents: the code of conduct, the MLH code of conduct and MLH data sharing. Applying is never refused for a full event, because capacity counts accepted people.
   - An unfinished application is saved as a draft. One left for three days is mailed a reminder the next Monday: see [Saved drafts and the reminder](#saved-drafts-and-the-reminder).
   - The Ramadan fasting question is asked only when the event overlaps Ramadan (`apps/web/lib/ramadan.ts`).
3. **Edit or leave.** `UpdateMyRegistration` works while the edition is `open`, before the deadline, and while the participant is `pending`. `WithdrawRegistration` is refused once the person is on a team, checked in, has a project, is `rejected` or `waitlisted`, or the edition is `completed` or `cancelled`.
4. **Decision.** An organizer accepts, rejects or waitlists ([Acceptance](#acceptance-hackathonadminservice)). `checked_in` can only follow `approved`.
5. **Confirm.** `ConfirmAttendance` stamps `attendance_confirmed_at` once, so organizers can free the seats of people who never answer. It does not gate [Discord](./discord.md). Somebody who has not answered is reminded: see [Reminders to accept a spot](#reminders-to-accept-a-spot).
6. **Check in.** The first event scan or desk admit moves `approved` to `checked_in` ([Events and check-in](#hackathon-events-and-check-in)).
7. **Team.** `TeamService` (`team.proto`) needs an `approved` or `checked_in` participant, so teams can form before the event. Teams close 34 hours after hacking starts. Leaving and disbanding stop at 24 hours.
8. **Submit.** Hackers submit on Devpost, and organizers import it ([Judging setup](../judging/setup.md)). The portal has no submit page. `TeamService.SubmitProject` still works on the server and needs `checked_in`. Submissions open 12 hours after hacking starts and close at 36. An existing project can be edited until 34. Solo entries are allowed.

Times count from `hacking_start_time`, else `start_date`.

Participant status values: `pending`, `approved`, `rejected`, `waitlisted`, `checked_in`.

## Saved drafts and the reminder

**Draft.** `hackathon_application_draft` holds one row per person per edition. The form saves 1.5 seconds after the last change, and on every step change and Cancel. On open it takes the newer of the server draft and the browser's `localStorage` copy. If the server draft cannot be read, the form shows an error with Try again, and the choice to use the browser's copy if there is one. Neither copy is written until the person changes something.

- Only the fields in `HackathonServiceDraftData` (`hackathon.proto`) are stored. A draft never holds citizenship, fasting, consents, the resume file, phone, age, gender, race or emergency contact. Keep it that way.
- A draft over 32 KB is refused.
- `SaveMyDraft` allows 120 saves an hour and is refused if the edition is not `open`, the deadline has passed or the person has already applied.
- `Register` deletes the draft in the same transaction.

**Reminder.** `reminders.Send` (`apps/api/internal/reminders/reminders.go`) mails one reminder per draft. The cron route runs it once a week, on Monday in Eastern time. A draft qualifies when all hold:

- it was last saved three days ago or more (`updated_at <= now - 3 days`) and `reminder_sent_at` is null;
- the edition is `open` and its deadline, if any, is still ahead;
- the person has no participant row for the edition, is not a judge for it, and is not banned.

It sends at most 100 a run (`reminders.Batch`), oldest first, with the Hacklytics look for editions named Hacklytics (`mail.ApplicationReminder` in `apps/api/internal/mail/templates.go`). A draft is mailed once: the claim is one `UPDATE ... SET reminder_sent_at = now WHERE reminder_sent_at IS NULL` and only the rows it returns are mailed, so overlapping runs cannot double-send, and editing the draft later does not clear the stamp. The stamp comes before the mail, so a crash between the two costs one reminder rather than risking two. A mail the provider refuses has its stamp cleared, so the next run retries it, which is normally a week later. The 100 cap keeps a run inside the mail account's daily limit, which sign-in codes and acceptances share. Drafts past the cap wait for the next run (running the job again by hand on the same Monday counts), and one still waiting at the deadline is never mailed.

### Reminder setup

App Hosting has no scheduler, so a daily job posts to `POST /api/cron/application-reminders` with `Authorization: Bearer <CRON_SECRET>`. The Next route (`apps/web/app/(portal)/api/cron/application-reminders/route.ts`) only passes the header on; the work is the Go service's `POST /cron/application-reminders` (`apps/api/cmd/server/routes_cron.go`). The job is the Cloud Scheduler job `application-reminders` in project `dsgt-website`, region `us-east4`, daily at 10:00 America/New_York; it is set up in the console, not in the repository. The job stays daily although reminders are weekly, because the Discord sweep and the data cleanup run in the same request. The route answers 404 when `CRON_SECRET` is unset on the Go service (so it does nothing until then), 401 on a wrong token, 429 past 10 calls an hour from one address, and 200 with `{ claimed, sent, failed, discord: { checked, synced }, cleanup: { sessions, codes, throttles, resumes, drafts }, judges: { approved, failed }, spots: { claimed, sent, failed } }`, or 500 when a job or a judge approval fails. The same secret has to be on the Go service and in the scheduler job. Once: The same daily run also finishes Discord role changes still pending and takes the volunteer role back from volunteers whose term has ended, capped at 200 people and 20 seconds a run (see [Discord](./discord.md#taking-roles-back)). Before the mail and those role changes, it removes data with no further use, within 20 seconds, or 25 when deleting resume objects is slow (see [Data retention](../operations/data-retention.md)). Judge approvals whose date has come take effect in the same run, and the reminders to accept a spot go after them.

1. Generate a value: `node -e "console.log(require('crypto').randomBytes(32).toString('hex'))"`.
2. Create the Secret Manager secret `CRON_SECRET` with that value and give the Cloud Run runtime service account access to it.
3. Run the `deploy-backend` job (`.github/workflows/ci.yml`), which mounts `CRON_SECRET` on the Go service. The secret has to exist first, because a reference to a missing secret fails the deploy.
4. Create a Cloud Scheduler job that sends `POST https://datasciencegt.org/api/cron/application-reminders` once a day (mid-morning Eastern is a good hour) with the header `Authorization: Bearer <the same value>`.
5. Run the job once by hand. A 200 means it works; a 404 means the Go service has no `CRON_SECRET`, and a 401 means the two values differ. Running it again is safe: every draft is mailed at most once.

## Reminders to accept a spot

`reminders.SendAcceptance` (`apps/api/internal/reminders/accept.go`) runs in the daily cron request. It mails:

- approved judges who have not accepted their spot and have not said they can't attend ([Judge portal](./judge-portal.md#accepting-the-spot));
- `approved` participants who were sent the acceptance email and have not confirmed.

The edition has to be `announced`, `open`, `closed` or `in_progress` with `start_date` ahead. Banned accounts and people already checked in are skipped, and a judge is reminded only for a public edition, which is all `/judge` offers the answer for. The first reminder goes no sooner than three days after the approval (for a participant, the later of that and the acceptance email), then one a week, four at most. Taking the approval away and giving it again starts over. A hacker's earlier confirmation survives losing and regaining a seat, so they are not reminded again.

A run sends at most 100 (`reminders.AcceptBatch`), judges first, then whoever has waited longest, for at most a minute and never past 160 seconds into the request. Each one is claimed by one `UPDATE` that stamps `spot_reminded_at` and `spot_reminder_count` before the mail, so overlapping runs cannot double-send. A mail the provider refuses has both put back and is tried the next day. One sent with no reply keeps them, and so does one to an address the server says is no good (`mail.Rejected`), which uses up its four tries. An out-of-quota answer, or a failure before the address is named (`mail.AccountWide`: connecting, logging in, the sender), stops the run.

## Edition lifecycle and visibility

| `hackathon.status` | Meaning |
| --- | --- |
| `draft` | Staff only. Not listed, and `not_found` by id for others |
| `announced` | Public, collecting interest. No registrations, and memberships do not attach to it |
| `open` | Registration open until `registration_deadline` |
| `closed`, `in_progress`, `completed` | Later stages |
| `cancelled` | Stays visible so registrants see it is off |

Only `draft` is hidden. Public child queries use `RequireVisible` (`apps/api/internal/rpc/hackathoncontent/content.go`) and answer `not_found`, so they do not reveal that a draft exists.

`is_public = false` hides the edition from the public list and makes `RegisterInterest` refuse it. `GetById` still returns it.

## Organizer tools

Access comes from each method's `(query.v1.access)` option, enforced in `apps/api/internal/rpc/access.go`. `ACCESS_ADMIN` is full staff (bug testers can only read). `ACCESS_SUPER_ADMIN` guards delete. `ACCESS_SCANNER` also admits volunteers, for scanner work only.

### Editions (`HackathonService`)

| Method | Who | Notes |
| --- | --- | --- |
| `List` | public | Hides `draft` and non-public editions from non-admins |
| `ListAll` | admin | Every edition |
| `GetById` | public | Takes an id, exact name or slug |
| `Create`, `Update` | admin | Names must be unique and end must follow start. Status changes can move [Discord roles](./discord.md#taking-roles-back) |
| `Delete` | super admin | Needs `confirm_name`. Cascades to every child table: participants, teams, projects, events, announcements, judging, points and store. To keep the edition visible, set `cancelled` instead |

### Acceptance (`HackathonAdminService`)

| Method | Purpose |
| --- | --- |
| `AdminGetAttendees`, `AdminGetAttendeeIds`, `ExportAttendees` | Roster, ids for bulk work, export |
| `UpdateParticipantStatus`, `BatchUpdateParticipantStatus` | Set a status by hand. Accepting checks seats. A bulk approval leaves checked-in people checked in |
| `WaveStatus`, `AcceptWave` | Accept the oldest N pending applications as a numbered wave (1 to 500, 200 in the admin page). Never passes `max_participants`, and two organizers take different people. Does not email |
| `SendMassAcceptanceEmails` | Email accepted people in batches. Resumable through `acceptance_email_sent_at` |
| `Analytics` | Counts for the dashboard |

`max_participants` caps acceptances, not applications. Seats taken are `approved` plus `checked_in` rows, counted on every read and under a lock in `assertSeats` (`apps/api/internal/rpc/hackathonadmin/seats.go`).

### Interest list and announcements

`NotifyRegistrationOpen` emails the interest list and marks each recipient, so a second click resumes. Banned and already registered people are skipped. `RegistrationOpenEmailStatus` reports progress.

Announcements (`HackathonContentService`) compose and send in two steps: `CreateAnnouncement` freezes the message and audience, and `SendBatch` sends up to 500 at a time. Audiences, limits and resume behavior are in [Email](email.md#announcements). Hackers see the latest three on the event page.

Sending an announcement to `unfinished` does not change the draft, so that person can still get the automatic reminder. `ListNotApplied` with `audience: "unfinished"` shows when each draft was saved and reminded.

### Bans

`ListBans`, `BanFromHackathons` and `LiftHackathonBan` (`HackathonAdminService`). A ban is by lowercase email in `hackathon_ban` and leaves club membership alone. In one transaction it rejects the person's registrations, declines their volunteer applications and deactivates their judge rows (submitted grades stay) for every edition not over, then syncs Discord roles. A banned address cannot be added or approved as a judge. Lifting a ban restores none of these.

Banned users cannot save drafts, register interest, apply, edit or confirm, create or join teams, submit projects, apply or edit as a volunteer, or self check in. They also cannot apply, edit or answer attendance as a judge, or claim a place on a project or invite a teammate to one (`rpc.RequireNotBanned`). Withdrawing stays open.

### Volunteers (`VolunteerService`)

Volunteers run the weekend: check-in, meals, rooms and help. This is a separate application from [judging](judge-portal.md), at `/hackathons/<slug>/volunteer`.

**Application.** The first question is how to help: in person at Klaus, online mentor, or both (`mode`). Everyone also gives an affiliation and acknowledges that organizers confirm volunteers and that they must join the Discord.

| Way of helping | Also asked |
| --- | --- |
| In person or both | At least one time block, optional roles and event experience, shirt size, dietary restrictions, day-of phone (required) |
| Online or both | At least one topic, at least one online time block (Eastern), mentoring experience |
| Online only | Phone optional. No shirt size or diet |

`Validate` (`apps/api/internal/volunteer/answers.go`) checks each set and drops answers that do not belong to the mode.

**Status:** `pending`, `approved`, `declined`, `withdrawn`, one row per person per edition. The applicant can edit while `pending` and withdraw from `pending` or `approved`. A withdrawn application can be submitted again while applications are open. Declined is final for the applicant.

**Window.** `Submit` needs a public edition, status `announced` or `open`, before `start_date`. Pending applications can be edited until the edition ends.

**Organizers** (hackathon admin, People > Volunteers):

- `List` filters and shows coverage per time block, role, topic and online hour.
- `Decide` approves or declines, and either can follow the other. A withdrawn application cannot be decided.
- `ExportApplications` exports the filtered rows.
- Bug testers and scanner volunteers cannot decide. Bug testers cannot list or export, because answers hold phone numbers.
- Approval and decline emails go once, on the change to that status.

**Approving does not grant the `volunteer` staff tier.** That tier is scanner access, granted on the Staff page. An approved application does make the person eligible for the [volunteer Discord role](./discord.md#who-can-link).

`answers.phone` is only for contact during the event. Nothing deletes it afterwards.

#### Volunteer check-in

An approved in-person volunteer has a QR pass on their volunteer page. Judges and volunteers are checked in on their own desk: hackathon admin **Check-in > Judges and volunteers**, or the same tab on `/scan`. It reads only judge and volunteer passes, has no event picker and awards no points. The hacker scanner reads only hacker passes.

- An admin scans the volunteer pass or taps their name (`ScanVolunteerPass`), or uses Check in on the Volunteers tab (`SetCheckedIn`).
- A checked-in volunteer can check in judges only. Only an admin can take a volunteer's pass.
- A volunteer cannot check in their own judge row or their own hacker pass. Full staff are exempt.
- The desk shows names only, never email or phone.
- Someone with the `volunteer` role but no approved application has no pass. An admin checks them in by name (`CheckInByUser`), which also approves their application, creating one if needed. It is refused for a banned account.
- Declining, withdrawing, reapplying or a ban clears the check-in.
- Check-ins and undos are audited (`volunteer.checkIn`, `volunteer.undoCheckIn`).

**A volunteer who is not checked in cannot use the hackathon scanner or store.** `RequireHackathonScanner` (`apps/api/internal/checkin/desk.go`) refuses them for that edition. Approved but not checked in: "Check in at the registration desk before you start your shift." No approved application: "You have no approved volunteer application for this hackathon, so you can't staff it yet. Ask an organizer." An organizer approves them first, or an admin checks them in by name. Admins, moderators and super admins are never held. `MyShift` stays open so the scanner page can say why and show the pass.

### Content (`HackathonContentService`)

| Method | Purpose |
| --- | --- |
| `GetResults` | Public results: frozen `hackathon_result` rows plus room-judging placements |
| `Projects`, `GetPublicProjects` | Submitted projects for the gallery |
| `MyParticipantRecord` | The caller's participant row |
| `AdminUpdateProject`, `AdminWithdrawProject` | Fix links and text for a team, or pull a project. Tracks cannot be changed, because they decide which judges see it |

### Hackathon events and check-in

`HackathonCheckInService` (`apps/api/internal/rpc/hackathoncheckin/`) runs the schedule. Event types: `workshop`, `meal`, `ceremony`, `activity`, `sponsor_session`.

- `CreateEvent`, `UpdateEvent`, `DeleteEvent` and `AdminGetEvents` are admin. `GetEvents` is public.
- Each event's `points` are copied onto the attendance row, so later edits do not change points already earned.
- Staff check-in: `ScanParticipantPass`, `Admit` (name search, audited), `SearchEventCheckIn`, `ManualEventCheckIn`, `GetEventAttendees`, `RemoveEventAttendance`.
- Self check-in: the event shows a QR code (`GenerateEventCheckInCode`, `ClearEventCheckInCode`, `GetEventCheckInCode`). A hacker scans it and lands on `/hackathons/[id]/checkin?code=`, which calls `PointsService.MyCheckIn`. It works only when `self_check_in` is on, the hacker is `checked_in`, and from 15 minutes before the start to the end. See [Points](points.md).

A check-in is refused if it overlaps an event the person is in, or comes within 30 minutes of their last check-in. Meals are exempt both ways. The refusal writes a `hackathon_check_in_flag` row that organizers and judges see on the team for prize review. Hackers never see it. Club events are in [Events](events.md).

## Data

Schema: the `hackathon*` tables in `apps/api/db/migrations/`.

| Table | Holds |
| --- | --- |
| `hackathon` | Edition: dates, deadline, status, `max_participants`, prizes, tracks, challenges, `is_public`, `judging_active` |
| `hackathon_participant` | One per user per edition: status, answers, consent, `acceptance_wave`, `attendance_confirmed_at`, `checked_in_at`, `approved_at`, `spot_reminded_at`, `spot_reminder_count`, team |
| `hackathon_interest` | Interest list with email sent and failed stamps |
| `hackathon_application_draft` | Unsubmitted applications. Deleted on registering, or once both the edition's end and the last save are a year old |
| `hackathon_team`, `hackathon_project` | Teams (max 4 by default) and submissions (`draft`, `submitted`, `judging`, `winner`) |
| `hackathon_event`, `hackathon_event_attendee` | Schedule and attendance |
| `hackathon_check_in_flag` | Refused check-ins |
| `hackathon_announcement`, `hackathon_announcement_recipient` | Messages and their audience |
| `hackathon_ban` | Banned emails |
| `hackathon_volunteer_application` | Volunteer applications, review and check-in |

## Code and tests

| What | Where |
| --- | --- |
| Protos | `packages/contract/proto/query/v1/` (`hackathon*.proto`, `team.proto`, `volunteer.proto`) |
| Handlers | `apps/api/internal/rpc/` (`hackathon/`, `hackathonadmin/`, `hackathoncheckin/`, `hackathoncontent/`, `team/`, `volunteer/`) |
| Domain code | `apps/api/internal/` (`checkin/`, `fanout/`, `reminders/`, `volunteer/`, `points/`) |
| SQL | `apps/api/db/queries/` |
| Portal pages | `apps/web/app/(portal)/` (`hackathons`, `hacklytics`, `checkin`, `scan`, `admin/hackathons`) |
| Admin components | `apps/web/components/admin/hackathons/` |
| Tests | Next to the Go code. Database tests need `TEST_DATABASE_URL` |
