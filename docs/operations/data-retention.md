# Data retention

What the database keeps, for how long and why. A daily cleanup removes what has no further use, so nobody has to tend the database. "Forever" means no cleanup removes it.

## What is kept

| Data | Kept | Why |
| --- | --- | --- |
| Sessions (`session`) | 7 days past expiry | An expired session signs nobody in. A session lasts 30 days. |
| Sign-in codes and links (`verificationToken`) | 7 days past expiry | A code lasts 10 minutes and a link an hour. |
| Sign-in counters (`auth_code_throttle`) | 7 days past the last counting window and lock. A row that has a lockout on record is kept until a sign-in clears it | The windows are an hour or a day. Each lockout on record doubles the next lock. |
| Resume PDFs on project applications (`initiative_application`) | 1 year after the application was accepted, rejected or withdrawn, or after its project was archived. A pending application on a project that is not archived keeps its resume | Nobody is choosing from it any more. Only the file, its name and its upload date are cleared: the application stays. |
| Unsubmitted hackathon applications (`hackathon_application_draft`) | 1 year past both the hackathon's end date and the draft's last save. Deleted sooner when the person registers | There is nothing left to submit. |
| Audit log (`audit_logs`) | 90 days, `critical` entries 1 year. Prunes itself as entries are written | Who did what, and the irreversible actions for longer. |
| Status history (`status_sample`) | 90 days. Prunes itself once a day | The status page's graphs. |
| Accounts, members and membership history (`user`, `account`, `member`, `membership_history`) | Forever | The club's record of its people. |
| Club events, check-ins and bootcamp workshops (`event`, `event_check_in`, `bootcamp_workshop`) | Forever | Attendance and course history. |
| Hackathons with their participants, teams, projects, judging and results | Forever | The record of every edition. |
| Projects, project applications and club projects (`initiative`, `initiative_application`, `club_project`, `club_project_opening`) | Forever, apart from the resume above | Who built what. |
| Old payment tables | Forever | Financial history. |
| Everything else | Until someone removes it in the site | No rule covers it. |

## How the cleanup runs

It is the first job of the daily run, before the reminder mail and the Discord sweep ([Reminder setup](../features/hackathons.md#reminder-setup)), so a mail server that hangs cannot use up its time. It has no scheduler or secret of its own: without `CRON_SECRET` on the Go service, none of the three runs.

- Each rule removes 500 rows a statement (resumes 10), at most 20 statements a run, and each statement commits by itself.
- A run takes 20 seconds at most, 4 for each rule. What it does not reach waits for the next day.
- A row someone is changing is skipped until the next run. Running it twice, or two at once, is safe.
- The response has the rows removed by rule, `"cleanup": { "sessions", "codes", "throttles", "resumes", "drafts" }`, and the Go service logs the same as `cleanup run`.
- A rule that fails logs `cleanup rule failed` and does not stop the other rules, the reminders or the sweep.

## Preview

```bash
cd apps/api
DATABASE_URL=... go run ./cmd/queryctl cleanup
```

It prints how many rows each rule would remove right now, all of them, even if that is more than one run takes. It shows counts only, reads in a read-only transaction and has no way to delete.

## Changing an age

The ages and the limits of a run are the constants at the top of `apps/api/internal/cleanup/cleanup.go`. What each rule selects is in `apps/api/db/queries/cleanup.sql`: a rule has a removal and a count, which must keep the same `WHERE`. Change this page with them.

## Limits

- Resume book files in Cloud Storage are not cleaned.
- Profile photos in `user.image` are not cleaned.
- An application withdrawn before migration `00006_cleanup` counts its year from the day that migration ran, since the date of the withdrawal was not recorded.
- A withdrawal made while the old revision was still serving during that deploy has no date, so its resume stays until the project has been archived a year.
- Deleted rows and files can remain in database backups and history until those expire.
- Postgres reuses the space a removal frees but does not usually shrink the database at once.
