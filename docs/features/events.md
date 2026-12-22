# Club events and check-in

Club events are the meetings, workshops and bootcamp sessions the club runs through the year. Staff create an event and get a QR code. Anyone signed in can scan that QR to record attendance, member or not. Officers at the door can also scan a member's pass or look someone up by email. The public `/events` page lists what is coming. Bootcamp sessions show on `/bootcamp` instead (see [Club events and bootcamp sessions](#club-events-and-bootcamp-sessions)).

These are separate from hackathon weekend events, which have their own tables, points and rules. See [Hackathons](./hackathons.md) and [Points](./points.md).

## Club events and bootcamp sessions

Both are rows in the `event` table, told apart by `kind`, which is `club` or `bootcamp`. Postgres generates it from `bootcamp_term`, so nothing writes it and it cannot disagree with that column. Filter on `kind`, not on the bootcamp columns. Check-in works the same for both.

| Surface | Shows |
| --- | --- |
| `/events`, `/club` upcoming list, `/admin` event list | Club events only |
| `ClubEventService.AttendanceMetrics` on `/scan/club`, "Events hosted" on `/admin/analytics` | Club events only. Bootcamp attendance is the grid on `/admin/bootcamp` |
| `/scan/club` and `/admin` (Club events) pickers | Both, in separate groups, because officers work the door at both |
| `/club` history and `MyStats` | Both. History labels bootcamp sessions |

- `/bootcamp` (`apps/web/app/bootcamp/page.tsx`) lists the running fall's sessions, up to 30, split into upcoming and past. In spring it says the fall is being replayed and shows the syllabus instead, never sessions. It is a server page revalidated every 300 seconds, reading the sessions from Go (`PublicSiteService.BootcampSessions` with an empty term, which answers with the term it used, through `lib/bootcamp-sessions.server.ts`; [what happens when Go does not answer](../apps/web.md#public-routes)). The summary row comes from `bootcampSummary` in `lib/public-events.ts`: the first or next session with its day and time, read off the scheduled sessions; or the last session once all have passed; or "To be announced" before any are posted. The room is only shown in the portal.
- In fall, `/bootcamp` shows the syllabus only when the term has no sessions. It always shows a "Join in the portal" link to `/club/bootcamp`, where members add the bootcamp for free.
- Sessions from earlier terms do not appear on either public page.

## Check-in flow

```mermaid
sequenceDiagram
  participant Staff as Admin
  participant Door as Attendee
  participant API as ClubEventService
  participant DB as Postgres
  Staff->>API: Create (title, date, cap)
  API->>DB: insert event with random qrCode
  Staff->>Door: show QR on screen or print
  Door->>API: CheckIn(qrCode)
  API->>DB: find event by qrCode
  API->>API: enabled? within 24h of start? bootcamp seat?
  API->>DB: lock event row if capped, insert event_check_in
  DB-->>API: unique violation means already checked in
  API-->>Door: success with event title
```

A scanned QR opens a confirm screen at `/checkin?code=<qrCode>`; the member taps Check in, and only that tap calls `CheckIn`, so a shared link checks nobody in.

`ClubEventService.CheckIn` runs in one transaction and refuses in this order:

| Check | Error |
| --- | --- |
| No event has that `qrCode` | `not_found` "Invalid QR code" |
| `checkInEnabled` is false | `invalid_argument` "Check-in not enabled for this event" |
| Event started more than 24 hours ago | `invalid_argument` "Check-in for this event has closed" |
| `bootcampOnly` and the caller's `bootcampTerm` is not the session's term | `permission_denied` "This session is for members in this semester's bootcamp. Add it for free on the Bootcamp page." |
| Already has a row for this event | `already_exists` "Already checked in" |
| Count of `event_check_in` rows `>= maxCheckIns` (event row locked `FOR UPDATE`, only when capped) | `invalid_argument` "Event is full" |

There is no earliest time: a scan is accepted before the event starts. Membership is not checked. The member row is looked up only so a member's check-in carries `member_id`.

The 24 hour limit matches the public list, which stops marking an event open after the same cutoff, so a photographed QR cannot keep admitting people.

## Officer tools

Officers need full staff (`ACCESS_ADMIN`; a bug tester may read the roster only). Hackathon volunteers are refused: the club door is not theirs. The `/checkin` confirm screen names the event through `PreviewCheckIn` (signed in, read-only, public fields only, `not_found` "That QR is not for a club event."), which records nothing.

| Tool | Method | Behaviour |
| --- | --- | --- |
| Scan a member's pass | `ScanMemberPass` | Looks up `member.pass_code`. `not_found` "Unrecognised pass. It may have been rotated." Returns whether the membership is active. Does not check `checkInEnabled` or the 24 hour limit |
| Check in by email | `ManualCheckIn` | The person must already have an account. Method is stored as `manual` |
| See the roster | `Attendees` | 50 per page by default, max 200, newest first |
| Undo | `RemoveAttendance` | Deletes the row; the next capacity check counts one fewer |

The three check-in writes (`CheckIn`, `ManualCheckIn`, `ScanMemberPass`) share the capacity lock and the unique `(event_id, user_id)` index, so a double tap or two stations scanning the same person produce one row. A member's pass is a UUID rotated with `MemberService.RotatePass`; see [Membership](./membership.md).

