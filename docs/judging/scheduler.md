# Room-judging scheduler

The scheduler turns projects, rooms and a time window into a timetable. Every presentation gets a room and a start time, then exactly one judge. Organisers preview, review and save it on the Schedule tab. Judges and hackers see it as an itinerary.

See also the [judging overview](./README.md) and [adaptive features](./adaptive.md) (advice, suggested timing, live re-balance).

## Two stages

1. **Placement.** `AamoghCPSolver` puts each presentation in one room at one slot.
2. **Judges.** `AssignJudges` gives each placed presentation one judge.

Both are pure functions in `apps/api/internal/judging/schedule/`: the same inputs give the same answer. Preview and save depend on this.

A presentation is one project presenting for one top-level challenge. A project in three scheduled challenges has three, kept apart by breaks.

## What goes into the solver

- **Rooms** that are not archived, sit in a building (walking time needs it) and serve a top-level challenge with mode `scheduled`. A table is a room of kind `table`.
- **Presentations**: the `judging_entry_challenge` rows of those challenges. One is `sponsor` when its challenge is not a general one.

Input order does not matter.

## The slot model

The window is cut into equal slots of `setupMinutes + judgingMinutes + teardownMinutes`. Every appointment starts on a slot boundary.

| Field | Meaning | Limit and default |
| --- | --- | --- |
| `setupMinutes` | Project arrives and sets up | 0 to 120, default 2 |
| `judgingMinutes` | Judges grade | 1 to 240, default 6 |
| `teardownMinutes` | Room clears | 0 to 120, default 2 |
| `sameBuildingBreakMinutes` | A project's rest between presentations in one building | 0 to 720, default 10 |
| `crossBuildingBreakMinutes` | Rest when it walks to another building | 0 to 720, default 20 |

The window must start and end on a whole minute, end after it starts and hold 1 to 1440 slots (`MaxSlots`). The cross-building break cannot be shorter than the same-building one.

Each appointment stores:

| Time | Value |
| --- | --- |
| `startsAt` | Slot start |
| `deadlineAt` | `startsAt` + setup + judging. Judging ends here |
| `endsAt` | `startsAt` + a whole slot. The room is free |

Breaks are whole slots, rounded up. With setup 2, present 3, teardown 2 and the default breaks:

- A slot is 2 + 3 + 2 = 7 minutes.
- An 11:00 to 14:00 window is 180 minutes, so `floor(180 / 7)` = 25 slots. The last 5 minutes are unused.
- The same-building break is `ceil(10 / 7)` = 2 empty slots. The cross-building break is `ceil(20 / 7)` = 3.

## The rules

`ValidateSchedule` (`rules.go`) is written apart from the solver and re-checks every result, so a solver bug cannot save two projects into one room.

- Every presentation is placed exactly once.
- A room hosts only its own challenge.
- A room hosts one presentation per slot, inside the window.
- A project's presentations are at least the same-building break apart, or the cross-building break when the buildings differ.

If nothing fits with the full cross-building break, the solver retries with the same-building break everywhere. A schedule that uses this returns `relaxed: true` and a `reducedBreaks` list. The organiser must tick a confirmation to save it, stored as `reduced_breaks_acknowledged_at`.

### The five goals

`ScoreSchedule` gives five numbers. Lower is better, compared left to right, so an earlier goal always beats a later one.

| Position | Goal | Meaning |
| --- | --- | --- |
| 0 | `sponsorFinish` | Slot where the last sponsor presentation ends |
| 1 | `sponsorIdle` | Empty slots inside sponsor rooms' busy spans, summed |
| 2 | `finish` | Slot where the last presentation ends |
| 3 | `buildingChanges` | Times a project changes building |
| 4 | `breaks` | Minus the empty slots between a project's presentations, so more rest wins ties |

Sponsor challenges finish first because their judges are other people with their own schedule.

## The solver: `AamoghCPSolver`

The app's solver (`solver.go` and `solver_*.go`):

1. **Capacity check.** Rejects a challenge with more presentations than `rooms x slots`, or a project whose presentations plus breaks exceed the window.
2. **Lower bounds.** Counts the best possible value of each goal. A goal that reaches it is proven, and the preview says which of the first four no schedule can beat.
3. **Symmetry.** Rooms of one challenge in one building are interchangeable, so it places "this group at this slot".
4. **Sweep.** Fills slot by slot, sponsors first, each free room taking the most constrained project.
5. **Repair.** Large-neighbourhood search on one goal at a time, in priority order.
6. **Polish.** Trades and moves for building changes and breaks, then re-seats one challenge at a time.
7. **Complete.** If repair cannot finish, a min-conflicts search looks for any complete schedule, then repair improves it.

