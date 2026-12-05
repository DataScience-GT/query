# Hackathons

A hackathon is one edition (for example Hacklytics 2027) stored as a `hackathon` row. Hackers move through it from interest to registration to check-in to submission. Organizers create the edition, control who sees it, run acceptance, send announcements and run event check-in. Judging has its own pages: see [Judging](../judging/README.md).

The marketing site is separate. [`sites/hacklytics2027`](../sites/hacklytics2027.md) has no database; its "Notify me" and portal links send visitors to this portal, which owns everything below.

## The hacker's path

```mermaid
flowchart TD
  A["Public edition page, status announced"] --> B["registerInterest"]
  B --> C["Organizer sets status open"]
  C --> D["notifyRegistrationOpen emails the interest list"]
  D --> E["register, participant is pending"]
  E --> F{"Organizer decision"}
  F -->|"acceptWave or status update"| G["approved"]
  F -->|"rejected"| X["rejected"]
  F -->|"hold"| W["waitlisted"]
  W --> G
  G --> H["Acceptance email"]
  H --> I["confirmAttendance"]
  I --> J["First scan or admit, checked_in"]
  G --> K["createTeam or joinTeam"]
  J --> L["submitProject"]
  K --> L
  L --> M["Judging"]
```

Steps, with the procedure that does each (under `trpc.hackathon.*` unless noted):

1. **Interest.** `registerInterest` stores a `hackathon_interest` row (school, country, graduation year, experience). `withdrawInterest` removes it. `getUpcoming` is public so the coming-soon page renders for signed-out visitors; `myInterest` tells a signed-in user whether they are on the list. Banned users are refused.
2. **Register.** `register` requires status `open` and a deadline that has not passed, and refuses a second registration. It writes a `pending` participant with the consent answers (three consents must be true: the code of conduct, the MLH code of conduct and MLH data sharing). It does not claim a seat: capacity counts accepted people, so applying is never refused for being full. If the user has a membership, `member_id` is linked.
   An application in progress is saved as a draft and mailed a reminder if left for three days: see Saved drafts and the reminder below.
   The Ramadan fasting answer (`ramadanFasting`) is optional on the server: the form asks it only when the event's dates overlap Ramadan (`overlapsRamadan` in `sites/mainweb/lib/ramadan.ts`, Umm al-Qura calendar on the venue's days) and sends nothing otherwise, so the column is empty for those events.
3. **Edit or leave.** `updateMyRegistration` edits answers (consent fields are not re-sent) and only works while the edition is `open`, before the deadline, and while the participant is still `pending`. `withdrawRegistration` takes the registration back, but is refused once the person is on a team, checked in, or has a project, because that affects others, and once the edition is `completed` or `cancelled`.
4. **Decision.** An organizer accepts, rejects or waitlists (see Acceptance below). `checked_in` can only be reached from `approved`.
5. **Confirm.** `confirmAttendance` lets an accepted hacker say they are coming. It stamps `attendance_confirmed_at` once, so organizers can free the seats of people who never answer. It does not gate the [Discord](./discord.md) step: an accepted hacker can link before answering.
6. **Check in.** The first event scan or desk admit moves `approved` to `checked_in` and stamps `checked_in_at`. See Hackathon events and check-in.
7. **Team.** `createTeam`, `joinTeam`, `leaveTeam`, `disbandTeam` and `setOpen` live in `packages/api/src/routers/team.ts` and need an accepted participant (`approved` or `checked_in`), so teams can form before check-in. The team window closes 34 hours after hacking starts. Leave and disband are refused within 12 hours of the submission deadline.
8. **Submit.** `submitProject` (same router) requires `checked_in`. Submissions open 12 hours after hacking starts, close at 36 and edits close at 34. Times count from `hacking_start_time`, else `start_date`. Solo entries are allowed. `withdrawProject`, `mySubmission` and `submissionWindow` are in the same file. How submissions become judging entries is covered in [Judging](../judging/README.md).

Participant status values: `pending`, `approved`, `rejected`, `waitlisted`, `checked_in`.

## Saved drafts and the reminder

The application form saves as the person fills it in, so an unfinished application survives a closed tab or a change of device, and so the server knows who started and stopped.

