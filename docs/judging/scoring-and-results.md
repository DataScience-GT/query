# Scoring and results

Judges write evaluations. Organisers compute, publish and correct placings. Hackers see published results and shared feedback. Who may grade what is on [judging day](./judging-day.md).

## Evaluations

An evaluation (`judging_evaluation`) is one judge's verdict on one project for one challenge, unique per `(judge, entry, challenge)`. A project is graded once per root challenge ([grading hold](./judging-day.md#grading-hold)). Older duplicate evaluations are left as they are.

Answers follow the [rubric](./setup.md#rubric):

- Ratings are whole numbers 1 to 5 and always required.
- Responses are short text, up to 2000 characters, required or not per item.

A response's `is_public` flag is set when the evaluation is written (`ResponseVisibility` in `apps/api/internal/judging/grade/answers.go`):

- A member judge's responses are always public.
- A guest's follow the item's `guest_visibility`: `public`, `private`, or `optional` (the guest ticks a box). An item with no setting is private.

### Draft, submit, revise

| Method | Does |
| --- | --- |
| `StartGrading` | Runs the first-save checks and creates an empty draft, so the hold starts |
| `SaveDraft` | Autosave. Takes the draft `revision` the editor last saw, so a stale window is refused instead of overwriting |
| `Submit` | Needs every rating and required response, or rejects with the list still to do. Takes `expectedRevision` (0 for a first submission) |
| `ReleaseGrading` | Gives back an opened project that was never saved |
| `MyEvaluations` | The judge's own submitted evaluations |
| `Project` | The editor: project, rubric, the judge's draft or evaluation, whether they can write and until when, scores once visible |

`Submit` and `SaveDraft` check, in one transaction, that judging is open, the guest session is live, the project is in the judge's scope, and the timing rules. Every save also writes a snapshot to `judging_evaluation_revision`, so it can be recovered. The first result for a scheduled presentation stamps `judging_schedule.first_result_at`.

### Submitted for the judge

The next read that touches evaluations submits any draft whose deadline has passed, as of that deadline, complete or not (`ReconcileDueDrafts`). The evaluation gets `auto_submitted_at`. Answers that no longer match the rubric are dropped rather than refused, because a late draft is often the project's only grade.

A draft is left alone when:

- judging closed before its deadline
- the guest had no live session at the deadline
- the project was withdrawn or removed, or the schedule dropped
- another judge already graded the project
- it has no answers, since opening a project is not a grade

### What judges see of scores

`Project` returns scores only once the judge has an evaluation of that project, or, for member judges, when `show_all_scores` is on. A guest never sees the overall score across challenges.

## Scoring

`apps/api/internal/judging/grade/scoring.go`:

- An evaluation's score is the mean of its ratings.
- An evaluation counts when it has every rating item of the rubric. A missing written response does not matter.
- A project's challenge score is the mean of its counted evaluations in that challenge. The overall score is the mean of all its counted evaluations in any challenge.
- Every evaluation weighs the same.

The judge desk shows these raw means. Placements use calibrated scores. `HoldsEveryRating` (`grade/ratingssql.go`) is the SQL form of the counting rule, used for counts and the shortlist.

## Calibration

Each project is graded by one judge, so a strict or lenient judge would decide the score of every project they graded. `Calibrate` (`apps/api/internal/judging/grade/calibration.go`) removes the judge from the score.

It assumes each judge sees a random sample of the projects, which the [queue](./README.md#two-judging-styles) gives. Scheduled challenges are assigned by the assigner instead, and calibration runs on them too.

- A pool is one root challenge. Judges are compared only within it, and a judge in two challenges gets separate parameters in each.
- Only evaluations with every rating count.
- Per judge it estimates an offset (strict or lenient), a spread (bunched or wide, clamped to 0.5 to 2) and, from 20 grades, a drift over the day. Each is shrunk toward no correction by `n / (n + K)` for a judge with `n` grades. `KA = 3`, `KB = 6`, `KD = 150`, `MinDriftGrades = 20`.
- The adjusted score is `clamp(mu + (s' - mu - offset) / spread, 1, 5)`, where `mu` is the pool's mean and `s'` is the drift-corrected score.
- The order evaluations are listed in does not matter.

`TestDriftTuning` in `calibration_test.go` measures the drift weight.

The results list shows organisers each judge's grades, offset, spread and drift per challenge (`judgeCalibrations`, cached 60 seconds). Judges and hackers never see it. `Compute` always recalibrates from current evaluations.

## Placements

```mermaid
flowchart LR
  E["Submitted evaluations with every rating"]
  C["Calibrate per root challenge"]
  S["Mean per project: per challenge and overall"]
  R["RankByScore, ties share a rank"]
  P["judging_placement rows, draft"]
  U["published_at set"]
  G["HackathonContentService.GetResults"]
  E --> C --> S --> R --> P --> U --> G
```

`ComputePlacements` (`grade/placements.go`) makes one ranking per challenge plus one `overall`.

- A child challenge is ranked on the root's evaluations, among only the projects entered in the child. A prize under "MLH Challenges" is therefore ranked on the group's grades.
- Calibration runs once over every counted evaluation of a live project, so it learns a judge from all their grades.
- Ties share a rank and the next rank skips (1, 1, 3). Scores are compared in hundredths.
- A project nobody scored is left out.
- Each row has `score` (calibrated, which ranks), `raw_score` (plain mean) and `evaluation_count`.
- Soft-deleted and prize-ineligible (`prize_ineligible_at`) projects are excluded.

### Methods

Organiser only, in `JudgingResultsService` (`apps/api/internal/rpc/judgingresults/`).

| Method | Does |
| --- | --- |
| `Compute` | Submits every due draft, then replaces the draft placings. Refused while any placing is published, and for the 15 seconds after a deadline while a draft is still waiting |
| `List` | Placings by scope with Overall first, evaluations and projects changed since the last compute, withdrawn and ineligible flags, open check-in flags and the calibration summary |
| `Publish` | Publishes every draft placing. Refused if nothing is computed. The first publish ever notifies accepted hackers and every member of a judged project. Later publishes do not |
| `Unpublish` | Takes the results down |
| `AppointmentResults` | One presentation: each judge who wrote or started an evaluation, their answers once every rating is in, and the mean |
| `EvaluationAudit` | Evaluations, newest first (up to 500), with judge, score, auto-submit and whether placings count it |
| `Revisions` | Every saved version of one evaluation |

The public read is `HackathonContentService.GetResults`: published rows only, Overall first, plus the frozen rows of past editions. It is cached 60 seconds per hackathon (`hackathon:<id>:results`). `Compute`, `Publish`, `Unpublish`, `SetPrizeEligibility`, `RemoveEntry` and `RestoreEntry` evict it.

### Reopening a grade

`JudgingAdminService.ReopenGrade` deletes one evaluation, with its ratings, responses and revisions, and any drafts for that project and challenge, so another judge can grade it.

- It also deletes every draft placing, because the grade fed rankings and calibration. Compute again after the re-grade.
- It is refused while results are published.
- A scheduled presentation past its deadline has to be moved to a later slot, after reopening, before anyone can grade it. When no free slot is left, the project stays ungraded and unranked.
- It works while judging is closed, but nobody can grade until judging reopens.
- It is audited at `critical` severity.

The order for a correction is: unpublish, change, compute, publish.

`SetPrizeEligibility` takes effect on the public results at once. The next compute drops the project from placings.

## Shortlist (deliberation)

Each judge has a private shortlist. It never affects placings. They name sections ("Top three", "Maybe"), add projects with a note, and reorder (`JudgingDeskService.Deliberation*`).

- A project can be added only after the judge has an evaluation with every rating: "Finish judging this project before you add it to your shortlist."
- Writes need judging open and, for a guest, a live session.
- A project sits in a section once. A reorder from a stale tab is refused.
- Tables: `judging_deliberation_section` and `judging_deliberation_entry`. UI: `apps/web/components/judge/Shortlist.tsx`.

## Feedback to hackers

`JudgingHackerService.Feedback` returns the public responses on the caller's project, from evaluations with every rating, by members or guests. No judge names and no scores. It is hidden in emergency mode. Published results also show on the hackathon page.

## Limits

- The rubric cannot change once evaluations exist.
- After a scheduled presentation's deadline plus 15 seconds, a judge cannot submit or edit. Only an organiser can act, with `ReopenGrade`.
- `DropEvaluations` (danger zone) removes every evaluation, draft and placing for the edition.

## Tests

Tests are in `apps/api/internal/judging/grade/`, `apps/api/internal/rpc/judgingresults/` and `apps/web/components/admin/judging/results/__tests__/`.
