# Room-judging scheduler

The scheduler turns "these projects, these rooms, this window" into a timetable: every presentation gets a room and a start time, and then every presentation gets exactly one judge. Organisers use it from the Schedule tab of the judging admin (preview, review, save). Judges and hackers only see its output, as an itinerary.

This page is the deep dive. For the surrounding judging lifecycle see [the judging overview](./README.md); for the features that react to the schedule while it runs (advice, suggested timing, live re-balance) see [adaptive.md](./adaptive.md).

## Two stages

1. **Placement.** `AamoghCPSolver` puts each presentation in one room at one slot.
2. **Judges.** `AssignJudges` gives each placed presentation one judge.

Both stages are pure functions in `sites/backend/internal/judging/schedule/`. They read no database and no clock, and they are deterministic: the same inputs give the same answer. That property is what makes the preview/save handshake below work.

A presentation (a "task") is one project presenting for one top-level challenge. A project entered in three scheduled challenges has three presentations, and the scheduler keeps them apart in time with breaks between them.

## What goes into the solver

`inputs.go` (`SelectPlan`, `Plan.Inputs`) builds the problem.

- **Rooms** count only if they are not archived, sit in a building (walking time depends on it), and serve a top-level challenge whose mode is `scheduled`. Rooms and tables are the same thing here; a table is a room whose kind says so.
- **Tasks** are the `judging_entry_challenge` rows of those scheduled challenges, one per project and challenge. A task is flagged `sponsor` when its challenge is not a general one.
- Rooms and tasks are sorted by id, so input order never changes the answer.

## The slot model

`slots.go` cuts the judging window into equal slots. One slot is `setupMinutes + judgingMinutes + teardownMinutes`, and every appointment starts on a slot boundary.

| Field | Meaning | Limit and default |
| --- | --- | --- |
| `setupMinutes` | Room is being set up, project arrives | 0 to 120, default 2 |
| `judgingMinutes` | Judges grade | 1 to 240, default 6 |
| `teardownMinutes` | Room is cleared | 0 to 120, default 2 |
| `sameBuildingBreakMinutes` | Rest between a project's presentations in one building | 0 to 720, default 10 |
| `crossBuildingBreakMinutes` | Rest when the project walks to another building | 0 to 720, default 20 |

The limits are the `buf.validate` rules on `JudgingScheduleServiceTiming` in `packages/contract/proto/query/v1/judging_schedule.proto`, and the defaults are in `sites/backend/internal/rpc/judgingschedule/inventory.go` (`requestTiming`). The window must start on a whole minute, end after it starts, hold at least one slot, hold at most `MaxSlots` (1440) slots, and the cross-building break cannot be shorter than the same-building one (`Timing.Problems`).

Each saved appointment stores three times (`AppointmentTimes`):

| Time | Value |
| --- | --- |
| `startsAt` | Slot start |
| `deadlineAt` | `startsAt` + setup + judging. Judging for the presentation ends here. |
| `endsAt` | `startsAt` + a whole slot. The room is free again. |

Breaks are counted in whole slots, rounded up (`breakSlots` in `slots.go`). Worked example with the setup 2, present 3, teardown 2 timing from the [simulations](./simulations.md) and the default breaks:

- Slot length is 2 + 3 + 2 = 7 minutes.
- An 11:00 to 14:00 window is 180 minutes, so `floor(180 / 7)` = 25 slots. The last 5 minutes are unused.
- The 10 minute same-building break is `ceil(10 / 7)` = 2 empty slots. The 20 minute cross-building break is `ceil(20 / 7)` = 3 empty slots.

## The rules

`rules.go` (`ValidateSchedule`) is written apart from the solver on purpose. Every schedule the solver returns is re-checked against it, and a failure returns an error ("builds a schedule that breaks its own rules") instead of saving two projects into one room. The hard rules:

- Every task is placed exactly once.
- A room only hosts presentations of the challenge it serves.
- A room hosts one presentation per slot, and every slot is inside the window.
- A project's presentations are separated by at least the same-building break, or the cross-building break when the rooms are in different buildings.

If no schedule fits with the full cross-building break, the solver tries again using only the same-building break everywhere. A schedule that actually uses that allowance comes back with `relaxed: true` and a `reducedBreaks` list (project, from room, to room, empty slots left). The organiser must tick a confirmation box to save it, and the save stores `reduced_breaks_acknowledged_at`.

