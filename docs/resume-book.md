# Resume book

Members upload a resume in **Settings → Profile** or in the hackathon registration form. Staff filter the resumes on `/admin/resumes` and download them as one streamed ZIP. The design has to hold 5000+ resumes.

## Where things are

| Piece | Path |
| --- | --- |
| Table (metadata only) | `member_resume`, made by the goose migrations in `apps/api/db/migrations` |
| Queries | `apps/api/db/queries/resume.sql`. The page (`ResumeAdminList`), its count (`ResumeAdminCount`) and the ZIP (`ResumeBook`) take the same filters |
| Metadata API | `query.v1.ResumeService` (`Me`, `AdminList`) in `apps/api/internal/rpc/resume/resume.go`; contract in `packages/contract/proto/query/v1/resume.proto` |
| Upload, remove, serve one PDF, ZIP | `apps/api/internal/resumefiles/` (`files.go`, `book.go`), mounted at `/files/resume`, `/files/resume/:userId` and `/files/resume-book` by `apps/api/cmd/server/routes_resume.go` |
| Bucket client | `apps/api/internal/resumefiles/store.go` (`NewGCS`) |
| Next routes | `apps/web/app/(portal)/api/resume/route.ts`, `.../resume/[userId]/route.ts` and `.../resume-book/route.ts`, which forward to Go with `lib/rpc/forward.ts` |
| Member UI | `apps/web/components/portal/ResumeSection.tsx` |
| Staff UI | `apps/web/app/(portal)/admin/resumes/AdminResumesPage.tsx` |

## Storage

PDFs live in Cloud Storage as `resumes/<userId>.pdf`. Postgres holds the metadata and the object key. A replacement overwrites the old object.

Keep the write order:

- **Upload** writes the object, then the row. If the upload of the object fails, the old row still points at the old resume.
- **Delete** removes the row, then the object. A leftover object costs little. A leftover row would serve a resume the member asked to remove.

