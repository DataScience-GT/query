# Judging day

Judges sit in rooms and grade at the judge desk, and organisers watch the board and step in. See also [setup](./setup.md) and [scoring and results](./scoring-and-results.md).

Desk methods are in `JudgingDeskService` (`packages/contract/proto/query/v1/judging_desk.proto`, handlers in `apps/api/internal/rpc/judgingdesk/`). Every desk call names its edition. A member's access is per edition, and a guest's cookie opens only the edition its room belongs to.

The desk polls (projects and itinerary every 15 s, announcements 30 s, heartbeat 60 s). There is no background worker: each read first submits drafts whose time ran out.

## Entering the desk

### Member judge

1. Sign in and open `/judge/<hackathonId>`, or scan a room QR code.
2. Get checked in. Staff do one of these:
   - Scan the judge's pass at the staff check-in desk: the hackathon admin page (Check-in tab, Judges and volunteers), or `/scan` (Judges and volunteers).
   - Find the judge by name at the same desk.
   - Press Check in on the admin page (People tab, Judges).
3. Pick a room.

### Guest judge

1. Scan the room's QR code. A signed-out guest is sent to sign in first, and any account works ([QR links](./setup.md#qr-links)).
2. On `/judge/guest/<hackathonId>`, give a name.
3. Wait for an organiser to let you in (`AdmitGuest`). Until then the desk shows a waiting screen and every judging call returns `permission_denied`.

A guest takes their seat in the room when they are let in, so a room whose only guest is waiting does not count as staffed. Guests cannot move: `JoinRoom` and `LeaveRoom` refuse them.

### Check-in rules

- A member judge must be checked in before any write at the desk. Otherwise the call fails with "Check in at the registration desk before you start judging." and the desk shows their pass.
- Reads stay open, and so do the writes that let go of work: `LeaveRoom`, `Heartbeat`, `ReleaseGrading`. The rule is `AssertCheckedIn` (`apps/api/internal/judging/principal.go`).
- A QR scan seats a member only once checked in.
- Guests skip check-in: the organiser letting them in covers it.
- Organisers and admins who grade as a member get no bypass. One with no `judge` row for the edition is told they are not on the roster.
- Check-in stamps `judge.checked_in_at` once, and a second scan answers "already checked in". It is audited as `judge.checkIn` (`method` `scan` or `manual`), and an undo as `judge.undoCheckIn` with the previous actor and time.
- Undoing a check-in, or deactivating the judge (`JudgeService.SetActive`), refuses the next write and closes their open seats. Drafts and holds stay.

The desk has three views: `projects`, `submitted` and `shortlist`. Scheduled judges also get an itinerary of their presentations.

## Presence

A seat is a row in `judging_presence` (`judge_id`, `room_id`, `joined_at`, `last_seen_at`, `left_at`). A judge has at most one row with no `left_at`.

| Event | Effect |
| --- | --- |
| QR scan, `JoinRoom`, or a guest being let in | `SeatJudge` refreshes `last_seen_at` in the same room. In a different room it closes the old row and opens a new one |
| Desk heartbeat, every 60 s | `Heartbeat` sets `last_seen_at`. The desk sends none while the judge is not checked in, and a heartbeat from a member who is not checked in closes their seat |
| `LeaveRoom` (members) | Sets `left_at` |
| Room archived | Closes every open seat in the room |
| Room link revoked | Ends the room's guest sessions and their seats. Member judges stay |

### What counts as staffed

These use a 15 minute window on the heartbeat:

- The schedule board: a room is staffed when a seat has no `left_at` and `last_seen_at` is within 15 minutes. "Move presentation" offers only staffed rooms of the right challenge.
- The overview's `judgesSeated` count.
- The admin room list.