### The five goals

`ScoreSchedule` gives a five-number score. Lower is better and numbers are compared left to right, so an earlier goal always beats a later one.

| Position | Goal | Meaning |
| --- | --- | --- |
| 0 | `sponsorFinish` | Slot where the last sponsor presentation ends |
| 1 | `sponsorIdle` | Empty slots inside sponsor rooms' busy spans, summed |
| 2 | `finish` | Slot where the last presentation of all ends |
| 3 | `buildingChanges` | Times a project changes building between presentations |
| 4 | `breaks` | Minus the empty slots between a project's presentations, so more breathing room wins ties |

Sponsor challenges finish first because their judges are other people with their own schedule, and general judging fills in around them.

## The solver: `AamoghCPSolver`

`solver.go` (with `solver_board.go`, `solver_improve.go`, `solver_polish.go` and `solver_repair.go`) is the solver the app uses. It is hand-built for this one problem, aimed at the same rules and goals as the CP-SAT model (see below) but searching differently. It works in these steps:

1. **Capacity check.** `CapacityProblems` (in `solve.go`) rejects obvious impossibilities: a challenge with more presentations than `rooms x slots`, or a project whose presentations plus breaks need more slots than the window has.
2. **Lower bounds.** Each goal gets a bound from counting alone (room capacity per challenge, each project's chain of presentations, fewest buildings a project can stay in). A goal that reaches its bound is proven optimal and the search stops working on it. The result carries `stats.proven`, and the preview shows which of the first four goals no schedule can beat.
3. **Symmetry.** Rooms of the same challenge in the same building are interchangeable, so the search places "this class at this slot", not "this room at this slot".
4. **Sweep.** Fills the grid slot by slot, sponsor presentations first, each free room taking the most constrained project.
5. **Repair.** Large-neighbourhood search aimed at one goal at a time in priority order. It frees the presentations holding a goal back and re-places them with a small exact search.
6. **Polish.** Cheap trade-and-move climbing for building changes and breaks, then exact re-seating one challenge at a time.
7. **Complete.** If the repair cannot finish a schedule, a min-conflicts search looks for any complete one, then the repair improves it.

Budgets count work, never time, and the only randomness is a generator seeded from the inputs, so a slow server gives the same answer as a fast one. After the search, the result is validated, and its own score is checked against `ScoreSchedule`.

`solve.go` holds `CapacityProblems` and the plan types. `solvePlan`, an older deterministic heuristic (greedy build, augmenting-path repair, hill climbing) that no handler called, was not ported to Go; the app only ever used `CapacityProblems` from that file.

## CP-SAT: bridge and runner

CP-SAT is Google OR-Tools' constraint solver, driven by a Python script at `sites/cpsat/cpsat.py` (with `example-problem.json` and `test_cpsat.py`). It is the backup for `AamoghCPSolver`: the planner runs it by itself when the built-in solver does not work (below), and it is an optional second opinion. Save does not call it, and neither does live re-balance.

| Piece | File | Job |
| --- | --- | --- |
| Bridge | `cpsat.go` | Builds the problem file (`CPSATProblem`, `CPSATAssignmentProblem`) and reads the answer (`ReadCPSATSolution`, `ReadCPSATAssignments`). Nothing from the script is trusted: it must carry the current fingerprint and pass `ValidateSchedule`; its judges pass `ValidateJudgeAssignment`. |
| Runner | `cpsat_runner.go` | Runs the script one of two ways. With `JUDGING_CPSAT_URL` set it posts the problem to the CP-SAT service ([deploy it](#deploy-the-cp-sat-service)); production does this. Otherwise it spawns the script on this server when `JUDGING_CPSAT_PYTHON` is set (and `JUDGING_CPSAT_SCRIPT` or the in-repo script is found). The URL wins when both are set. Time limit per attempt is 5 to 60 seconds, default 20 (`CPSATSecondsMin`, `CPSATSecondsMax`, `CPSATSecondsDefault`). With neither variable, `Runner.Available()` is false. |

### The automatic backup

One click on Preview runs two requests. `Preview` is a read (`NO_SIDE_EFFECTS`), so it runs `AamoghCPSolver` and nothing else: a read can be sent by anyone with a read-only role, and a CP-SAT run holds a process for up to two minutes. The built-in solver "does not work" when it returns an error (only when a check of its own answer fails) or when it returns no schedule and no proof that none fits. A schedule stands, and so does a proof: a capacity or overload diagnostic means no schedule fits, so no backup is offered for it. Only a presentation left unplaced, where the search gave up, counts as a miss.

On a miss, `Preview` answers `ok: false` with `backupPossible: true` when `Runner.Available()`. The planner (`build` in `SchedulePlanner.tsx`, in the click handler, not an effect) then calls the `SolveCpsat` write once with the default time limit and the judge roster, and shows "Built with the backup solver" for what comes back. A bug tester gets the miss and no second request, and the server would refuse it: `ACCESS_ADMIN` lets a read-only role call only `NO_SIDE_EFFECTS` methods, and `SolveCpsat` is not one. If `AamoghCPSolver` threw, the miss carries one line saying so, and the error is logged.

`SolveCpsat` starts from `AamoghCPSolver`'s schedule when it has one. After a miss it has none, so the run is a cold start. The answer is read like an upload (`ReadCPSATSolution`) and carries `solver: "cp-sat"`, `advice` and the printed `solution`.

- A CP-SAT schedule is not deterministic, so `Save` cannot solve it again. The browser saves the `solution` text with `SaveCpsat`, which checks it again against the edition as it stands.
- If CP-SAT runs and finds nothing either, the "No schedule fits this timing" list ends with one more sentence from it ("The backup solver, CP-SAT, found no schedule either...": a proof, a timeout or a failed run). If the server cannot run CP-SAT, `backupPossible` is false and the list is the built-in solver's alone.
- If `AamoghCPSolver` threw and the server cannot run CP-SAT, the preview is refused with one `failed_precondition` message.

Each run is limited, whoever asks. `runBackup` allows one run per edition at a time on a server, and a second gets `resource_exhausted`, "A backup run is already going for this event". `SolveCpsat` also holds each person to a burst of 5 runs and then one every 30 seconds (`backupLimit`, spent through the shared limiter, so it holds across instances when Redis is set). On the service, `server.py` refuses a second solve with 429 and kills the script when the caller hangs up (see [Deploy the CP-SAT service](#deploy-the-cp-sat-service)). `AssignJudges` also runs CP-SAT. It takes the same one-run-per-edition slot, but with a run already going it uses the in-app assigner instead of refusing, and the per-person limit does not cover it.

`Save` and `SuggestTiming` never use CP-SAT.

### On the Schedule tab

`CpsatPanel.tsx` stays below the preview for a longer search or an offline run, and the normal case never needs it:

- `CpsatProblem` downloads `problem.json` (with the in-app schedule as a hint when one was found), the organiser runs `CPSATCommand` on a laptop, and uploads the result with `PreviewCpsat` and `SaveCpsat`. Where the server has neither Python and OR-Tools nor the CP-SAT service, this is the only way CP-SAT can help.
- `SolveCpsat` runs the script (here or on the service) when it is available, with a time limit the organiser picks (up to 60 seconds), then the result is previewed and saved exactly like an upload. It is the same call the planner makes by itself after a miss.
- `AssignJudges` (the "Assign judges" button, below) uses CP-SAT for the judge stage when the server can run it, and otherwise the in-app assigner.

`SaveCpsat` goes through the same `writeSchedule` transaction as `Save` and records `solver: "cp-sat"` in the audit entry.

## Deploy the CP-SAT service

The Go backend image (`sites/backend/Dockerfile`) is distroless and holds no Python, so the backend cannot run `cpsat.py` in production. There the backup runs as its own private Cloud Run service, `sites/cpsat/server.py`, built by the `Dockerfile` beside it. It is the same `cpsat.py` the laptop route runs, not a copy. `NewRunner` in `cpsat_runner.go` posts the problem to it when `JUDGING_CPSAT_URL` is set and reads the answer like a local run.

| Piece | Detail |
| --- | --- |
| Request | `POST /solve?seconds=20`, the problem JSON as the body. `seconds` is held to 5 to 60 and the body to 8 MiB, whatever the backend sends. |
| Answer | `200 {"exitCode", "stdout", "stderr"}`: the script's exit code (0 solved, 2 none exists, 3 out of time, 1 bad input), the solution it printed, and the end of its log. `429` when another solve is running on the instance, `504` when the script ran past its time. `GET /healthz` answers 200. |
| Sign-in | Cloud Run checks the caller, not the code. The backend sends a Google identity token for the service's address, fetched from the metadata server (no new dependency). Only the backend's runtime service account may call it. |
| Waiting | The backend waits as long as a local run may last (the time limit times its attempts, plus 60) and 30 seconds more for a cold start. The service stops the script at its worst case, three time limits plus 60 seconds, or as soon as the caller hangs up (a closed tab, the backend giving up). |
| One at a time | A solve uses every CPU the service has. `server.py` holds a one-slot semaphore, so a second solve on the same instance gets 429 whatever `--concurrency` says. `--concurrency 1` stays in the deploy command: Cloud Run then sends the second request to another instance (up to `--max-instances`) and this is the backstop. |
| Image | The `Dockerfile` pins the `python:3.12-slim` base by digest, so a rebuild cannot pick up a changed image. To move it, run `docker buildx imagetools inspect python:3.12-slim` and paste the new `Digest`. `ortools` is pinned by version; its dependencies are not pinned by hash. |
| Local | `PORT=8080 python -I sites/cpsat/server.py`, then `JUDGING_CPSAT_URL=http://127.0.0.1:8080`. A local address gets no token. |

The commands the owner runs, from the repo root. The project, region and runtime service account come from the `deploy-backend` job in `.github/workflows/ci.yml` (`dsgt-website`, `us-east4`, `query-backend@dsgt-website.iam.gserviceaccount.com`).

```bash
# 1. Build and deploy a private service. The first run offers to create the
#    cloud-run-source-deploy Artifact Registry repository: answer yes.
gcloud run deploy cpsat \
  --project dsgt-website --region us-east4 \
  --source sites/cpsat \
  --no-allow-unauthenticated \
  --cpu 4 --memory 2Gi --concurrency 1 \
  --min-instances 0 --max-instances 3 --timeout 300

# 2. Let the Go backend call it, and nobody else. Check first that
#    this is the backend's runtime account (the service is named `query-backend`).
gcloud run services describe query-backend --project dsgt-website --region us-east4 \
  --format 'value(spec.template.spec.serviceAccountName)'
gcloud run services add-iam-policy-binding cpsat \
  --project dsgt-website --region us-east4 \
  --member serviceAccount:query-backend@dsgt-website.iam.gserviceaccount.com \
  --role roles/run.invoker

# 3. Read the service's address.
URL=$(gcloud run services describe cpsat --project dsgt-website --region us-east4 \
  --format 'value(status.url)')
echo "$URL"

# 4. Smoke check the service itself: the first two succeed, the third is refused.
TOKEN=$(gcloud auth print-identity-token)
curl -s -H "Authorization: Bearer $TOKEN" "$URL/healthz"
curl -s -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  --data-binary @sites/cpsat/example-problem.json \
  "$URL/solve?seconds=10" | head -c 300
curl -s -o /dev/null -w '%{http_code}\n' "$URL/healthz"
```

Expect `{"status": "ok"}`, then `{"exitCode": 0, "stdout": "{\n  \"format\": \"query-judging-schedule-solution\"...`, then `403`. Step 4 uses the owner's own login, so that account needs `roles/run.invoker` as well unless it is a project Owner.

Then point the backend at it: add `JUDGING_CPSAT_URL=$URL` (no path) to the `env_vars` list of the `Deploy the service` step of the `deploy-backend` job in `.github/workflows/ci.yml`, and deploy as usual (see [deployment](../operations/deployment.md)). That step sets the whole configuration of the service, so a variable set by hand is dropped by the next deploy. The URL is left out of the repo on purpose: one that points nowhere would make every fallback wait out its timeout. To check from the app, open the Schedule tab of the judging console: with the variable set, the CP-SAT panel offers "Solve with CP-SAT" (`CpsatAvailability` is true), and pressing it runs through the service.

Redeploy with the same step 1 whenever `cpsat.py` or its problem format changes. The `ortools` version is pinned in the `Dockerfile`; `test_cpsat.py` and `test_server.py` run against it with `python -I -m unittest` from the script folder (`test_cpsat.py` takes a quarter of an hour). Nothing in CI builds or tests the service.

## Assigning judges

`judges.go` (`AssignJudges`). A presentation's judge must be allowed to grade that challenge, and the judge types behave differently.

| Kind | Where they grade | Challenges |
| --- | --- | --- |
| `member` (table judge) | Any room, moving between them | Whatever the judge desk lets them see |
| `guest` | Only the room they scanned into (latest session), pinned | Only that room's challenge |

`MayGrade` enforces this. A guest with no room grades nowhere. The roster only lists guests whose session is live (not revoked, not expired) and whom an organiser has let in.

The "Assign judges" button respects presence once judging is under way. Until the earliest open presentation is within 10 minutes of starting, every judge on the roster may be assigned. After that, absent members are dropped and only receivers (guests, and members with an open presence row or seen within `QuietAfter` who are not absent) keep their challenges, so the others hold what they have and gain nothing. See [adaptive](./adaptive.md#who-can-receive-work). A member on a sponsor presentation is allowed but is penalised, so sponsor judges get sponsor presentations when they exist.

Hard rules for a judge: one place per slot; enough free slots to walk between rooms (the same-building or cross-building break, none inside one room); and **at most `MaxConsecutive` slots in a row** before at least one free slot. `MaxConsecutive` is 4. Each judge input may carry its own `MaxConsecutive`, but the roster the handler builds (`RosterOf` in `plan.go`) does not set it, so every judge uses 4.

The search is greedy plus local search, deterministic (ties break on a hash of ids):

1. **Greedy** from three orders: most-constrained presentation first; through the day in order with judges preferring to stay in their room; through the day in order without that preference. Each presentation goes to the judge that leaves the score best. The best of the three is kept.
2. **Local search** on that result: move a presentation to another judge, swap two judges' presentations, or displace a blocking presentation to another judge, up to four moves deep. Bounded at 50,000 evaluations, 100,000 displacements and 12 passes, so it stops however large the event.

The score is a vector compared left to right, lower is better:

1. Presentations with no judge.
2. Sponsor presentations graded by a table judge.
3. Presentations of the busiest judge.
4. Spread of load inside each pool of interchangeable judges.
5. Times a judge returns to a room they already graded in.
6. Negative count of day parts (quarters of the day, `dayParts` = 4) a judge grades in.

The reason for even load and spread: bias calibration in [scoring-and-results.md](./scoring-and-results.md) assumes every judge sees a random sample of projects. For scheduled challenges this assigner, not a hashed sample, decides who grades what, so even load and spread are what stand in for that assumption.

### Seat capacity

Because a member judge grades 4 slots in every 5, one judge keeps `4 / 5` of a seat filled over the day. The number of tables that can be staffed at once is

`seats = floor( sum over member judges of  max / (max + 1) )`

With the default of 4, that is `floor(members x 0.8)`. Worked example: **60 member judges give `60 x 4/5` = 48 seats.** Sixty tables running together would need 60 seats, so 12 presentations at a time would have no judge. A room with a guest judge staffs itself and does not use a member seat.

## Trimming tables to what judges can staff

`RoomsJudgesCanStaff(in, judges, keepFirst, extraDrop)` decides which rooms to schedule in.

The judges it counts are the edition's roster: its `judging_judge` rows (`readRoster` in `sites/backend/internal/rpc/judgingschedule/inventory.go`). A member row is created only when someone first opens the desk (`sites/backend/internal/judging/principal.go`). Approved judges who have not opened the desk therefore do not count as seats, and any active staff admin who has opened the edition's desk does. Previewing before judges have visited means no trimming.

With no member judges, every room stays. Otherwise:

1. `unstaffed` = rooms without a guest judge. `excess = unstaffed - seats + extraDrop`. If `excess <= 0`, every room stays.
2. Only general (non-sponsor) rooms are dropped; sponsor rooms never are.
3. For each general challenge, rooms are ordered by `keepFirst` (the handler orders by name with `numericCompare`, so "Table 1" stays and the highest-numbered tables go). From the end, rooms are dropped while `excess > 0`, but never below `ceil(presentations / slots)` rooms, so the challenge can still fit.

Continuing the example with the 63 general tables from the [simulations](./simulations.md) and 60 member judges, and no sponsor rooms or guests: `excess = 63 - 48 = 15`, so the 15 highest-numbered tables are left out and 48 are scheduled. With 25 slots, the challenge needs at least `ceil(300 / 25)` = 12 tables, so the floor does not bite. Sponsor rooms without a guest judge count in `unstaffed` too, so each one raises `excess` by one, and the extra tables are still taken from the general challenge. The full-event test in the repo (63 general tables plus 8 sponsor rooms, 60 judges) therefore starts at `excess = 71 - 48 = 23`.

Filling every seat exactly can still leave a few presentations without a judge, because judges also need rests and walking time. So `solve` in `sites/backend/internal/rpc/judgingschedule/inventory.go` loops:

```mermaid
flowchart TD
  A["solve with judges"] --> B["extra = 0"]
  B --> C["RoomsJudgesCanStaff with extraDrop = extra"]
  C --> D["AamoghCPSolver on the trimmed rooms"]
  D --> E{"Solved?"}
  E -- "no, every room tried" --> F["Return failure"]
  E -- "no, trimmed" --> G["Stop looping"]
  G --> G2{"A plan from an earlier pass?"}
  G2 -- "yes" --> G3["Use best so far"]
  G2 -- "no" --> G4["Solve again with every room"]
  E -- "yes" --> H["AssignJudges, count presentations without a judge"]
  H --> I{"Zero unjudged?"}
  I -- "yes" --> J["Use this plan"]
  I -- "no" --> K{"extra reached 3 or no more rooms dropped?"}
  K -- "yes" --> L["Use the plan with fewest unjudged"]
  K -- "no" --> M["extra = extra + 1"]
  M --> C
```

`maxExtraDropped` is 3. Each pass keeps the plan with the fewest unjudged presentations and stops at the first with none. When no judges are on the roster yet, the loop does not run and every room is scheduled. The preview reports `roomsLeftOut`, and the [adaptive](./adaptive.md) advice offers to archive the left-out tables.

## Preview and save

`Preview` and `Save` are separate calls, but save re-solves instead of trusting the browser. The diagram is the built-in solver's path. When it finds no schedule, the planner may go on to build with CP-SAT through `SolveCpsat` ([the automatic backup](#the-automatic-backup)); that schedule cannot be solved again, so it is saved with `SaveCpsat` from the `solution` that call returned.

```mermaid
flowchart TD
  A["Organiser presses Preview"] --> B["Preview: read inventory and judge roster"]
  B --> C["solve: trim tables, run AamoghCPSolver"]
  C --> D{"Schedule found?"}
  D -- "no" --> E["Diagnostics in plain words, advice, no key"]
  D -- "yes" --> F["candidateKey = sha256 of fingerprint, relaxed flag, placements"]
  F --> G["Browser shows timetable, advice and the key"]
  G --> H["Organiser presses Save with the key"]
  H --> I["Save: read inventory again, run solve again"]
  I --> J{"Key equals the previewed key?"}
  J -- "no" --> K["already_exists: preview again"]
  J -- "yes" --> L{"Shorter breaks used and not acknowledged?"}
  L -- "yes" --> M["failed_precondition: confirm shorter breaks"]
  L -- "no" --> N["writeSchedule transaction: config lock, fingerprint check, insert schedule and appointments"]
  N --> O["AssignJudges result stored on appointments, audit judging.schedule.save"]
```

Two hashes are involved (`inputs.go`):

- `Plan.Fingerprint` hashes the timing, the rooms (id, challenge, building) and the tasks (project, challenge, sponsor flag). It does not include judges.
- `CandidateKey` hashes the fingerprint, the `relaxed` flag and every placement. The placements do depend on the judges, because the judge roster decides which tables are trimmed. A judge joining or leaving that changes the trim therefore changes the key.

Rules around the handshake:

- Both calls refuse a window that has already started (`assertWindowAhead`), and refuse if a schedule is already saved.
- The preview is a read and is not cached; each press of Preview runs the solver.
- `Save` solves before opening its transaction, so no lock is held while it computes. If the new key differs from the one the browser holds, it returns `already_exists` ("Projects, rooms, tables, judges or timing changed since this preview..."). The UI in `SchedulePlanner.tsx` reloads the board on a conflict, and ties the reduced-breaks confirmation to one candidate key, so a new preview needs a new yes.
- `writeSchedule` takes the edition's config row lock, re-reads the inventory and recomputes the fingerprint inside the lock. If projects, rooms or tables moved meanwhile it returns `already_exists`.
- Appointments are inserted in one statement (`ScheduleAppointmentsInsert` in `sites/backend/db/queries/judging_schedule.sql`, from arrays). Each gets the judge `AssignJudges` chose, if that judge still exists.
- The audit action is `judging.schedule.save` (severity `warn`).

After save, judges that join later are picked up by "Assign judges" or by [live re-balance](./adaptive.md). Re-balance gives work only to receivers (a joined member counts as long as their heartbeat is fresh; see [Who can receive work](./adaptive.md#who-can-receive-work)). "Assign judges" ignores presence and uses the full roster.

## Methods

All on `JudgingScheduleService` (`packages/contract/proto/query/v1/judging_schedule.proto`, handlers in `sites/backend/internal/rpc/judgingschedule/`), all `ACCESS_ADMIN`; the ones marked `NO_SIDE_EFFECTS` are the reads a bug tester may call.

| Method | Purpose |
| --- | --- |
| `Preview` | Solve for a timing without saving, with `AamoghCPSolver` only. Returns appointments, summary, `solver: "ts"`, `advice`, `candidateKey` and `proven` flags. On a miss it returns `ok: false`, the reasons, and `backupPossible` (true when it may have been the solver's own miss and the server can run CP-SAT). |
| `SuggestTiming` | A starting window (see [adaptive.md](./adaptive.md)) |
| `Save` | Re-solve with `AamoghCPSolver`, compare key, write. A CP-SAT preview is saved with `SaveCpsat` instead. |
| `Drop` | Delete the saved schedule, until the first result is in |
| `SolveCpsat` | Run CP-SAT here or on the service. A write, so bug testers cannot start it. The planner calls it after a `backupPossible` miss, and the CP-SAT panel for a longer search. One run per edition at a time, and a per-person rate limit. Returns the schedule with `solver: "cp-sat"`, `advice` and `solution`. |
| `CpsatProblem`, `PreviewCpsat`, `SaveCpsat` (upload, and the save of a CP-SAT preview), `CpsatAvailability` | CP-SAT by hand: a longer search, or an offline run |
| `Get` | The live board; also triggers re-balance |
| `MoveChoices`, `Move` | Move one appointment to another slot or room |
| `JudgeChoices`, `SetAssignedJudge` | Set a judge by hand |
| `AssignJudges` | Give not-yet-started presentations a judge again; CP-SAT when available |
| `SetAutoRebalance` | Switch for live re-balance |
| `AssignChoices`, `Assign` | Book a presentation that has no appointment (a late import) |

## Where the code and tests live

| Piece | Path |
| --- | --- |
| Slots | `sites/backend/internal/judging/schedule/slots.go` |
| Inputs, fingerprint, candidate key | `.../schedule/inputs.go` |
| Rules and score | `.../schedule/rules.go` |
| Solver | `.../schedule/solver.go` (with `solver_board.go`, `solver_improve.go`, `solver_polish.go`, `solver_repair.go`), `.../schedule/solve.go` |
| CP-SAT | `.../schedule/cpsat.go`, `.../schedule/cpsat_runner.go`, `sites/cpsat/cpsat.py` |
| Judges | `.../schedule/judges.go`, `.../schedule/plan.go` |
| Board, moves | `.../schedule/board.go`, `.../schedule/moves.go`, `.../schedule/progress.go` |
| Handlers | `sites/backend/internal/rpc/judgingschedule/` |
| UI | `sites/mainweb/components/admin/judging/schedule/SchedulePlanner.tsx`, `PlanAdvice.tsx`, `JudgesPanel.tsx`, `CpsatPanel.tsx` |

The Go tests sit beside the code in `_test.go` files, and `golden_test.go` and `plan_golden_test.go` replay recorded runs from `testdata/`. Handler-level tests are in `sites/backend/internal/rpc/judgingschedule/`, including `fullevent_test.go`, the full-event case "63 tables, 4 sponsors, 60 table judges" (420 presentations: 300 general plus 120 sponsor), which previews, saves the same schedule, and expects every one of the 420 appointments to have a judge. The Python script has `test_cpsat.py`, and the service `test_server.py`.
