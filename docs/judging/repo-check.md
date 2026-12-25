# Repo check

Flags projects whose GitHub repo was pushed to after the submission deadline. An organiser confirms (disqualifies) or clears each flag. Nothing is disqualified automatically.

Code: `apps/api/internal/judging/intake/repocheck.go` and `repochecker.go` (the check), `apps/api/internal/rpc/judgingadmin/repocheck.go` (`GetRepoCheck`, `SetRepoCheck`, `RunRepoCheckNow`, `DecideRepoCheck`, `ReinstateRepoCheck`) and `apps/web/components/admin/judging/RepoCheckSection.tsx`.

## The signal

The check uses GitHub's record of the last push, `pushed_at` from `GET /repos/{owner}/{repo}`. It covers a push to any branch. Commit dates never decide, because the hacker's computer sets them and can fake them.

A project is `late` when `pushed_at` is after the deadline plus the grace. The deadline is the submission close time, 36 hours after hacking starts. A push exactly at the deadline plus grace is on time.

A late project also gets evidence:

- The latest 20 commits since the deadline on the default branch: sha, first line, author, commit date, link.
- The latest 20 push events since the deadline: time, ref, who pushed. GitHub keeps only recent events.

## Which repo

Up to 3 distinct github.com repos per project: the portal project's GitHub link, then repo links among the Devpost demo links. The project is flagged if any is late, with evidence per repo.

A trailing `.git`, `/tree/...` or other path is ignored. Anything that is not `github.com/owner/repo` (a profile, another host) counts as no repo.

| Outcome | Meaning |
| --- | --- |
| `ok` | Last push at or before the deadline plus grace |
| `late` | Pushed after it |
| `no_repo` | No usable repo link |
| `unreadable` | GitHub answered 401, 403, 404, 410 or 451: private, deleted or blocked |
| `error` | Rate limit (including a 403 that mentions one), timeout or network failure. Retried next run |

Everything but `ok` is listed as flagged. A pending flag keeps its evidence if a later check cannot look or finds nothing, with the latest attempt shown beside it. Changing the grace recomputes pending flags.

## Organiser flow

In the Repo check section of the judging console:

1. Optionally set the grace in minutes (default 0).
2. Turn the check on. While judging is open and someone has the console open, it runs every 15 minutes. **Check now** runs it at once, even with the switch off. It waits up to 25 seconds, and the run carries on for the rest.
3. For each flagged project, read the repo link, the last push against the deadline (Eastern time) and the evidence, add an optional note, then choose:
   - **Disqualify** takes the project out of judging.
   - **Clear** closes the flag and changes nothing else.
   - **Reinstate** undoes a disqualification and clears the flag.

Every decision is audited. The note is for organisers only: hackers and public results never see a reason.

A decided project is checked again only if its repo was pushed to after the decision. Then the flag reopens as pending. A disqualified project stays out until you reinstate it.

## What disqualifying does

It soft-deletes the judging entry (`deleted_at`), as removing a project does:

- The project leaves placements, public results, the queue, judge itineraries, assignment and re-balance. Its evaluations stay.
- The team sees what they would for any removed project, and no reason. A portal submission cannot be resubmitted.
- Unlike Remove project, it works while the project is on a saved schedule.

**Reinstate** restores only a project the disqualification itself removed. One an organiser had already removed stays removed, and so does one restored and removed again by hand. It refuses a portal submission the team withdrew.

## How it runs

There is no background worker. The console's 10 second `Overview` poll starts a run when one is due, and a later poll shows the results.

- A run starts only when the switch is on, judging is `open` and the last run is more than 15 minutes old. One instance claims it in the database.
- Least recently checked projects go first, so a low rate limit still reaches all of them over several runs.
- A decision made during a run is never overwritten.
- At most 5 GitHub requests run at once, each with a 10 second timeout.
- Turning the switch on or changing the grace makes the next poll run it. On another instance that can take up to 15 minutes. **Check now** is immediate.

## GitHub token and rate limits

Without `GITHUB_TOKEN`, GitHub allows 60 requests an hour, enough only for a small edition, and the console warns. With any token that can read public repos it is 5000. The `deploy-backend` job in `.github/workflows/ci.yml` leaves it out until the secret exists ([deployment](../operations/deployment.md)).

When GitHub reports its rate limit, the run stops. Unchecked projects are recorded as `error` (a decided project keeps its decision) and the next run picks them up.

## Limits

- Pushes to any branch count, including one the team never submitted.
- A force-push that moves a branch back is still flagged, but the commit list may not show what was pushed.
- A repo made private or deleted after the deadline reads as `unreadable`, the same as one always private.
- A push from a fork, or work kept in a repo that is not linked, is not seen.
- `pushed_at` can move for reasons that are not code, so a person should read the evidence.

## Data

| Table | Holds |
| --- | --- |
| `judging_repo_check` | One row per project: repo, outcome, `pushed_at`, evidence (JSON, at most 20 commits and 20 pushes), check time, and the decision (`pending`, `disqualified`, `cleared`) with who, when and note |
| `judging_config` | `repo_check_enabled`, `repo_check_grace_minutes`, `repo_check_last_run_at` |