**Draft.** `hackathon_application_draft` holds one row per person per edition: `data` (jsonb), `created_at`, `updated_at` and `reminder_sent_at`. The form (`RegistrationForm.tsx`) saves 1.5 seconds after the last change and again on every step change and Cancel, through `saveMyDraft`, and shows "Saving…" or "Draft saved" under the buttons. `getMyDraft` reads it back. On open the form takes whichever of the server draft and the browser draft (`localStorage`, still kept as the offline fallback) was saved later.

- `data` is the form's own answers, as typed. The input schema (`services/application-drafts.ts`) lists the allowed fields and drops every other key, so a draft never holds citizenship, fasting, the consents, the resume file, or phone, age, gender, race and the emergency contact, which the browser draft also leaves out. A draft over 32 KB as JSON is refused.
- `saveMyDraft` is for signed-in people who are not banned, 120 saves an hour each. It is refused when the edition is not `open`, the deadline has passed, or the person already has a participant row. `register` deletes the draft in the same transaction that inserts the participant. Withdrawing has no draft to touch.

**Reminder.** `sendApplicationReminders(db, now)` (`services/application-reminders.ts`) mails one reminder per draft. A draft qualifies when all hold:

- it was last saved three days ago or more (`updated_at <= now - 3 days`) and `reminder_sent_at` is null;
- the edition is `open` and its deadline, if any, is still ahead;
- the person has no participant row for the edition, is not a judge for it, and is not banned.

It sends at most 200 a run, oldest first, with the Hacklytics look for editions named Hacklytics (`sendApplicationReminderEmail` in `packages/auth/src/email.ts`). A draft is mailed once: the claim is one `UPDATE ... SET reminder_sent_at = now WHERE reminder_sent_at IS NULL` and only the rows it returns are mailed, so overlapping runs cannot double-send, and editing the draft later does not clear the stamp. The stamp comes before the mail, so a crash between the two costs one reminder rather than risking two. A mail the provider refuses has its stamp cleared, so the next run retries it. The 200 cap and the daily run keep this inside the mail account's daily limit, which sign-in codes and acceptances share.

### Reminder setup