Budgets count work, not time, and the randomness is seeded from the inputs, so a slow server gives the same answer as a fast one.

`solve.go` holds the capacity check and the plan types. The older `solvePlan` heuristic was not ported to Go.

## CP-SAT: bridge and runner

`apps/cpsat/cpsat.py` solves the same problem with Google OR-Tools CP-SAT. It is the backup for `AamoghCPSolver` and an optional second opinion. `Save` and live re-balance never call it.

| Piece | File | Job |
| --- | --- | --- |
| Bridge | `cpsat.go` | Builds the problem file and reads the answer. An answer must carry the current fingerprint and pass `ValidateSchedule`, and its judges `ValidateJudgeAssignment` |
| Runner | `cpsat_runner.go` | With `JUDGING_CPSAT_URL` set, posts the problem to the [CP-SAT service](#deploy-the-cp-sat-service). Otherwise runs the script locally if `JUDGING_CPSAT_PYTHON` is set and the script is found. The URL wins. Each attempt is limited to 5 to 60 seconds, default 20 |

**Production sets neither variable today**, so it has no CP-SAT until the service is deployed.

### The automatic backup

1. **Preview** runs `AamoghCPSolver` only. It is a read, and a read-only role can send reads, while a CP-SAT run holds a process for up to two minutes.
2. A miss means the solver failed its own check, or returned no schedule and no proof that none fits. A capacity or overload diagnostic is proof, and gets no backup.
3. On a miss with CP-SAT available, `Preview` returns `ok: false` with `backupPossible: true`. The planner then calls `SolveCpsat` once, with the default time limit, and shows "Built with the backup solver". Bug testers get the miss only.

If CP-SAT also finds nothing, the "No schedule fits this timing" list ends with a sentence saying whether it proved it, timed out or failed. If the server cannot run CP-SAT, the list is the built-in solver's alone. If the built-in solver threw and CP-SAT cannot run, the preview is refused with `failed_precondition`.

A CP-SAT schedule is not deterministic, so `Save` cannot solve it again. The browser saves the returned `solution` with `SaveCpsat`, which checks it again.

Run limits:

- One backup run per edition per server. A second gets `resource_exhausted`, "A backup run is already going for this event".
- `SolveCpsat` allows each person 5 runs in a burst, then one every 30 seconds (across instances when Redis is set).
- `AssignJudges` also uses CP-SAT. When a run is already going it uses the in-app assigner, and the per-person limit does not apply.

### On the Schedule tab

The CP-SAT panel (`CpsatPanel.tsx`) sits below the preview, for a longer search or an offline run:

- Download `problem.json`, run the shown command on a laptop, upload the result and save it. This is the only way to use CP-SAT when the server has neither Python nor the service.
- "Solve with CP-SAT" runs it on the server or service, with a time limit up to 60 seconds.
- "Assign judges" uses CP-SAT when available, otherwise the in-app assigner.

## Deploy the CP-SAT service

The backend image is distroless and has no Python, so the backup runs as a separate private Cloud Run service: `apps/cpsat/server.py`, built by the `Dockerfile` beside it. It runs the same `cpsat.py`.

| Piece | Detail |
| --- | --- |
| Request | `POST /solve?seconds=20` with the problem JSON. `seconds` is held to 5 to 60, the body to 8 MiB |
| Answer | `200 {"exitCode", "stdout", "stderr"}` (exit 0 solved, 2 none exists, 3 out of time, 1 bad input). `413` body too large, `429` another solve running on the instance, `504` script past its time. `GET /healthz` answers 200 |
| Sign-in | Cloud Run checks the caller. The backend sends a Google identity token. Only the backend's runtime service account may call |
| Waiting | The service stops the script after three time limits plus 60 seconds, or when the caller hangs up. The backend waits the time limit times its attempts, plus 60 seconds, plus 30 for a cold start |
| One at a time | A solve uses every CPU, so one instance runs one solve. Keep `--concurrency 1`, so Cloud Run sends a second request to another instance |
| Image | `python:3.12-slim` pinned by digest. To move it, run `docker buildx imagetools inspect python:3.12-slim` and paste the new `Digest`. `ortools` is pinned by version |
| Local | `PORT=8080 python -I apps/cpsat/server.py`, then `JUDGING_CPSAT_URL=http://127.0.0.1:8080`. A local address gets no token |

The owner runs these from the repo root:

```bash
# 1. Build and deploy a private service. The first run offers to create the
#    cloud-run-source-deploy Artifact Registry repository: answer yes.
gcloud run deploy cpsat \
  --project dsgt-website --region us-east4 \
  --source apps/cpsat \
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
  --data-binary @apps/cpsat/example-problem.json \
  "$URL/solve?seconds=10" | head -c 300
curl -s -o /dev/null -w '%{http_code}\n' "$URL/healthz"
```

Expect `{"status": "ok"}`, then `{"exitCode": 0, "stdout": "{\n  \"format\": \"query-judging-schedule-solution\"...`, then `403`. Step 4 uses your own login, so your account needs `roles/run.invoker` unless it is a project Owner.

Then point the backend at it:

1. Add `JUDGING_CPSAT_URL=$URL` (no path) to the `env_vars` list of the `Deploy the service` step of the `deploy-backend` job in `.github/workflows/ci.yml`. A variable set by hand is dropped by the next deploy.
2. Deploy as usual ([deployment](../operations/deployment.md)).
3. On the Schedule tab, check that the CP-SAT panel offers "Solve with CP-SAT", and press it.

The URL is not committed before the service exists: a wrong address makes every fallback wait out its timeout.

Redo step 1 whenever `cpsat.py` or its problem format changes. To test, run `python -I -m unittest` in `apps/cpsat` (`test_cpsat.py` takes about 15 minutes). CI does not build or test the service.

## Assigning judges

`AssignJudges` (`judges.go`) only gives a judge a presentation they may grade. A judge never gets a project whose team they are on, by the same rule the judge desk uses; the judge picker and `SetAssignedJudge` leave them out too.

| Kind | Where they grade | Challenges |
| --- | --- | --- |
| `member` (table judge) | Any room, moving between them | Whatever the judge desk lets them see |
| `guest` | Only the room they scanned into last | Only that room's challenge |

A guest with no room grades nowhere. Only guests with a live session who have been let in are on the roster.

The "Assign judges" button always leaves out [absent](./adaptive.md#who-counts-as-absent) members. Members who have never joined a room are included until the earliest open presentation is within 10 minutes of starting. After that, only [receivers](./adaptive.md#who-can-receive-work) are assigned, and anyone else loses the presentations they had not started.

Hard rules for a judge:

- One place per slot.
- Free slots to walk between rooms (the same-building or cross-building break, none inside one room).
- At most 4 slots in a row (`MaxConsecutive`), then at least one free slot.

A member on a sponsor presentation is allowed but penalised, so sponsor judges get sponsor presentations when they exist.

The search is deterministic:

1. **Greedy**, from three orders: most constrained first; through the day with judges preferring to stay in their room; through the day without that preference. The best result is kept.
2. **Local search**: move, swap, or displace presentations, up to four moves deep, bounded at 50,000 evaluations, 100,000 displacements and 12 passes.

Scores are compared left to right, lower is better:

1. Presentations with no judge.
2. Sponsor presentations graded by a table judge.
3. Presentations of the busiest judge.
4. Spread of load inside each pool of interchangeable judges.
5. Times a judge returns to a room they already graded in.
6. Negative count of quarters of the day a judge grades in.

Even load and spread matter because [calibration](./scoring-and-results.md#calibration) assumes each judge sees a random sample, and here the assigner, not a random draw, picks who grades what.

### Seat capacity

A member judge grades at most 4 slots in every 5, so one judge fills `4 / 5` of a seat over the day. The number of tables that can be staffed at once is

`seats = floor( sum over member judges of  max / (max + 1) )`

With the default of 4, that is `floor(members x 0.8)`. **60 member judges give `60 x 4/5` = 48 seats.** Sixty tables running together would need 60 seats, so 12 presentations at a time would have no judge. A room with a guest judge staffs itself.

## Trimming tables to what judges can staff

`RoomsJudgesCanStaff` decides which rooms get scheduled.

It counts the edition's `judging_judge` rows. A member row is created only when someone first opens the desk, so **approved judges who have not opened the desk do not count**, and a staff admin who has does. Previewing before judges visit trims nothing.

With no member judges, every room stays. Otherwise:

1. `unstaffed` = rooms without a guest judge. `excess = unstaffed - seats + extraDrop`. If `excess <= 0`, every room stays.
2. Only general (non-sponsor) rooms are dropped.
3. For each general challenge, rooms are ordered by name (numerically, so "Table 1" stays and the highest numbers go). Rooms are dropped from the end while `excess > 0`, never below `ceil(presentations / slots)` rooms.

Example: 63 general tables, 60 member judges, no sponsor rooms or guests, as in the [simulations](./simulations.md). `excess = 63 - 48 = 15`, so the 15 highest-numbered tables are left out and 48 are scheduled. With 25 slots the challenge needs at least `ceil(300 / 25)` = 12 tables, so the floor does not apply.

Sponsor rooms without a guest judge count in `unstaffed`, so each raises `excess` by one, taken from the general tables. The full-event test (63 general tables plus 8 sponsor rooms, 60 judges) starts at `excess = 71 - 48 = 23`.

Full seats can still leave presentations without a judge, because judges need rests and walking time. So the solve retries:

1. Trim with `extraDrop` = 0, solve and assign judges.
2. If every presentation has a judge, use that plan.
3. Otherwise add 1 to `extraDrop` and try again, up to 3 (`maxExtraDropped`) or until no more rooms drop.
4. Use the plan with the fewest unjudged presentations. If a trimmed solve fails, use the best earlier plan, or solve with every room.

The preview reports `roomsLeftOut`, and the [advice](./adaptive.md) offers to archive those tables.

## Preview and save

`Save` solves again instead of trusting the browser.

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

- The **fingerprint** hashes the timing, rooms (id, challenge, building) and presentations (project, challenge, sponsor flag). Judges are not in it.
- The **candidate key** hashes the fingerprint, `relaxed` flag and placements. A judge joining or leaving can change the trim, and so the key.
- Both calls refuse a window that has started, and refuse when a schedule is already saved.
- A changed key returns `already_exists` ("Projects, rooms, tables, judges or timing changed since this preview..."). A new preview needs a new reduced-breaks confirmation.
- The write locks the edition's config row and rechecks the fingerprint.

Judges who join after the save get presentations from "Assign judges" or from [live re-balance](./adaptive.md#who-can-receive-work). Re-balance gives work only to receivers. So does "Assign judges" once the earliest open presentation is within 10 minutes of starting.

## Methods

All on `JudgingScheduleService` (`apps/api/internal/rpc/judgingschedule/`), organisers only. Bug testers can call the reads.

| Method | Purpose |
| --- | --- |
| `Preview` | Solve without saving. Returns appointments, summary, `solver: "ts"`, `advice`, `candidateKey`, `proven`. On a miss: `ok: false`, reasons and `backupPossible` |
| `SuggestTiming` | A starting window ([adaptive](./adaptive.md)) |
| `Save` | Solve again, compare the key, write |
| `Drop` | Delete the saved schedule, until the first result is in |
| `SolveCpsat` | Run CP-SAT. Returns `solver: "cp-sat"`, `advice` and `solution` |
| `CpsatProblem`, `PreviewCpsat`, `SaveCpsat`, `CpsatAvailability` | CP-SAT by hand, and saving a CP-SAT preview |
| `Get` | The live board. Also triggers re-balance |
| `MoveChoices`, `Move` | Move an appointment to another slot or room |
| `JudgeChoices`, `SetAssignedJudge` | Set a judge by hand |
| `AssignJudges` | Re-assign judges to presentations not yet started |
| `SetAutoRebalance` | Switch live re-balance |
| `AssignChoices`, `Assign` | Book a presentation with no appointment, such as a late import |

## Where the code and tests live

| Piece | Path under `apps/api/internal/judging/schedule/` |
| --- | --- |
| Slots | `slots.go` |
| Inputs, fingerprint, candidate key | `inputs.go` |
| Rules and score | `rules.go` |
| Solver | `solver.go`, `solver_board.go`, `solver_improve.go`, `solver_polish.go`, `solver_repair.go`, `solve.go` |
| CP-SAT | `cpsat.go`, `cpsat_runner.go`, and `apps/cpsat/cpsat.py` |
| Judges | `judges.go`, `plan.go` |
| Board and moves | `board.go`, `moves.go`, `progress.go` |

Handlers are in `apps/api/internal/rpc/judgingschedule/`, and the UI in `apps/web/components/admin/judging/schedule/`. `golden_test.go` and `plan_golden_test.go` replay recorded runs from `testdata/`. `fullevent_test.go` schedules 420 presentations (63 tables, 4 sponsors, 60 judges) and expects every one to have a judge.