The Go service reads and writes the bucket. Its account, `query-backend@dsgt-website.iam.gserviceaccount.com`, has `roles/storage.objectAdmin` on it ([setup](./operations/deployment.md#one-time-owner-setup)). `deploy-backend` in `ci.yml` sets `RESUME_BUCKET`. Locally, run `gcloud auth application-default login`. With `RESUME_BUCKET` unset, uploads and the ZIP return 503.

## Project application resumes

Resumes attached to a project application use the same bucket and `Store`, and nothing else of the resume book.

| Piece | Path |
| --- | --- |
| Object | `project-resumes/<random>.pdf`. Each upload gets a new one |
| Row | `initiative_application.resume_key`. Rows from before it hold the file as base64 in `resume_data` |
| Upload and read | `RequestToJoin` and `ApplicantResume` in `apps/api/internal/rpc/initiative/`. The wire stays a data URI |
| Removal | A new resume deletes the old object. The [daily cleanup](./operations/data-retention.md) deletes it a year on |
| Limit | 10 uploads a person an hour, members only |

The book lists and deletes only the keys in `member_resume`, and nothing lists the bucket, so it cannot reach these.

- **Upload** writes the object, then the row. A refused or failed application deletes the object again. If the commit itself errors, nothing is deleted and the keys are logged.
- **Removal** clears the row, then deletes the object, trying a few times. One that still fails is logged with its key (`resume object not deleted`). That PDF has no expiry, so delete it by hand.
- Read `resume_data` if it is set, else the object. Both are set only if a server on the old code wrote a resume during a deploy or after a rollback.
- With `RESUME_BUCKET` unset, applying with a resume returns `unavailable`. Applying without one and reading rows that still hold the file both work.

Deleting a user or a project by hand removes its applications by cascade and leaves their objects. No screen does either to a project with applications. Delete the objects first:

```sql
-- A user: their applications, and everyone's on projects they lead.
SELECT a.resume_key FROM initiative_application a JOIN initiative i ON i.id = a.initiative_id
WHERE a.resume_key IS NOT NULL AND (a.user_id = '<id>' OR i.leader_user_id = '<id>');
-- A project.
SELECT resume_key FROM initiative_application WHERE resume_key IS NOT NULL AND initiative_id = '<id>';
```

### Moving the old rows

`queryctl move-project-resumes` counts the resumes still in the database. With `--apply` it uploads each one, then points its row at the object if the resume has not changed meanwhile. It is safe to run again. No deploy runs it. Run it once the release that added `resume_key` is live and will not be rolled back. Older code cannot read the bucket, so a rollback hides every resume uploaded since that release, and would hide the moved ones too.

```bash
IMAGE=$(gcloud run services describe query-backend --project dsgt-website --region us-east4 \
  --format 'value(spec.template.spec.containers[0].image)')
gcloud run jobs deploy query-move-resumes --project dsgt-website --region us-east4 \
  --image "$IMAGE" --service-account query-backend@dsgt-website.iam.gserviceaccount.com \
  --command /queryctl --args move-project-resumes \
  --set-env-vars RESUME_BUCKET=dsgt-resumes \
  --set-secrets DATABASE_URL=DATABASE_URL:latest \
  --max-retries 0 --task-timeout 15m
gcloud run jobs execute query-move-resumes --project dsgt-website --region us-east4 --wait  # counts only
gcloud run jobs execute query-move-resumes --project dsgt-website --region us-east4 --wait \
  --args move-project-resumes,--apply
```

The output is in the job's logs. Delete the job when the count is 0. `resume_data` can be dropped in a later release.

## The ZIP

A merged PDF of 5000 resumes would be about 7500 pages and 1.5 GB, too big to build in a container or to open. So the book is a ZIP.

It streams: entries are written one at a time while reads run 8 ahead, so memory stays near 8 × 2MB. Entries are stored without compression because PDFs are already compressed. The page downloads it with a plain link. A `fetch` would hold the whole ZIP in the browser tab.

Each ZIP holds:

- `index.csv` with name, email, school, major, graduation year, membership and file name. A cell that starts with `=`, `+`, `-` or `@`, even after white space, or with a tab or line break, gets a leading apostrophe, so a spreadsheet does not run it.
- One `Firstname Lastname.pdf` per resume. A repeated name gets ` (2)`, compared without case, because Windows and macOS would overwrite one file with the other.
- `skipped.txt`, if any resume could not be read from storage.

## The two views

`/admin/resumes` switches between **Members** and **All**.

- **Members**: an active membership whose end date has not passed. This is the book a sponsor is promised.
- **All**: everyone with a resume, including hackathon participants, lapsed members and judges.

The table shows 100 rows a page. The ZIP takes the filters, not the visible page. Checkboxes pick a subset, which is sent as `?ids=` (only the first 200 count). Changing view or search clears the selection and goes back to page 1, so a members-only book cannot pick up non-members.

## Files skip the RPC services

A JSON body would base64 each PDF, and a ZIP of thousands cannot be one message. Bytes move over plain HTTP routes on the Go service (`/files/...`), and `ResumeService` carries metadata only. The browser still talks to the web app: the Next route forwards the session, and Go resolves the caller from it.

## Limits

| Limit | Value | Where |
| --- | --- | --- |
| Per file | 2MB | `MaxResumeBytes` (`resumefiles/names.go`) and `MAX_RESUME_BYTES` (`apps/web/lib/resume-file.ts`) |
| Uploads per person | 6 an hour | `uploadLimit` |
| ZIPs per staff member | 10 an hour | `ratelimit.TenPerHour` in `Book` |
| ZIP reads ahead | 8 | `prefetch` |
| Hand-picked ids in a ZIP | 200 | `maxBookIDs` |
| Table page | 100 (the API allows 200) | `PAGE_SIZE` |

The hourly limits are shared across instances only when the service has Upstash Redis. The Go service runs without it today, so each instance counts on its own.

To raise the file cap, change both constants and the error messages beside them.

There is no cap on total storage. To watch the bill, read `dsgt_resume_bytes_stored` and `dsgt_resumes_stored` on `/api/metrics`.

## What happens to an uploaded PDF

1. A request with no `Content-Length`, or over 2MB, is refused before the body is read.
2. The file is refused unless it starts with `%PDF-`.
3. pdfcpu parses it (`readable` in `resumefiles/names.go`, relaxed mode). A truncated, corrupt or encrypted file is refused with 400. So is one that uses compression other than Flate and the image codecs, or whose streams inflate past 64MB. The message is "That PDF could not be read. Try exporting it again, or print it to a new PDF."

A refused upload never touches the bucket, so the earlier resume stays. A file that fails step 2 or 3 still counts toward the 6 an hour. A request refused for its size does not.

The file is stored as uploaded.

## Access

- A member can read and delete their own resume, and nobody else's.
- Staff (an unexpired `super_admin`, `admin` or `moderator` role) can read any resume and build books. Volunteers and bug testers cannot. Anyone else who asks for another person's resume, or for the book, gets 404.
- `/api/resume/me` resolves to the caller, so the settings page never puts a user id in its markup.
- The upload route answers 403 to a cross-origin request. The body is raw bytes, so another site's form could otherwise upload with the member's cookie.
- The book route answers 403 to a navigation from another site (`Sec-Fetch-Site`), which would start a multi-GB stream.
- Single PDFs are proxied. Do not redirect to a signed URL: it leaves the origin, the auth check and `frame-src 'self'`. PDF and ZIP responses are `private, no-store` and `nosniff`.
- Download and ZIP entry names come from the name on file, never from the uploaded file name, which an attacker controls.

## CSP

Previews are same-origin `<iframe>`s, so `frame-src` in `apps/web/next.config.mjs` must include `'self'`. CSP is enforced in production (`CSP_ENFORCE=true`), so without it every preview is blank.

## Known ceiling

A full ZIP (about 1.5 GB at 5000 resumes) passes through two Cloud Run requests, the web app's and Go's. Each must finish within its timeout: 300 s on the Go service (`--timeout` in `ci.yml`) and Cloud Run's default on the web app. At 20 MB/s that takes about 75 s.

When it stops fitting, have a job build the ZIP into the bucket and hand back a signed URL. A longer timeout only buys time.

## Deploying

`member_resume` is in the baseline migration, and `deploy-backend` runs `queryctl migrate up` before each Go deploy ([Deployment](./operations/deployment.md#go-backend--cloud-run)). The Go service needs `RESUME_BUCKET` and the storage role above.