App Hosting has no scheduler, so a daily job posts to `POST /api/cron/application-reminders` with `Authorization: Bearer <CRON_SECRET>`. The job is Cloud Scheduler, set up separately; nothing in the repository triggers it yet. The route answers 404 when `CRON_SECRET` is unset (so it does nothing until then), 401 on a wrong token, 429 past 10 calls an hour from one address, and 200 with `{ claimed, sent, failed }`. The same secret has to be in App Hosting and in the scheduler job. Once: The same daily run also finishes Discord role changes still pending and takes the volunteer role back from volunteers whose term has ended, capped at 15 people and 20 seconds a run (see [Discord](./discord.md#taking-roles-back)).

1. Generate a value: `node -e "console.log(require('crypto').randomBytes(32).toString('hex'))"`.
2. `firebase apphosting:secrets:set CRON_SECRET` and paste it, then `firebase apphosting:secrets:grantaccess CRON_SECRET --backend query`.
3. Uncomment the `CRON_SECRET` entry in `apphosting.yaml` and roll out. It stays commented until the secret exists, because a reference to a missing secret breaks the rollout.
4. Create a Cloud Scheduler job that sends `POST https://datasciencegt.org/api/cron/application-reminders` once a day (mid-morning Eastern is a good hour) with the header `Authorization: Bearer <the same value>`.
5. Run the job once by hand. A 200 means it works; a 404 means the App Hosting secret is missing, and a 401 means the two values differ. Running it again is safe: every draft is mailed at most once.

## Edition lifecycle and visibility

`hackathon.status` is one of `draft`, `announced`, `open`, `closed`, `in_progress`, `completed`, `cancelled`.

| Status | Meaning |
| --- | --- |
| `draft` | Staff only. Not listed, and `NOT_FOUND` by id for non-admins. |
| `announced` | Public and collecting interest. Takes no registrations. Not the edition memberships attach to. |
| `open` | Registration is open until `registration_deadline`. |
| `closed`, `in_progress`, `completed` | Later stages. |
| `cancelled` | Stays visible so registrants can see it is off. |

Rules in `packages/api/src/routers/hackathon/visibility.ts`:

- `STAFF_ONLY_STATUSES` is just `draft`.
- `assertHackathonVisible` guards the public child queries (results, team list and the like). A hidden edition answers `NOT_FOUND`, not `FORBIDDEN`, because saying it exists is most of the leak.

`is_public = false` is not handled in `visibility.ts`. `list` applies it (hides the edition from the public list, not from admins), `getById` ignores it on purpose, and `registerInterest` refuses non-public editions.

## Organizer tools

Roles come from `packages/api/src/middleware/procedures.ts`. `isAdmin` is full staff (bug testers can run queries only). `isSuperAdmin` guards delete. `isScanner` also admits volunteers, but only for badge scanning and its undo. Hackathon-scoped scanner procedures use `hackathonScanner`, which also holds a `volunteer` out until their approved application for that edition is checked in (see Volunteers below).

### Editions (`crud.ts`)

| Procedure | Who | Notes |
| --- | --- | --- |
| `list` | public | Hides `draft` and non-public editions for non-admins. Cached per caller type. |
| `listAll` | admin | Every edition. |
| `getById` | public | Takes an id, exact name or slug. |
| `create`, `update` | admin | Names must be unique, since they appear in admin links. End must follow start. Moving an edition to `completed` or `cancelled` (or back) marks its linked Discord accounts pending in the same transaction and syncs up to 100 inline; the daily job takes the rest (see [Discord](./discord.md#taking-roles-back)). |
| `delete` | super admin | Needs `confirmName` typed to match. Every child table (participants, teams, projects, events, announcements, legacy votes and results, all `judging_*`, points and store) cascades. |

### Acceptance (`admin.ts`)

| Procedure | Purpose |
| --- | --- |
| `adminGetAttendees`, `adminGetAttendeeIds`, `exportAttendees` | Roster, ids for bulk work, export. |
| `updateParticipantStatus`, `batchUpdateParticipantStatus` | Set a status by hand. Accepting checks seats. |
| `waveStatus`, `acceptWave` | Accept the oldest N pending applications as a numbered wave (1 to 500; the admin UI limits a wave to 200, `MASS_EMAIL_BATCH`). Never passes `max_participants`. Uses `SKIP LOCKED` so two organizers take different people. Approves only; it does not email. |
| `sendMassAcceptanceEmails` | Mails accepted people in batches. Resumable per person through `acceptance_email_sent_at`. |
| `analytics` | Counts for the dashboard. |

`max_participants` caps acceptances, not applications. Seats taken are counted from `approved` plus `checked_in` rows on every read (`currentParticipants` in hackathon reads) and under the hackathon row lock in `assertSeats`. A team's `currentMembers` is its participant rows the same way. Neither is a stored column.

### Interest list (`interest.ts`)

`listInterest` and `interestCount` read the list. `notifyRegistrationOpen` tells everyone on it that registration opened, marking each recipient before the next so a closed tab or second click resumes instead of double-mailing. `registrationOpenEmailStatus` reports total, sent, failed and pending.

### Announcements (`announce.ts`)

Compose and send are two steps so a send can resume.

1. `createAnnouncement` freezes the message and its audience into `hackathon_announcement_recipient` rows. `inAppOnly` publishes to event pages without email.
2. `sendBatch` claims up to 500 unsent recipients with one atomic update, then sends with bounded concurrency (`packages/api/src/services/fanout.ts`). A claim older than 15 minutes can be reclaimed.

Audiences: `interested`, `registered`, `approved`, `checked_in`, `not_accepted`, `waitlisted`, `rejected`. Rejected and waitlisted participants are left out of `registered` (pending, approved, checked in), `approved` and `checked_in`, so a "see you this weekend" never reaches someone turned down. `interested` is the interest list as is. Other procedures: `audienceCounts`, `listAnnouncements`, `sendTestToMe`, and `listForMe` (the latest 3, for a hacker's event page). Fan-out limits are in [Email](email.md).

### Bans (`bans.ts`)

`listBans`, `banFromHackathons`, `liftHackathonBan`. A ban is keyed by lowercase email in `hackathon_ban` and leaves club membership alone. It also rejects the person's registrations and declines their pending and approved volunteer applications in every edition that is not over, in the same transaction, and syncs their Discord roles. Enforcement is the `notHackathonBanned` procedure, used by `register`, `registerInterest`, `updateMyRegistration`, `confirmAttendance`, `createTeam`, `joinTeam`, `submitProject`, the event-code `checkIn`, judge `register` and `judging.hacker.claimByEmail`, `claimByToken` and `invite`. Withdrawing is not blocked. Ban and unban write audit records and clear the ban cache.

### Volunteers (`routers/volunteer/`)

A volunteer runs the weekend (check-in, meals, rooms, help for hackers). It is its own application, separate from [judging](judge-portal.md): different questions, a different table, a page at `/hackathons/<slug>/volunteer` that says plainly volunteers do not judge and links to the judge application, and the judge register page links back.

- **How they help.** The first question, required, is "How do you want to help?": **in person at Klaus**, **online mentor**, or **both**. The answer is the `mode` column (`in_person`, `online`, `both`, indexed with the edition) and is also inside `answers`, which is what picks the questions. Every application then asks what describes them (Georgia Tech student, student elsewhere, alum, industry) and for the acknowledgement that volunteers are confirmed by organizers and must join the Discord.
- **In person and both** also ask: availability by time block (nine blocks: Friday afternoon setup, check-in and opening, overnight; Saturday morning, afternoon, evening, overnight; Sunday morning, closing and teardown; at least one), roles wanted (seven, optional), event experience (optional), shirt size, dietary restrictions (with an Other text, as the hacker form) and a phone for day-of contact (required).
- **Online mentor and both** also ask: topics they can help with (Python, data analysis, machine learning, LLMs and AI apps, web and frontend, backend and APIs, databases and SQL, data visualization, cloud and deployment, pitching and presenting, other with a line of text; at least one), the hours they can be online in Eastern time (nine blocks, Friday evening to Sunday morning; at least one) and a short line on their mentoring or technical experience. An online-only mentor is asked for no shirt size, diet or phone; the phone is optional and, if given, must be one.
- **Validation.** `volunteerAnswers` in `services/volunteer.ts` is a discriminated union on `mode`, so each way of helping is held to its own set and drops keys it does not ask (an online application that arrives with a shirt size is stored without it). The text behind "other" is kept only while "other" is picked (`storedAnswers`). The form (`VolunteerForm`) shows three steps for one way of helping and four for both.
- **Status** (`hackathon_volunteer_application.status`): `pending`, `approved`, `declined`, `withdrawn`. One row per person per edition. The applicant can edit while `pending` (`volunteer.update`) and withdraw from `pending` or `approved` (`volunteer.withdraw`, not behind the ban check, so a way out stays open). A withdrawn application can be reopened with `volunteer.submit` while the edition takes applications. Declined is final for the applicant.
- **Window.** `volunteer.submit` needs a public edition in status `announced` or `open` and the event not yet started: the deadline is `hackathon.start_date`. A `closed` edition refuses new applications as well. Corrections to a pending application are allowed until the edition ends. `volunteer.myApplication` returns the application with `accepting` and `canEdit`, which is what the page reads.
- **Organizers** (Volunteers tab next to Judges in the hackathon admin): `volunteer.list` (filters: status, type, in-person role and time block, mentor topic and online hour; coverage counts per time block and role for the venue and per online hour and topic for mentoring, plus how many chose each type, all split approved and pending and taken over everyone so the counts do not move with the filters; someone who chose both counts in both halves), `volunteer.decide` (approve or decline; `isAdmin`, so bug testers and scanner volunteers are refused; audited as `volunteer.approve` and `volunteer.decline`; either can follow the other; a withdrawn application cannot be decided) and `volunteer.exportApplications` (the filtered rows, audited as `volunteer.export`). `list` and `exportApplications` also refuse bug testers: the answers hold phone numbers. The CSV is built in the browser by `lib/volunteer-csv.ts` and carries the type, and the mentor's topics, hours and experience beside the venue's answers.
- **Emails** (`sendVolunteerApprovedEmail`, `sendVolunteerDeclinedEmail`, Hacklytics theme for a Hacklytics edition): sent once, on the transition into the status, and best-effort. Nothing is sent on submit. The approval says what their type means: shifts and venue details for in person, the Discord's mentor channels for online, both for both.
- **Check-in.** `hackathon_volunteer_application.checked_in_at` and `checked_in_by_id` record that organizers saw the volunteer at the registration desk. Only an approved application can be checked in. An approved in-person volunteer sees a QR pass on their volunteer page (`VolunteerStatusView`, payload `{ type: "VOLUNTEER_CHECK_IN", hackathonId, applicationId }`, polled so it flips to Checked in without a reload). An admin scans it on the Staff check-in desk (`hackathon.scanVolunteerPass`), taps their name there (same procedure, `method: "manual"`), or uses Check in on the Volunteers tab (`volunteer.setCheckedIn`); a second scan answers "already checked in". Every check-in is audited as `volunteer.checkIn` with its `method`, and an undo as `volunteer.undoCheckIn` with the previous `checkedInById` and `checkedInAt`, because the undo clears the stamp. The strip names a person by their account name, never their email. **A volunteer cannot check in a row of their own**, whether the judge row, or their own hacker pass at the event scanner (`scanParticipantPass`, `admit`, `manualEventCheckIn`); full staff are exempt. **Staff check-in is its own desk, apart from the event scanner.** It is the Staff check-in tab of the hackathon admin page (`StaffCheckInTab`) and a tab beside Event scan on `/scan`; it has no event picker and awards no points. It reads only judge and volunteer passes, and a hacker pass sent there answers "This is a hacker pass. Use the event scanner." The event scanner (`ScannerTab`) reads only hacker passes and answers "This is a judge pass. Use Staff check-in." for the others. Both use one parser (`points/pass.ts`, `parsePass`). The by-name list is `hackathon.searchStaffCheckIn`: approved judges, plus for full staff only approved volunteers and holders of the `volunteer` role with no approved application (kind `staff`, with where their application stands), returning a name, a kind and whether they are in, never an email or phone. A checked-in volunteer works the judges alone, because only an admin can take a volunteer's pass. **A volunteer role with no approved application** would be held out for good, with no pass to scan; an admin checks them in by name with `volunteer.checkInByUser`, which in one transaction approves their application (or creates an approved one with blank answers, in person) and stamps it. It is refused for anyone who does not hold the role, for a hackathon-banned account, and for a repeat; the audit row carries `byUser`, `applicationCreated` and `previousStatus`. **Declining, withdrawing or reapplying clears the check-in** (`checked_in_at` and `checked_in_by_id`), as does a hackathon ban's decline: approving again means being seen at the desk again. A decline's audit row keeps the previous actor and time.
- **A volunteer who is not checked in is held out of the hackathon tools.** `hackathonScanner` (`middleware/procedures.ts`, rule in `services/volunteer-check-in.ts`) refuses admin role `volunteer` with FORBIDDEN "Check in at the registration desk before you start your shift." until their application for that hackathon is approved and checked in. No application, or one that is not approved, is refused with a sentence that says an organizer has to approve them first (or check them in by name, which does). Admins, moderators and super admins are never held. The gated procedures are `hackathon.getEventAttendees`, `removeEventAttendance`, `scanParticipantPass`, `admit`, `searchEventCheckIn`, `manualEventCheckIn`, `scanJudgePass`, `searchStaffCheckIn`, `getEventCheckInCode`, and the points store `items`, `searchParticipants`, `lookupParticipant`, `purchase` and `purchases`. `hackathon.myShift` is open to every scanner, so a held-out volunteer's scanner screen can say why and show their pass. Check-in is per edition: another edition's check-in does not unlock this one.
- **Approving does not grant the `volunteer` staff tier.** That tier is check-in scanner access, and organizers still grant it deliberately on the Staff page. The Volunteers tab says so.
- **Discord.** An `approved` application makes the person eligible for the volunteer Discord role, like the staff tier does (see [Discord](./discord.md)). The role code asks `isApprovedVolunteer` / `approvedVolunteerEditions` in `packages/api/src/services/volunteer.ts`, never the table. `volunteer.decide` (approve or decline) and `volunteer.withdraw` re-sync the person's roles after commit, so a decline or a withdrawal takes the role back. The confirmed state of the application page carries the Discord card.
- **Phone.** It lives in `answers.phone` and is only used for contact during the event. Nothing deletes it afterwards yet.

### Content (`content.ts`)

| Procedure | Purpose |
| --- | --- |
| `getResults` | Public results: frozen `hackathon_result` rows plus room-judging placements. Visibility-checked and cached. |
| `projects`, `getPublicProjects` | Submitted projects for the gallery. |
| `myParticipantRecord` | The caller's own participant row. |
| `adminUpdateProject`, `adminWithdrawProject` | Fix links and copy on a team's behalf, or pull a project. Deliberately narrow: not tracks, since tracks decide which judges see it. Pulling sets `withdrawn_by_admin_at`. |

### Hackathon events and check-in

`events.ts` manages the schedule of an edition. Event types: `workshop`, `meal`, `ceremony`, `activity`, `sponsor_session`.

- `createEvent`, `updateEvent`, `deleteEvent` and `adminGetEvents` are admin. `getEvents` is public.
- Each event has `points`, copied onto the attendance row at check-in so later edits change nothing already earned.
- Self check-in: `generateEventCheckInCode` and `clearEventCheckInCode` (admin) and `getEventCheckInCode` (scanner) manage a short code shown at the event. A hacker enters it through `checkIn` in `packages/api/src/routers/points/me.ts`. It works only when `self_check_in` is on, the hacker is already `checked_in`, and the time is from 15 minutes before the start to the end. See [Points](points.md).
- Staff check-in (`admin.ts`, scanner role): `scanParticipantPass` (QR pass), `admit` (name search at the desk, recorded as a manual check-in plus an audit entry), `searchEventCheckIn`, `manualEventCheckIn`, `getEventAttendees`, `removeEventAttendance`.

Rule breaks: a check-in is refused and rolled back if its time strictly overlaps an event the person is in, or it lands within 30 minutes (`CHECK_IN_GAP_MS`) of their last `checkedInAt`. Meals are exempt both ways. `packages/api/src/services/check-in-flags.ts` then writes a `hackathon_check_in_flag` row (one per person, event and conflicting event, with an attempt count). Organizers and judges read it as a flag on the team for prize review. Hackers never see it. Club-level events are in [Events](events.md).

## Data

Schema: `packages/db/src/schemas/hackathons.ts`.

| Table | Holds |
| --- | --- |
| `hackathon` | Edition: dates, deadline, status, `max_participants`, prizes, tracks, challenges, `is_public`, `judging_active`. |
| `hackathon_participant` | One per user per edition: status, form answers, consent, `acceptance_wave`, `attendance_confirmed_at`, `checked_in_at`, team link. |
| `hackathon_interest` | Interest list, with per-recipient email sent and failed stamps. |
| `hackathon_application_draft` | An unsubmitted application, one per user per edition, with the reminder stamp. Deleted when the person registers. |
| `hackathon_team`, `hackathon_project` | Teams (max 4 by default) and submissions (`draft`, `submitted`, `judging`, `winner`). |
| `hackathon_event`, `hackathon_event_attendee` | Schedule and who attended. |
| `hackathon_check_in_flag` | Refused check-ins, for prize review. |
| `hackathon_announcement`, `hackathon_announcement_recipient` | Messages and their frozen audience. |
| `hackathon_ban` | Banned emails. |
| `hackathon_volunteer_application` | A volunteer application, one per user per edition: status, answers (`jsonb`), reviewer and review time, and when and by whom organizers checked them in. Schema: `packages/db/src/schemas/volunteer.ts`. |

## Limits and edge cases

- Acceptance waves are 1 to 500 per call on the server (the admin UI limits a wave to 200, `MASS_EMAIL_BATCH`), capped at remaining seats.
- Announcements send up to 500 recipients per call.
- Application reminders send up to 200 per run.
- Delete is hard and cascades to participants, teams, projects and votes. Set `cancelled` instead if people should still see the edition.
- Hackathon, roster and registration lists are cached and evicted on writes, so a stale list for a few seconds is possible.

## Code and tests

- Routers: `packages/api/src/routers/hackathon/` (merged in `index.ts`) and `packages/api/src/routers/team.ts`.
- Services: `packages/api/src/services/check-in-flags.ts`, `packages/api/src/services/fanout.ts`, `packages/api/src/services/application-drafts.ts`, `packages/api/src/services/application-reminders.ts`, `packages/api/src/services/volunteer.ts`.
- Portal pages under `sites/mainweb/app/(portal)/`: `hackathons`, `hacklytics`, `submit`, `checkin`, `scan`, `admin/hackathons`. Admin components are in `sites/mainweb/components/admin/hackathons/` (`AcceptanceWaves`, `AnnouncementsTab`, `ScannerTab`).
- Tests in `packages/api/src/.internal-tests/`: `hackathon-flow`, `hackathon-admin-edge`, `hackathon-interest`, `participant-edge`, `qr-checkin`, `announcements`, `application-drafts.db` and `volunteer.db` (both need `TEST_DATABASE_URL`).
