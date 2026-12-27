# Adaptive judging features

Four features that react to the real event. Setup advice, auto-sized rooms and a suggested timing appear while planning on the Schedule tab. Live re-balance runs once a schedule is saved. The slot model and seat capacity are in [scheduler](./scheduler.md), and measured results in [simulations](./simulations.md).

## 1. Setup advice

`Preview` returns `advice`, plain suggestions about the solved timetable, also when the solve failed (`apps/api/internal/judging/schedule/advice.go`). At most 4 items show, in this order, so later kinds are cut first.

| Kind | Fires when | Button |
| --- | --- | --- |
| `window` | The solve failed on capacity or overload and the plan needs more slots than the window holds. Says how many minutes the window must be (`needed x slot length`) | none |
| `judges` | The solve worked but some presentations have no judge who can cover them. Says how many, and about how many more table judges would cover them. If no table judge may grade a challenge, it says to check permissions | none |
| `moreTables` | One general challenge decides the end (it finishes after every sponsor and past 80% of the window), or it did not fit and has rooms. Judges must have spare seats | `addTables` |
| `sponsorRoom` | Sponsor challenges decide when judging ends, and one more room each would end it at least one slot sooner | `addRooms` |
| `unusedTables` | The judges cannot staff some tables ([auto-sized rooms](#2-auto-sized-rooms)) | `archiveTables` |

The numbers:

- **`judges`**: extra judges = `max(1, ceil(busiest x (MaxConsecutive + 1) / MaxConsecutive) - members)`, where `busiest` is the most presentations in one slot in rooms without a guest judge.
- **`moreTables`**: `spareSeats = seats - unstaffed rooms` ([seat capacity](./scheduler.md#seat-capacity)). Tables to add = `min(spareSeats, want - have)`, where `want = ceil(presentations / floor(slots x 0.8))`. The button creates them in the building of one of that challenge's tables.
- **`sponsorRoom`**: for the sponsors that finish in the last slot, the new end is the largest of `ceil(presentations / rooms)` for each general challenge, the other sponsors' finish and `ceil(presentations / (rooms + 1))` for the tied ones. It reports `saved x slot minutes`, and says more judges are needed if the new rooms exceed the seats.

When several sponsors finish in the same last slot, one more room for only one would not end the day sooner, so the advice treats them as one change:

- The message names them ("A decides", "A and B decide", or "5 sponsors decide" past four).
- It adds one room per tied sponsor, in a building where that sponsor has one.
- The new name continues the sponsor's numbering ("Room 2" then "Room 3"), skipping names used in that building. A sponsor with no numbered rooms gets "<label> N".

The buttons call `ArchiveRooms`, `CreateTables`, or `CreateRoom` once per room, then preview again. `CreateRoom` stops at the first failure, keeping the rooms already added. Buttons are disabled in read-only mode.

## 2. Auto-sized rooms

Enter every table you have. The scheduler leaves out the ones judges cannot sit at once (60 member judges give 48 seats), and drops up to 3 more if presentations would still have no judge ([trimming](./scheduler.md#trimming-tables-to-what-judges-can-staff)). The preview shows `roomsLeftOut`.

Left-out tables still show in the room list. The `unusedTables` button archives them with `JudgingAdminService.ArchiveRooms` (1 to 500 rooms):

- One room that has scheduled presentations, or belongs to another edition, refuses the whole batch.
- Archiving a room signs out its guests, closes every open seat, clears its announcement and sets `archived_at`.
- Each room gets a `judging.archiveRoom` audit entry.

Archived rooms leave the plan and the judge desk. The admin room list still shows them. Archive before saving a schedule; after that, a room with appointments must be emptied first.

## 3. Smart defaults: `SuggestTiming`

The planner opens with a window filled in. `SuggestTiming` returns nothing when nothing is entered yet or a schedule is saved.

1. The start is the next quarter hour at least 15 minutes from now.
2. It uses the default minutes (2 setup, 6 judging, 2 teardown, breaks 10 and 20), not what is in the form.
3. `lowest` is the larger of the busiest challenge's presentations divided by its rooms (rounded up) and the longest chain of one project's presentations with same-building breaks.
4. It tries `ceil(lowest x 1.2)` slots (at most 1440) with the real judge roster. On failure it grows by 1.25x, up to 4 more times.
5. It returns `timing`, a `basis` (projects, presentations, rooms, member judges) and `spareMinutes`, the unused part of the window.

The planner fills only empty fields. **If all five sizes fail, it still suggests the largest one, with `spareMinutes` 0**, so check the preview.

## 4. Live re-balance

Once a schedule is saved, re-balance moves the open presentations of absent judges to [receivers](#who-can-receive-work), even before judging starts. It changes only the judge, never the room or time, and leaves everyone else's work alone.

**A judge who joins a room to test and then leaves counts as absent after 5 minutes and loses their presentations.** Turn off "Re-balance automatically" while testing.

### There is no background worker

Re-balance runs only when someone reads the board (`Get`) or a judge's desk reads its itinerary (`Itinerary`), at most every 30 seconds per server process. **If nobody reads either, nothing moves.**

So the delay is the absence limit (5 minutes after leaving, or 10 after the last heartbeat), plus up to 30 seconds, plus the time to the next read. A failed run is logged and never fails the read.

### Who counts as absent

Only member judges can be absent (`AbsentJudgeIDs` in `apps/api/internal/judging/schedule/rebalance.go`). Guests always count as here. A guest whose 8 hour session lapsed is off the roster and neither holds nor receives work.

| Rule | Condition |
| --- | --- |
| Left | All their seats are closed, the latest more than 5 minutes ago (`LeftGrace`) |
| Went quiet | An open seat's newest heartbeat is more than 10 minutes old (`QuietAfter`) |
| Missed one | An appointment of theirs is `missed`, and they never had a seat or were last seen before it began |
| Never seen | No seat ever, judging has started, and their presentation starts within 10 minutes (`LateWithin`) |

Moving between rooms does not count as leaving, since the new seat is open. The 10 minute limit is longer than a presentation because a locked phone stops the heartbeat, and a judge rests one slot after four.

The desk heartbeat runs every 60 seconds, also while the tab is hidden, and again when the tab or window gets focus.

### Who can receive work

Only receivers get freed presentations:

- guests
- members who are not absent and have an open seat, or were seen within the last 10 minutes

A member who has never been seen gets nothing new, and keeps what they hold until they [count as absent](#who-counts-as-absent). Absent judges lose their open presentations.

### What moves

An appointment is open when it has not started and nothing is drafted or evaluated. A draft whose time ran out unsubmitted does not count, so a presentation moved after that can get a new judge. The draft and its answers are kept. Open appointments with no judge, an absent one, or one on the project's own team, are assigned again. The rest keep their judge and count toward that judge's load and breaks.

It uses the in-app assigner, never CP-SAT. It writes nothing if nothing changes, or if appointments, judges or presence changed while it planned. A presentation that no present judge can take becomes unassigned.

### Switch and record

| What | Where |
| --- | --- |
| `auto_rebalance` (default on) | `judging_config`. Set with `SetAutoRebalance`, audited as `judging.schedule.setAutoRebalance` |
| `last_rebalanced_at`, `last_rebalance_changed` | `judging_schedule` |
| `judging.schedule.rebalance` | Audit entry with no user, `{ changed, kept }` |

The Judges panel has the "Re-balance automatically" box and "Last re-balanced <time>: N presentations moved". N includes presentations that lost their judge and got none.

"Assign judges" is the manual version. It re-picks every presentation not yet started and uses CP-SAT when available. It never gives work to absent members. A judge who joined a room earlier and has since left or gone quiet counts as [absent](#who-counts-as-absent), so have them join a room again first. Members who have never joined a room can be assigned until the earliest open presentation is within 10 minutes of starting. After that only [receivers](#who-can-receive-work) are assigned, and anyone else loses the presentations they had not started. If presence changes while it runs, it is refused with `already_exists`.

### Limits

- A returning judge does not get their presentations back. Run "Assign judges" or edit by hand.
- A presentation with no present judge stays unjudged. It is not moved to a later slot.

## Where the code and tests live

| Piece | Path |
| --- | --- |
| Advice | `apps/api/internal/judging/schedule/advice.go` |
| Absent judges, plan | `apps/api/internal/judging/schedule/rebalance.go` |
| Handlers | `apps/api/internal/rpc/judgingschedule/` (`plan.go`, `judges.go`), `apps/api/internal/rpc/judgingadmin/rooms.go` |
| UI | `apps/web/components/admin/judging/schedule/PlanAdvice.tsx`, `SchedulePlanner.tsx`, `JudgesPanel.tsx` |

Tests sit beside the code.
