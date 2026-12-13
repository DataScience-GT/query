# Judging day

What happens once judging is open: judges sit in rooms and grade from the judge desk, the system tracks who is where, and organisers watch the board and step in. Used by member and guest judges, organisers, and the hackers waiting to present. Back to the [judging overview](./README.md); setup is in [setup](./setup.md); scores are in [scoring and results](./scoring-and-results.md).

Desk methods are in `JudgingDeskService` (`packages/contract/proto/query/v1/judging_desk.proto`, handlers in `apps/api/internal/rpc/judgingdesk/`). Every desk call names its edition. A member's access is per edition, and a guest's cookie only opens the edition its room belongs to. Reads are polled (desk 15 s, announcements 30 s, heartbeat 60 s), so nothing here is cached, and each read first submits any drafts whose time ran out. There is no background worker.

## Entering the desk

1. A member judge signs in and opens `/judge/<hackathonId>`, or scans a room QR code. A guest scans the QR code and lands on `/judge/guest/<hackathonId>`, where `GuestNameGate` asks for a name (`SetGuestName`, which calls `NameGuest`). Until an organizer lets them in (`AdmitGuest`), `GuestWaiting` shows and every judging call returns `permission_denied`. A guest takes their seat in the room (`SeatJudge`) when they are let in, not when they give a name, so a room whose only guest is waiting does not count as staffed. See [QR links](./setup.md#qr-links).
2. `Context` says who the judge is and whether a name is needed. Every desk call resolves the principal (`desk` in `judgingdesk.go`, over `ResolveDeskPrincipal`); `judge` additionally requires a member, or a named guest an organizer has let in. `Context` reports `admitted`.
3. A member judge must be checked in before any write at the desk. Staff scan the judge's pass on the Staff check-in desk (the Staff check-in tab of the hackathon admin page, or the same tab at `/scan`; `HackathonCheckInService.ScanJudgePass`), find them by name there (`HackathonCheckInService.SearchStaffCheckIn`), or press Check in on the Judges tab (`JudgeService.SetCheckedIn`); all stamp `judge.checked_in_at` and `checked_in_by_id` once, and a second scan answers "already checked in". Every check-in is audited as `judge.checkIn` with `method` `scan` or `manual` (a tapped name is manual), and an undo as `judge.undoCheckIn` with the previous actor and time, since the undo clears the stamp. Until then `Context` reports `checkIn: { checkedIn: false, passId }` and `JudgeCheckIn` shows the pass instead of the desk. Reads stay open. The gate is one rule, `AssertCheckedIn` in `apps/api/internal/judging/principal.go`: the `judge` helper in `judgingdesk.go` takes a `checkedIn` flag, and every write passes true, so the call is refused with `permission_denied` "Check in at the registration desk before you start judging." unless the principal is a guest (an organizer already let them in, which is their check-in) or has `checked_in_at`. Reads pass false, and so do the writes that let go of what the judge holds (`LeaveRoom`, `Heartbeat`, `ReleaseGrading`). `TestEveryDeskWriteIsRefusedBeforeCheckIn` in `judgecheckin_test.go` walks every desk write to prove it. An organizer or admin who grades as a member gets no bypass; one with no `judge` row for the edition is told they are not on the roster. Undoing a check-in (or taking the judge's approval away with `JudgeService.SetActive`) refuses the next write but keeps drafts and holds, and closes the judge's open presence rows, so they stop showing in a room. A QR scan seats a member only once checked in (`ActivateRoomLink`).
4. A member picks a room with `Rooms` and `JoinRoom`. A guest is already seated in the room their link opened and cannot move (`JoinRoom` and `LeaveRoom` return `permission_denied` for guests).

The desk has three views (`JudgeDesk.tsx`): `projects`, `submitted` and `shortlist`. Scheduled judges also get an itinerary of their assigned presentations (`Itinerary`).

## Presence

A judge's seat is a row in `judging_presence`: `judge_id`, `room_id`, `joined_at`, `last_seen_at`, and `left_at`. A unique index on `judge_id` where `left_at` is null means a judge has one open row at a time.

