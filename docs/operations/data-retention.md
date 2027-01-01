# Data retention

What the database keeps, and for how long. A daily cleanup removes what has no further use. "Forever" means no cleanup removes it.

## What is kept

| Data | Kept |
| --- | --- |
| Sessions (`session`) | 7 days past expiry. A session lasts 30 days. |
| Sign-in codes and links (`verificationToken`) | 7 days past expiry. A code lasts 10 minutes, a link an hour. |
| Sign-in counters (`auth_code_throttle`) | 7 days past the last counting window and lock. A row with a lockout on record stays until a sign-in clears it, so each new lock is twice the last. |
| Resume PDFs on project applications (`initiative_application`) | 1 year after the application was accepted, rejected or withdrawn, or after its project was archived. A pending application on a live project keeps its resume. Only the file, its name and upload date are cleared, and the object in the [resume bucket](../resume-book.md#project-application-resumes) deleted; the application stays. |
| Unsubmitted hackathon applications (`hackathon_application_draft`) | 1 year past both the hackathon's end date and the last save. Deleted sooner when the person registers. |
| Audit log (`audit_logs`) | 90 days, `critical` entries 1 year. Pruned as entries are written. |
| Status history (`status_sample`) | 90 days. Pruned once a day. |
| Accounts, members and membership history (`user`, `account`, `member`, `membership_history`) | Forever |
| Club events, check-ins and bootcamp workshops (`event`, `event_check_in`, `bootcamp_workshop`) | Forever |
| Uploaded profile photos (`PHOTO_BUCKET`, or `user.image` without one) | Until the person replaces it |
| Hackathons with participants, teams, projects, judging and results | Forever |
| Projects, project applications and club projects (`initiative`, `initiative_application`, `club_project`, `club_project_opening`) | Forever, apart from the resume above |
| Old payment tables | Forever |
| Everything else | Until someone removes it in the site |

## How the cleanup runs

It is the first job of the daily cron run, before reminder mail and the Discord sweep ([Reminder setup](../features/hackathons.md#reminder-setup)), so a hanging mail server cannot use up its time. Without `CRON_SECRET` on the Go service, none of the three runs.

- Each rule removes 500 rows per statement (10 for resumes), at most 20 statements a run. Each statement commits on its own.
- A run takes at most 20 seconds of database work, 4 per rule, and up to 5 more to delete resume objects. The rest waits for the next day.
- A resume object that will not delete is logged with its key and stops the resume rule after that batch. Without `RESUME_BUCKET`, resumes in a bucket are left.
- A row someone is changing is skipped until the next run. Running it twice, or two at once, is safe.
- The response counts removed rows: `"cleanup": { "sessions", "codes", "throttles", "resumes", "drafts" }`. The Go service logs the same as `cleanup run`.
- A failing rule logs `cleanup rule failed`. The other rules, the reminders and the sweep still run.

## Preview

```bash
cd apps/api
DATABASE_URL=... go run ./cmd/queryctl cleanup
```

Prints how many rows each rule would remove now, including more than one run takes. It reads in a read-only transaction and cannot delete.

## Changing an age

Ages and run limits are constants at the top of `apps/api/internal/cleanup/cleanup.go`. Each rule in `apps/api/db/queries/cleanup.sql` has a removal and a count, which must keep the same `WHERE`. Update this page too.

## Deleting an account

Accounts are deleted by hand. With `PHOTO_BUCKET` set, the photo is not in the database, so delete the row first and then the photo:

```bash
tag=$(printf %s "$USER_ID" | sha256sum | cut -c1-16)
gcloud storage rm "gs://<bucket>/photos/$tag-*"
```

It also removes any older photo of theirs that a failed delete left behind. `gcloud` reports an error if there was none.

A new Cloud Storage bucket keeps deleted objects for 7 days unless soft delete is turned off. The command that creates the [profile photo bucket](deployment.md#profile-photo-bucket) turns it off.

## Not covered

- Resume book files in Cloud Storage.
- Project resume objects whose delete failed (logged with the key), or whose application went with a user or project deleted by hand.
- Profile photos. Nothing on a schedule removes them.
- Applications withdrawn before migration `00006_cleanup`, or during its deploy, have no withdrawal date. The first count their year from the day the migration ran; the second keep the resume until a year after the project is archived.
- Deleted rows and files can remain in database backups and history until those expire.
- Postgres reuses freed space but usually does not shrink the database at once.
