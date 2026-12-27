# Teams, subteams and club projects

"Team" means four different things on the site.

| Name | What | Service | Page |
| --- | --- | --- | --- |
| Executive board | The officers on the public site | none, hardcoded | `/team` |
| Subteams | Standing groups that run the club (events, marketing, tech), joined by application | `SubteamService` | `/subteams`, `/admin/subteams` |
| Club projects (initiatives) | Year-round projects with a leader, joined by application | `InitiativeService` | `/initiatives`, `/lead`, `/admin/initiatives`, public `/projects` |
| Hackathon teams | 2 to 4 hackers building one project at a hackathon | `TeamService` | Hackathon page |

To change the board, edit `apps/web/app/team/page.tsx`: names, titles and photos are in the file.

Applying to a subteam or initiative needs an active membership ([Membership](./membership.md)). Hackathon teams do not. A subteam is run by staff and has no leader or seat cap. An initiative has a leader and an optional cap.

## Subteams

An admin creates a subteam with a name (120), summary (300), description (4000) and up to 10 questions (prompt up to 300, required or not). It starts closed. A member applies with answers and an optional note, and an admin accepts or rejects.

| Status | Meaning |
| --- | --- |
| `pending` | Applied, undecided |
| `accepted` | On the subteam |
| `rejected` | Turned down |
| `withdrawn` | Applicant took it back (only while pending) |
| `removed` | Accepted member taken off the roster by an admin |

Each application is a new row, so history is kept. A member can have one `pending` or `accepted` application per subteam.

Rules (`apps/api/internal/rpc/subteam/subteam.go`):

- `RequestToJoin` needs an open, unarchived subteam, an active membership and an answer to every required question. Answers are up to 2000 characters, the note up to 1000. Each answer stores the question's text, so editing questions later does not scramble old answers.
- `Decide` acts only on `pending` applications and takes a note (up to 1000) that the applicant sees. Two admins deciding at once produce one decision and one email.
- Archiving a subteam closes it. Its applications cannot be decided until it is restored.
- Emails (received, accepted, rejected) are sent after the write. A failed send is logged and the decision stands.

| Method | Gate |
| --- | --- |
| `List` | signed in. Open, unarchived subteams (60 at most) with the caller's status |
| `MyApplications`, `RequestToJoin`, `Withdraw` | signed in |
| `AdminList`, `Create`, `Update`, `SetArchived`, `Applicants`, `Roster`, `Decide`, `RemoveMember` | admin |

`Applicants` returns up to 500 rows with counts per status. Tables: `subteam`, `subteam_application`.

## Club projects (initiatives)

A leader is a member appointed as `project_leader`. Leaders are not staff.

```mermaid
stateDiagram-v2
  [*] --> proposed: member calls Propose
  [*] --> draft: leader calls Create
  proposed --> draft: admin approves, leader role granted
  proposed --> declined: admin declines with note
  draft --> open: leader SetStatus
  open --> closed: leader SetStatus
  closed --> open: leader SetStatus
  open --> draft: leader SetStatus
  closed --> draft: leader SetStatus
```

A leader moves a project among `draft`, `open` and `closed`. Members see only `open`, unarchived projects. Applying to a `draft`, `proposed`, `declined` or archived one answers `not_found`, so a pitch is never leaked. A `closed` one answers "This project is not taking applications."

### Applying

`InitiativeService.RequestToJoin` takes a pitch (1 to 1000 characters) and an optional PDF resume.

- The applicant needs an active membership and cannot apply to a project they lead.
- A person can have 2 pending or accepted applications at once, not counting archived projects. `Decide` holds the same limit when it accepts a rejected application.
- `Withdraw` takes back a `pending` or `accepted` application. A rejected one stays rejected.
- `max_members` counts accepted members, not the leader. The default is 3, a team of four. `null` means no cap. The cap is checked at apply and at decision time.
- Re-applying after withdrawing reuses the same row. Leaving out the resume keeps the one on file.
- `Decide` (leader) refuses a withdrawn application, ignores a repeat of the same decision, and sends one email.
- While the coming semester's projects are not open, `List` is empty and `RequestToJoin` answers "Project applications reopen when ... projects open." See [the switch](../club-project.md#a-semesters-projects-open-with-one-switch).

The resume is at most 1.4 MB in the portal (the server caps the encoded upload at 2MB) and is read only through `ApplicantResume`. The daily cleanup deletes it a year after the application is decided or withdrawn, or the project archived ([Data retention](../operations/data-retention.md)). It is separate from the [resume book](../resume-book.md).

### Proposals

An active member can `Propose` a project. It starts as `proposed`, with the proposer as leader, and each person can have three waiting. An admin runs `ReviewProposal`: approve moves it to `draft` and makes the proposer a project leader; decline sets `declined` with an optional note. The proposer gets an email either way.