| Event | Effect on the row |
| --- | --- |
| Scan a QR code, `JoinRoom`, or a guest naming themselves | `SeatJudge` (`apps/api/internal/judging/principal.go`) locks the judge row, then: same room, refresh `last_seen_at`; different room, close the old row with `left_at` and insert a new one |
| Desk heartbeat | `Heartbeat` sets `last_seen_at` on the open row. The desk calls it every 60 seconds through `useHeartbeat`, and not at all while the judge is not checked in (`useHeartbeat(hackathonId, enabled)`). It returns the room id, or null when the judge has no open seat. For a member who is not checked in it closes the open seat (sets `left_at`) instead of refreshing it and returns null, so a stale heartbeat cannot keep them in a room. |
| `LeaveRoom` | Sets `left_at` on the open row (members only) |
| Room archived | `EmptyRoom` closes every open row in the room, members included |
| Room link revoked | Guest sessions in the room are revoked and their open presence closed. Member judges keep their seats. |

### What counts as staffed

Several places read the heartbeat. The first three use the same window of 15 minutes:

- `StaffedRoomIDs` (`apps/api/internal/judging/schedule/board.go`, `staffedWithin`): a room is staffed when a presence row has no `left_at` and `last_seen_at` is within 15 minutes. The schedule board shows it per room, and the "where could this presentation move" choices only offer staffed rooms of the right challenge, since a slot in an empty room is a presentation nobody sees.
- `JudgingAdminService.Overview` (`seatedWindow` in `apps/api/internal/rpc/judgingadmin/console.go`): `judgesSeated` counts open rows seen in the last 15 minutes. Older rows are treated as a closed laptop, not a judge in the room.
- `JudgingAdminService.ListRooms` (`seatedWindow`): the per-room live state in the admin room list.
- Live re-balance (`schedule/rebalance.go`): its own thresholds, below.

