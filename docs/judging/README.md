# Hackathon judging

Room-based project judging for one hackathon edition. Organisers bring in projects, sort them into prize challenges, set up rooms and a schedule, and open judging. Judges grade at a phone desk. Organisers then compute, review and publish results, and hackers read where they present and the feedback they got.

The code is five Connect services in the Go backend: `JudgingAdminService`, `JudgingScheduleService`, `JudgingDeskService`, `JudgingHackerService` and `JudgingResultsService`.

## Pages in this section

| Page | What it covers |
| --- | --- |
| [Setup](./setup.md) | State, Devpost import, challenges, rooms and tables, QR links, judges, rubric, launch checklist |
| [Judging day](./judging-day.md) | Judge desk, presence, appointment status, takeover, grading hold, leaving a room, announcements, hacker itinerary |
| [Scoring and results](./scoring-and-results.md) | Evaluations, scoring, calibration, private shortlist, placements, publishing, reopening a grade |
| [Scheduler](./scheduler.md) | Timetable and judge assignment |
| [Repo check](./repo-check.md) | Projects pushed to on GitHub after the deadline, and the organiser decisions |
| [Adaptive features](./adaptive.md) | Setup advice, suggested timing, archiving rooms, live re-balance |
| [Simulations](./simulations.md) | Load simulation results |

## Two judging styles

Each challenge has a `mode` (`judging_challenge.mode`). A child challenge uses its root's mode (`EffectiveMode` in `apps/api/internal/judging/scope.go`), and rooms serve a root challenge or group.

| Mode | How it is judged | What hackers see |
| --- | --- | --- |
| `scheduled` | Timed presentations. Each project gets an appointment (`judging_appointment`) in a room or table with a deadline. Once a schedule is saved, the judge must be seated in a room that serves the challenge | Room and time |
| `unscheduled` | In rooms, untimed, no appointments. A judge is offered a few open projects in their own shuffled order (the queue) | The challenge, no time |
| `remote` | Untimed, without the team present | Nothing |

The default for a new challenge is `scheduled`. `InitializeGroups` makes two starter groups: "General" (scheduled, every project belongs) and "MLH Challenges" (unscheduled, collects imported labels containing "MLH").

**Timed judging.** `CheckTiming` (`apps/api/internal/judging/timing.go`) checks that the judge is seated in a room for the challenge, the presentation has started and the deadline has not passed. A draft still open at the deadline is submitted for the judge. Until a schedule is saved, a `scheduled` challenge is untimed, judged from the queue with no seat check.