### Methods (`apps/api/internal/rpc/initiative/`)

| Method | Gate | Notes |
| --- | --- | --- |
| `ListMine`, `GetById`, `Update`, `SetStatus`, `SetArchived`, `ApplicantResume`, `Decide` | project leader | A leader reaches only their own projects (others answer `not_found`). Staff reach all |
| `Create` | project leader | Staff must name an active leader in `leader_user_id` |
| `List`, `MyApplications`, `RequestToJoin`, `Withdraw`, `Propose`, `MyProposals`, `WithdrawProposal` | signed in | `RequestToJoin` and `Propose` check membership |
| `ListProposals`, `ReviewProposal`, `ListLeaders` | admin | `ListLeaders` returns 200 at most |
| `SetLeader` | super admin | Grant or revoke. The row is kept with `is_active` |

The project leader gate passes an active leader or full staff, not bug testers. A leader does not pass the admin gate. Leader checks are cached 60 seconds, and grants clear them.

### The website roster

`/` and `/projects` list cards from the `club_project` table, not from initiatives. Adding cards, how they link, and the switch that opens a semester are in the [club project overview](../club-project.md).

## Hackathon teams and submission

`TeamService` (`apps/api/internal/rpc/team/`). Registration and editions are in [Hackathons](./hackathons.md), judging in [Judging](../judging/README.md). Hackers submit on Devpost: no portal page calls `SubmitProject` or `WithdrawProject`.

| Method | Gate | Rule |
| --- | --- | --- |
| `CreateTeam` | not banned | Name up to 100, description 500, size 2 to 4 (default 4). Needs an `approved` or `checked_in` registration, no team, and no submitted solo project. The creator is captain |
| `JoinTeam` | not banned | Same requirements. The team must be open and not full |
| `LeaveTeam` | signed in | Not after the roster lock. A captain with other members cannot leave. A sole captain leaving disbands the team, unless a project is submitted |
| `DisbandTeam` | signed in | Captain only, while on the team. Same lock. Refused while a project is submitted |
| `SetOpen` | signed in | Captain only, while on the team |
| `List` | signed in | Every team that has a member, with captain and members, not paginated. Cached 5 seconds. `school` is filled in only for the caller's own team |
| `Window`, `SubmissionWindow` | signed in | The timetable below |
| `SubmitProject` | not banned | Caller must be `checked_in`. The captain submits for a team. Name up to 120, description 10 to 5000, up to 30 technologies, 20 tracks, 20 challenges, optional GitHub, demo and video URLs. Tracks and challenges the edition does not offer are dropped silently |
| `WithdrawProject` | signed in | Captain only on a team. Sets the project to `draft`. Refused once judging has it |
| `MySubmission`, `MyProjects` | signed in | The caller's projects, with `inJudging` |

A registration that becomes `rejected` (a status change, a bulk change or a ban) leaves its team in the same transaction. Waitlisted, pending, approved and checked-in people keep the seat.

- A captain's role passes to the member who registered first.
- An empty team is deleted. If it has a draft project it is closed and kept.
- Nothing changes after the roster locks, or once the team's project is submitted, in judging or a winner.
- Undoing the rejection does not put the person back.

Timetable, counted from `hackingStartTime` (or `startDate` if unset), in `apps/api/internal/rpc/team/windows.go`:

| Moment | Offset |
| --- | --- |
| Teams can form | any time until +34h |
| Submission opens | +12h |
| Roster locks (no leave or disband) | +24h |
| Edits to a submission and to teams close | +34h |
| Last new submission or withdrawal | +36h |

Resubmitting edits the same project. A project already in judging keeps that status. A project an organizer withdrew cannot be resubmitted. For how projects become judging entries see [Judging setup](../judging/setup.md).

## Pages

| Route | What |
| --- | --- |
| `/subteams` | Browse, apply, withdraw |
| `/initiatives` | Browse open projects, apply, propose |
| `/lead`, `/lead/[id]` | Leaders manage their projects and applicants |
| `/admin/subteams` | Staff manage subteams and applicants |
| `/admin/initiatives` | Staff review proposals, appoint leaders, edit website cards |
| `/admin/projects` | Staff view and withdraw hackathon submissions |

## Code and tests

| What | Where |
| --- | --- |
| Services | `packages/contract/proto/query/v1/subteam.proto`, `initiative.proto`, `team.proto`; `apps/api/internal/rpc/subteam/`, `initiative/`, `team/` |
| SQL | `apps/api/db/queries/subteam.sql`, `initiative.sql`, `team.sql` |
| Schema | `apps/api/db/migrations/00001_baseline.sql` |
| Tests | Next to the handlers in `apps/api/internal/rpc/` |