Seated is not the same as present for re-balancing. The live re-balance uses stricter and different thresholds (a short grace after leaving a room, a quiet period after a missed heartbeat, and lateness for judges who never joined) and is described on [adaptive](./adaptive.md#4-live-re-balance).

A seat also gates grading. `SeatOf` returns the room only if the presence is open and the room is not archived. At a scheduled challenge a judge who leaves their room is told to join a room that serves the challenge before they can start (see below). A sponsor (non-general) challenge can only be graded by a member from a seat in the room that serves it (`MemberScope`, `memberMayGrade` in `apps/api/internal/judging/grade/store.go`); general challenges can be graded from anywhere unless they are scheduled and a schedule is saved.

### Leaving a room

`LeaveRoom` closes the seat but does not delete anything: drafts stay, evaluations stay, assigned presentations stay assigned. The consequences are:

- The room stops counting as staffed once no other judge's heartbeat is recent.
- The judge cannot start a new scheduled evaluation (`CheckTiming` returns "Join the room or table that judges this challenge...").
- Joining another room moves them, because `SeatJudge` closes the old row first.
- With auto re-balance on, presentations assigned to a judge who left and did not join another room within the grace period can be moved to receivers, the guests and members who are here (see [adaptive](./adaptive.md#who-can-receive-work)). A judge who never arrived keeps their presentations until 10 minutes before each one, and is never given new ones. See [adaptive](./adaptive.md#4-live-re-balance).

Guests never leave: their seat ends when the link is revoked or the room is archived. Nothing closes a guest's presence row when the 8-hour session expires; the row stays open with a stale `last_seen_at`. The guest drops off the schedule roster, though, because `readRoster` keeps only guest sessions that are unexpired, not revoked and let in. Only `RevokeRoomAccess`, `EmptyRoom`, `SeatJudge` and `LeaveRoom` set `left_at`.

## Projects and queue judging

`Projects` lists the projects to judge for one challenge. By default it shows those presenting in the judge's room, not yet judged by them, in presentation order, with the judge's own assigned presentations first. Each row carries a grading state (below). `NextProject` picks the next one:

- Untimed challenge (`unscheduled`, `remote`, or a `scheduled` one while no schedule is saved): the judge's own hashed order, first three open projects (`QueueWindowSize`), with a `skip` list of up to 20 projects they turned down.
- Scheduled challenge with a saved schedule: only presentations running now in the judge's room, no window limit.

Before a schedule is saved, a `scheduled` challenge such as the default General is queue-judged with the same `QueueWindowSize` of 3 and no seat check; seat, start and deadline checks apply only once a schedule is saved (`LoadQueue` sets `Timed` from the saved schedule and the mode).

`LoadQueue` in `apps/api/internal/judging/grade/queuestore.go` is shared by `NextProject` and the check on a judge's first claim of a project (`AssertQueueOffers`), so the two never disagree about what is on offer. A scheduled challenge with a saved schedule and no seat returns `needsRoom`.

## Itinerary and appointment status

`Itinerary` lists the judge's assigned presentations that have not passed their deadline, soonest first: title, room and building, start and deadline, whether it was graded (`graded`), whether another judge started it after the takeover time (`takenOver`), and whether the judge is in that room (`inRoom`). It also calls `RebalanceIfDue`, which runs at most every 30 seconds per process, so the desk itself drives re-balancing.

### How status is derived

`AppointmentStatus` (`apps/api/internal/judging/appointment.go`) is a pure function. The organiser board (`WithStatus` in `apps/api/internal/judging/schedule/board.go`) and the hacker itinerary both use it. Evaluations decide once any exist, and the clock decides before that.

```mermaid
stateDiagram-v2
  [*] --> future
  future --> pending: startsAt reached
  pending --> missed: deadline plus 15s grace, no evaluation
  pending --> incomplete: evaluation lacks a rating
  pending --> complete: evaluation holds every rating
  incomplete --> complete: rating added
  missed --> complete: evaluation arrives later
  missed --> [*]
  complete --> [*]
```

| Status | Rule |
| --- | --- |
| `complete` | At least one evaluation, and every one holds every rating (`RatingsComplete`) |
| `incomplete` | An evaluation exists but one is short of a rating |
| `missed` | No evaluation and `now >= deadlineAt + DeadlineGrace` (15 s) |
| `pending` | Started, nothing submitted, grading not yet closed |
| `future` | `startsAt` has not been reached |

Notes:

- Only evaluations matter, not drafts. A draft that is open at the deadline is submitted for the judge when the next read reconciles it (`ReconcileDueDrafts`, 50 per batch, using `SKIP LOCKED`). Until that happens the slot would read `missed`, so the hacker itinerary and board reconcile before reading.
- A project is graded once per challenge, so a second judge sitting in the room does not hold the slot open.
- `deadlineAt = startsAt + setup + judging`. `endsAt = startsAt + slot length` includes teardown. Teardown time after the deadline cannot save a slot.
- An evaluation belongs to an appointment when it names it, or when it names none and its challenge sits under the appointment's.
- The board marks a slot `canMove` when its status is `future` or `missed`. Moving presentations is covered in [scheduler](./scheduler.md).

## Grading hold

Each project is graded once per root challenge, by one judge (`apps/api/internal/judging/grade/hold.go`). The state of a project for one judge:

| State | Meaning |
| --- | --- |
| `mine` | They graded it, or hold a live draft |
| `graded` | Another judge graded it |
| `in_progress` | Another judge holds a live draft |
| `reserved` | Free, but kept for the judge assigned to it until the takeover time |
| `open` | Free to take |

A draft holds the project for `GradingHold` (10 minutes) after its last save. A draft on a scheduled presentation also holds until the presentation's deadline. A draft left alone past both holds nothing, and another judge who starts takes the hold over.

`StartGrading` creates or touches an empty draft when a judge opens a project, so the hold starts at open rather than at the first save. It runs the same checks a first save would: judging is open, the guest session is live, the project is in the challenge, the grading lock, the queue offers it, and timing allows it. `ReleaseGrading` deletes the judge's own draft only while it is revision 0 and they have no evaluation, so skipping a project or closing an unsaved sheet gives it back at once. A saved draft is work and stays. Writers of one project's grade serialise on a Postgres advisory lock keyed by project and challenge (`lockGrading` in `grade/store.go`, `LockKey` in `grade/hold.go`).

## Takeover

A presentation can have one assigned judge (`judging_appointment.assignedJudgeId`). Rules in `apps/api/internal/judging/timing.go`:

- From `startsAt` until the takeover time (`TakeoverAt(startsAt, slot)`), only the assigned judge may start grading it. Others see it as `reserved` with an `opensAt` time, and the message never names the assigned judge.
- The takeover time is `startsAt + min(TakeoverAfter, setup + judging / 2)`. `TakeoverAfter` is 5 minutes. With the defaults (2 + 6) the half-slot rule gives 5 minutes, so nothing changes; in a shorter slot the takeover opens halfway through judging, before the deadline. Without slot minutes it is a flat 5 minutes.
- After that, any judge who may grade it there can take it, as long as the assigned judge has not started. The assigned judge's draft holds the project, so a takeover cannot take one the assigned judge already opened.
- The assignment is never rewritten to hand the project over. A takeover is simply a different judge's evaluation. The assigned judge's itinerary then shows `takenOver: true` (displayed as "Being graded") while the other judge's draft is live (`in_progress`). Once that judge submits, it shows `graded: true` and `takenOver: false`. The flag does not check the takeover time.
- The organiser's board shows the assigned judge's progress per started presentation (`JudgeProgress`, from `apps/api/internal/judging/schedule/progress.go`): "Grading", "Graded", "Taken over" (another judge has a draft or an evaluation), or "Assigned judge has not started" once the takeover time has passed with no draft or evaluation.

The reason for the delay is that the assigned judge may be walking over from another room.

Other timing rules for scheduled challenges (`CheckTiming`): to write a first evaluation the judge must be seated in a room serving the challenge (editing an existing evaluation before the deadline needs no seat); the presentation must have started; after `deadlineAt` (plus the 15 s write grace) a judge can neither submit a first evaluation nor edit one. A draft saved before the deadline carries it, so the next read submits it. Untimed challenges have no deadline: a submitted evaluation stays editable while judging is open.

## Announcements

`judging_announcement` holds one current message for everyone and one per room. `Announcements` returns both, global first. Guests see only messages with `includeGuests`. Organisers set them with `SetAnnouncement`. Archiving a room clears its message.

## What hackers see

`JudgingHackerService.Itinerary` returns the project's challenges always, and rooms, times and statuses only once `itineraryPublished` is on. It reconciles due drafts first, then builds the itinerary with `BuildItinerary` (`apps/api/internal/judging/itinerary.go`), using the same `AppointmentStatus`. Remote challenges never appear. In emergency mode, with the itinerary published, any checked-in hacker can look up any project through `SearchProjects`, and the team roster and `Feedback` are hidden. See [claims](./setup.md#claims).

## Live re-balance

If a judge walks out, stops sending heartbeats or never arrives, their open presentations can be given to receivers (see [adaptive](./adaptive.md#who-can-receive-work)), and an organiser can move or re-assign presentations by hand. That is on [adaptive](./adaptive.md#4-live-re-balance). The switch is `judging_config.auto_rebalance` (`SetAutoRebalance`, default on).

## Tests

`appointment_test.go`, `timing_test.go`, `claims_test.go`, `itinerary_test.go` and `principal_test.go` in `apps/api/internal/judging/`; `grade/hold_test.go`, `grade/queue_test.go` and `grade/queuestore_test.go`; `schedule/board_test.go` and `schedule/rebalance_test.go` for staffing and absence. The desk handlers are tested in `apps/api/internal/rpc/judgingdesk/` (`judgecheckin_test.go` for the check-in gate, `seating_test.go`, `queuewindow_test.go`, `record_test.go`). Desk helpers: `apps/web/components/judge/__tests__/desk.test.ts`, `apps/web/components/judge/__tests__/answers.test.ts`, `apps/web/components/judge/__tests__/draft-mirror.test.ts`.