**The queue.** `QueueOrder` (`apps/api/internal/judging/grade/queue.go`) hashes `judgeId:entryId:challengeId`, so each judge walks the same projects in a different, stable order. Only the first 3 open projects (`QueueWindowSize`) are offered. A judge can skip a team that is away, which moves the next project into those 3, but cannot otherwise pick projects, and this random sampling is what makes [calibration](./scoring-and-results.md#calibration) valid. Scheduled challenges are graded by the judges the assigner picks instead, and calibration runs on those grades too.

## Who does what

| Role | How they get in | What they do |
| --- | --- | --- |
| Organiser | Staff admin, under `/admin/judging` | Setup, live board, announcements, results |
| Member judge | Signed-in portal user with an approved, active `judge` row for the edition, or any active staff admin. A `judging_judge` row of kind `member` is made on the first desk visit | Joins any open room. Grades untimed general challenges anywhere, a scheduled one from a seat in a serving room (once a schedule is saved), and a sponsor challenge only from a seat in its room. Keeps a private shortlist |
| Guest judge | Scans a room's QR code and signs in with any account. That makes an 8 hour cookie session, and typing a name makes a `judging_judge` row of kind `guest`. An organiser must let them in before they judge | Locked to that room's challenge and what sits under it. Cannot move rooms. Cannot grade a project their account is on |
| Hacker | Checked-in portal user who holds a place on a project (by email, claim link or portal submission) | Reads their itinerary, shared feedback and public results |

Judge applications and approval are in the [judge portal](../features/judge-portal.md). Hackathon records, registration and check-in are in [hackathons](../features/hackathons.md).

## Lifecycle

```mermaid
flowchart TD
  A["Projects in: ImportDevpost or PromoteSubmissions"]
  B["Challenges: InitializeGroups, CreateChallenge, SetEntryChallenges"]
  C["Rooms and tables: CreateRoom, CreateTables, QR links"]
  D["Rubric: SaveRubric"]
  E["Schedule: Preview, Save, AssignJudges (scheduled challenges)"]
  F["State and launch: SetState open, SetLaunch itinerary, claims"]
  G["Judging day: JoinRoom, Heartbeat, StartGrading, SaveDraft, Submit"]
  H["Live fixes: takeover, moves, announcements, re-balance"]
  I["Results: compute, review, publish"]
  J["Hackers: itinerary, feedback, public results"]
  A --> B --> C --> D --> E --> F --> G
  G --> H
  H --> G
  G --> I --> J
```

`JudgingAdminService.Checklist` reports seven items in this order: projects, rubric and groups, rooms, schedule, judging open, claims, itinerary. You can do steps in any order except where these locks apply:

- The first room link or first claim sets `inventory_locked_at`. After that a Devpost import only adds projects.
- A saved schedule, or any evaluation or draft, freezes the challenge tree (grouping, mode, general flag).
- Opening judging fixes the rubric. You can go back to draft only while no evaluation or draft exists.
- The first submitted evaluation tied to an appointment stamps `first_result_at` on the schedule. After that the schedule cannot be dropped. Queue evaluations do not stamp it, and dropping evaluations clears it.

## Data

Every judging table is prefixed `judging_`. Most have a `hackathon_id`. `judging_evaluation_rating`, `judging_evaluation_response`, `judging_evaluation_revision`, `judging_deliberation_section` and `judging_deliberation_entry` do not: they hang off an evaluation, judge or section.

| Table | Holds |
| --- | --- |
| `judging_config` | One row per edition: state, switches (`show_all_scores`, `itinerary_published`, `emergency_mode`, `auto_rebalance`, `repo_check_enabled` and its grace), lock timestamps |
| `judging_entry`, `judging_entry_member`, `judging_claim_link` | Projects, teammates, one-time claim links |
| `judging_challenge`, `judging_entry_challenge` | The challenge tree and which projects are in which challenge |
| `judging_building`, `judging_room`, `judging_room_link`, `judging_guest_session` | Halls, rooms and tables, QR links, guest sessions |
| `judging_judge`, `judging_presence` | Judge identities and who sits where |
| `judging_schedule`, `judging_appointment` | The saved timetable and its presentations |
| `judging_rubric_item`, `judging_evaluation`, `judging_evaluation_draft`, `judging_evaluation_rating`, `judging_evaluation_response`, `judging_evaluation_revision` | The rubric and judges' answers |
| `judging_deliberation_section`, `judging_deliberation_entry` | A judge's private shortlist |
| `judging_placement` | Computed and published placings |
| `judging_repo_check` | GitHub last-push check and the organiser decision, per project ([repo check](./repo-check.md)) |
| `judging_announcement` | The pinned message for all judges or one room |

The tables `judging_project`, `judge_vote` and `hackathon_result` are retired but keep past editions. `HackathonContentService.GetResults` still merges their published rows with new placements.

## Where the code lives

| Piece | Path |
| --- | --- |
| Contract | `packages/contract/proto/query/v1/judging_*.proto` |
| Handlers | `apps/api/internal/rpc/` (`judgingadmin`, `judgingschedule`, `judgingdesk`, `judginghacker`, `judgingresults`) |
| Domain code and tests | `apps/api/internal/judging/` (`grade` for evaluations and placements, `intake` for import, challenges, rooms and repo check) |
| Scheduler | `apps/api/internal/judging/schedule/` |
| Queries | `apps/api/db/queries/judging_*.sql`, compiled by sqlc into `apps/api/internal/dbq` |
| Schema | `apps/api/db/migrations` |
| Organiser console | `apps/web/app/(portal)/admin/judging/[hackathonId]/page.tsx`, sections in `apps/web/components/admin/judging/` |
| Room QR print sheet | `apps/web/app/(portal)/admin/judging/[hackathonId]/qr/page.tsx` |
| Judge desk | `apps/web/app/(portal)/judge/`, components in `apps/web/components/judge/` |
| QR landing route | `apps/web/app/(portal)/judge/activate/[linkId]/route.ts` |
| Hacker tab | `apps/web/components/hackathon/judging/` |

The web app calls these services through the clients in `apps/web/lib/rpc/`. See [architecture](../architecture.md) for the whole system.