Only full staff (and read-only bug testers) can use the scanner at `/scan/club`; hackathon volunteers work the hackathon `/scan` desk instead.

## Managing events (admin)

Staff gate is `ACCESS_ADMIN` (full staff; bug testers read only).

| Method | Notes |
| --- | --- |
| `Create` | Title 200, description 1000, location 200. Optional `maxCheckIns` (positive integer), `bootcampWeek` (1 to 52), `bootcampOnly`. Generates the `qrCode`. Sets `bootcampTerm` from the server clock when a week is given |
| `Update` | Edit in place so the printed QR and the check-ins survive. A cap below the current count is refused (`already_exists`). A field left out stays as it was; `0` clears the cap or removes the bootcamp week, and an empty string clears the description or location |
| `RegenerateQR` | New `qrCode`. The old one stops working |
| `ToggleCheckIn` | Turns check-in on or off |
| `Delete` | Deletes the event and all its check-ins |
| `ListAll` | Up to 100, newest first, with creator. Cached 30s |
| `GetById` | One event with every check-in, user and member name |
| `AttendanceMetrics` | `range` of `term` (default), `90d`, `all`. Events held, check-ins, unique attendees, average per event, active members who attended. Aggregated in SQL, cached 60s per range |

A bootcamp week is unique per term (`event_bootcamp_session_idx` on `bootcamp_week, bootcamp_term`). Creating week 3 twice returns `already_exists` "Week 3 of this bootcamp already has a session." Bootcamp sessions are rows of the same table, so their attendance is the same `event_check_in` data. See [Bootcamp materials](../bootcamp-materials.md).

`AttendanceMetrics` counts the `term` range from the running semester's start, January 5 or July 25 in Eastern time (`membership.TermStart`).

## Reads for attendees

| Method | Gate | Returns |
| --- | --- | --- |
| `List` | public | Up to 50 events of both kinds, newest first, without the sessions of a semester not started, with `status` of `open` or `closed`. `qrCode` is stripped. Cached 30s, one key for all visitors |
| `MyEvents` | signed in | Own last 50 check-ins with event details. Cached 60s |
| `MyStats` | signed in | `total_events`. Cached 60s |

Every write that changes an event or a check-in clears `event*` cache keys.

## Pages

| Route | What |
| --- | --- |
| `/events` | Public. Server-rendered from Go (`PublicSiteService.Events`), revalidated every 300 seconds; [what happens when Go does not answer](../apps/web.md#public-routes). Club events only (no bootcamp sessions). The next 20 events from the start of today in Eastern time, then the last 20 with their attendance. The QR code is never sent. Shows "Full" when the cap is reached |
| `/checkin` | Any signed-in user. Opens the camera scanner and shows their count. Signed-out visitors are sent to `/login` and back |
| `/club` | Member hub with the same scanner and the member's own pass QR |
| `/admin` | Staff event list: create, edit, toggle, QR modal, attendance modal |
| `/admin?event=<id>` | Per-event attendee view (`/admin/attendees` redirects here) |
| `/scan/club` | Officer scanner plus attendance charts (`ClubAttendanceMetrics`) |

The scanner hook (`components/portal/EventCheckIn.tsx`) also recognises a hackathon event poster, which is a link to `/hackathons/<id>/checkin`, and sends the user there instead of treating it as a club code.

## Data

Tables `event` and `event_check_in`, defined in `apps/api/db/migrations/00001_baseline.sql`; queries in `apps/api/db/queries/club_event.sql`.

| Table | Key columns |
| --- | --- |
| `event` | `title`, `event_date`, `qr_code` (unique), `check_in_enabled`, `max_check_ins`, `bootcamp_week`, `bootcamp_term`, `bootcamp_only`, `kind` (generated), `created_by_id` |
| `event_check_in` | `event_id`, `user_id`, `member_id` (null for non-members), `check_in_method` (`qr_code` or `manual`), `checked_in_at`. Unique on `(event_id, user_id)` |

The check-in count is `count(*)` of `event_check_in` rows, taken under the event row lock for the capacity check, and by a count in the same query for `current_check_ins` in event reads (`ListAllEvents` and `ListPublicEvents` in `club_event.sql`). There is no stored counter.

## Code and tests

| What | Where |
| --- | --- |
| Service | `packages/contract/proto/query/v1/club_event.proto`, `apps/api/internal/rpc/clubevent/` (`clubevent.go`, `read.go`, `metrics.go`), queries in `apps/api/db/queries/club_event.sql` |
| Eastern day helper | `StartOfEasternDay` in `apps/api/internal/jstime/eastern.go` (the site's copy is `startOfEasternDay` in `apps/web/lib/eastern-time.ts`) |
| Public page | `apps/web/app/events/page.tsx`, `apps/web/lib/rpc/public.ts`; Go side `packages/contract/proto/query/v1/public_site.proto`, `apps/api/internal/rpc/publicsite/` |
| Components | `apps/web/components/portal/EventCheckIn.tsx`, `EventQR.tsx`, `EventFormModal.tsx`, `EventAttendanceModal.tsx`, `EventOptions.tsx`, `ClubScannerTab.tsx`, `ClubAttendanceMetrics.tsx` |
| Tests | `apps/api/internal/rpc/clubevent/` (`door_test.go`, `events_test.go`, `metrics_test.go`, `access_test.go`), `apps/api/internal/jstime/eastern_test.go` |