Live re-balance uses its own, stricter thresholds ([re-balance](./adaptive.md#4-live-re-balance)).

A seat also gates grading. It counts only while open and the room is not archived. A sponsor challenge can be graded by a member only from a seat in the room that serves it. A general challenge can be graded from anywhere, unless it is scheduled and a schedule is saved.

### Leaving a room

`LeaveRoom` closes the seat. Drafts, evaluations and assigned presentations stay.

- The room stops counting as staffed once no other heartbeat is recent.
- The judge cannot start a new scheduled evaluation ("Join the room or table that judges this challenge...").
- Joining another room moves them.
- With auto re-balance on, a judge who left and did not join another room within the grace period can lose presentations to [receivers](./adaptive.md#who-can-receive-work). A judge who never arrived gets no new ones. Once judging has started and one of their presentations is within 10 minutes of starting, they lose every presentation not yet started.

A guest's seat ends when the link is revoked or the room is archived. When the 8 hour session expires, nothing closes the row, but the guest drops off the schedule roster.

## Projects and queue judging

`Projects` lists the projects for one challenge. By default it shows those presenting in the judge's room that they have not judged, in presentation order, with their own assigned ones first. Each row has a [grading state](#grading-hold).

`NextProject` picks the next one:

- Untimed (`unscheduled`, `remote`, or `scheduled` before a schedule is saved): the first 3 open projects in the judge's own shuffled order. They can skip up to 20; a skipped project goes to the back, so the next one moves into the first 3.
- Scheduled with a saved schedule: only presentations running now in the judge's room. With no seat there, the desk asks them to join a room.

The same list (`LoadQueue`) checks a judge's first claim of a project, so a judge can only claim what is on offer. `StartGrading` takes the judge's skips; a save or submit with no draft does not.

### Autosave

The sheet saves as the judge types, one save at a time, each naming the draft revision it last saw. A stale revision means another window saved, and autosave stops. After a failed connection it first reads the draft: if that holds answers this window sent, the save did land, and autosave carries on from it.

When a countdown reaches zero the sheet sends what is left, retrying for 13 seconds, inside the 15 second grace.

## Itinerary and appointment status

The desk itinerary lists the judge's assigned presentations whose deadline has not passed, soonest first: title, room and building, start and deadline, `graded`, `takenOver` and `inRoom`. It also runs the [re-balance](./adaptive.md#4-live-re-balance), at most every 30 seconds per server process.

### How status is derived

The organiser board and the hacker itinerary both use `AppointmentStatus` (`apps/api/internal/judging/appointment.go`). Evaluations decide once any exist, and the clock decides before that.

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
| `complete` | At least one evaluation, and every one has every rating |
| `incomplete` | An evaluation exists but one lacks a rating |
| `missed` | No evaluation and `now >= deadlineAt + 15 s` (`DeadlineGrace`) |
| `pending` | Started, nothing submitted, grading still open |
| `future` | `startsAt` not reached |

- Only evaluations count, not drafts. A draft still open at the deadline is submitted by the next read (`ReconcileDueDrafts`, 50 per batch).
- A project is graded once per challenge, so a second judge in the room does not hold the slot open.
- `deadlineAt = startsAt + setup + judging`. `endsAt` adds teardown, which cannot save a slot.
- An evaluation belongs to an appointment when it names it, or when it names none and its challenge is under the appointment's.
- The board marks a slot `canMove` when its status is `future` or `missed` ([scheduler](./scheduler.md)).

## Grading hold

Each project is graded once per root challenge, by one judge (`apps/api/internal/judging/grade/hold.go`). For one judge, a project is:

| State | Meaning |
| --- | --- |
| `mine` | They graded it, or hold a live draft |
| `graded` | Another judge graded it |
| `in_progress` | Another judge holds a live draft |
| `reserved` | Free, but kept for its assigned judge until the takeover time |
| `open` | Free to take |

- A draft holds the project for 10 minutes (`GradingHold`) after its last save. On a scheduled presentation it also holds until the deadline. After both, another judge can start and take the hold. A draft whose time ran out unsubmitted holds nothing.
- Opening a project (`StartGrading`) creates an empty draft, so the hold starts at open. It runs the same checks as a first save.
- Skipping a project or closing an unsaved sheet releases it at once (`ReleaseGrading`, only a never-saved draft with no evaluation). A saved draft stays.

## Takeover

A presentation can have one assigned judge (`judging_appointment.assignedJudgeId`). Rules in `apps/api/internal/judging/timing.go`:

- From `startsAt` until the takeover time, only the assigned judge can start grading. Others see `reserved` with an `opensAt` time, and the message never names the judge.
- Takeover time is `startsAt + min(5 min, setup + judging / 2)`. With the default 2 + 6 minutes it is 5 minutes. A shorter slot opens halfway through judging. Without slot minutes it is 5 minutes.
- After that, any judge allowed to grade it there can take it, unless the assigned judge has started. Their draft holds the project.
- The assignment is not rewritten. A takeover is a different judge's evaluation. The assigned judge's itinerary shows "Being graded" while the other draft is live, then `graded`.
- The board shows the assigned judge's progress per started presentation: "Grading", "Graded", "Taken over" or "Assigned judge has not started".

Other timing rules for scheduled challenges (`CheckTiming`):

- A first evaluation needs a seat in a room that serves the challenge. Editing an existing one before the deadline needs no seat.
- The presentation must have started.
- After `deadlineAt` plus the 15 s grace, a judge can neither submit a first evaluation nor edit one. A draft saved before the deadline is submitted by the next read.

Untimed challenges have no deadline: a submitted evaluation stays editable while judging is open.

## Announcements

There is one current message for everyone and one per room. The desk shows both, global first. Guests see only messages with `includeGuests`. Organisers set them with `SetAnnouncement`. Archiving a room clears its message.

## What hackers see

`JudgingHackerService.Itinerary` always returns the project's challenges. Rooms, times and statuses appear only once `itineraryPublished` is on. Remote challenges never appear.

In emergency mode, with the itinerary published, any checked-in hacker can look up any project (`SearchProjects`), and the team roster and `Feedback` are hidden. See [claims](./setup.md#claims).

## Live re-balance

A judge who walks out, stops sending heartbeats or never arrives can have open presentations given to [receivers](./adaptive.md#who-can-receive-work). Organisers can also move or re-assign presentations by hand. See [adaptive](./adaptive.md#4-live-re-balance). The switch is `judging_config.auto_rebalance` (`SetAutoRebalance`, default on).

## Tests

Tests sit beside the code in `apps/api/internal/judging/`, `apps/api/internal/rpc/judgingdesk/` and `apps/web/components/judge/__tests__/`.
