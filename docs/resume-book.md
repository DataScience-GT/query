# Resume book

Members upload a resume from their profile. Staff filter those resumes and download the set as one streamed ZIP.

Sized for **5000+ resumes, growing indefinitely**. That number drives every decision below.

## Where things are

| Piece | Path |
| --- | --- |
| Table (metadata only) | `member_resume`, made by the goose migrations in `sites/backend/db/migrations` |
| Queries | `sites/backend/db/queries/resume.sql`: the page (`ResumeAdminList`), its count and the ZIP (`ResumeBook`) take the same filters in the same order |
| Metadata API | `query.v1.ResumeService` (`Me`, `AdminList`) in `sites/backend/internal/rpc/resume/resume.go`; contract in `packages/contract/proto/query/v1/resume.proto` |
| Upload / remove / serve one PDF / ZIP | Go, in `sites/backend/internal/resumefiles/` (`files.go`, `book.go`), mounted at `/files/resume`, `/files/resume/:userId` and `/files/resume-book` by `sites/backend/cmd/server/routes_resume.go` |
| Bucket client | `sites/backend/internal/resumefiles/store.go` (`NewGCS`) |
| Next routes | `sites/mainweb/app/(portal)/api/resume/route.ts`, `.../resume/[userId]/route.ts` and `.../resume-book/route.ts`: check the origin, then forward to Go with `lib/rpc/forward.ts` |
| Member UI | `sites/mainweb/components/portal/ResumeSection.tsx` (Settings → Profile) |
| Staff UI | `sites/mainweb/app/(portal)/admin/resumes/page.tsx` (`/admin/resumes`) |

## Storage

PDFs live in Cloud Storage under `resumes/<userId>.pdf`. Postgres holds metadata and the object key.

5000 resumes is 1.5 GB at typical size and 10 GB at the per-file cap. The Neon instance is 0.5 GB and is shared with members, payments and sessions — bytea was never going to hold this. The key is deterministic, so a replacement overwrites rather than orphaning.

Write order is deliberate. Upload writes the object **before** the row: a failed write leaves the old row pointing at the old object, which is a stale resume. A row pointing at nothing is a 404 on a resume the member believes they uploaded. Delete reverses it — an orphaned object costs pennies, an orphaned row serves a resume somebody asked to remove.

The bucket is read and written by the Go service, not by mainweb. Credentials are Application Default Credentials: the `query-backend` Cloud Run service runs as its own account, `query-backend@dsgt-website.iam.gserviceaccount.com`, which has `roles/storage.objectAdmin` on the bucket (the grant is in the setup block of [Deployment](./operations/deployment.md#one-time-owner-setup)). `RESUME_BUCKET` is set on the service by the `deploy-backend` job in `ci.yml`. Locally, `gcloud auth application-default login`. The client is made on first use, so a server with no credentials still starts. With `RESUME_BUCKET` unset, uploads and the ZIP return 503 with a message rather than failing obscurely.

## The book is a ZIP, not a merged PDF

5000 resumes merged is ~7500 pages and ~1.5 GB. It does not fit in a 1 GB container, and nobody opens it.

The ZIP streams: entries are appended one at a time while reads run 8 ahead, so peak memory is roughly `prefetch × 2MB`, not the size of the book. Entries are stored, not deflated, because PDFs are already compressed, and mainweb passes Go's response through without buffering it. It is served over **GET** and downloaded by navigating to a link — `fetch` would put the whole thing in a Blob in the tab.

Every ZIP contains `index.csv` (name, email, school, major, grad year, membership, filename; a cell that starts with `=`, `+`, `-` or `@` gets a leading apostrophe so a spreadsheet does not run it). Entry names are `Lastname Firstname.pdf`, deduped case-insensitively, because Windows and macOS extract onto case-insensitive filesystems where `wei chen.pdf` would silently replace `Wei Chen.pdf`. An object that cannot be read is skipped and listed in `skipped.txt` rather than failing the book.

## The two views

`/admin/resumes` has one control that matters: **Members** or **All**.

- **Members** — a paid membership whose end date has not passed. Same rule as `member.checkStatus`. This is the book a sponsor is promised.
- **All** — everyone with a resume: hackathon participants, lapsed members, judges.

The table pages 100 at a time; the ZIP works from the *filters*, not the visible page, so "Download all 4,812" does not need 4,812 ids in a URL. Checkboxes are for hand-picking a subset, which goes over `?ids=` (the first 200 ids count).

Switching view or search clears the selection and resets to page 1. A selection carried across views would put non-members into a members-only book with nobody noticing.

## Why files do not go through the RPC services

A JSON body would base64 the PDF, inflating it by a third, and a ZIP of thousands of them cannot be one message. Bytes move over plain HTTP routes on the Go service (`/files/...`); `ResumeService` carries metadata only. The browser still talks to mainweb: the Next route checks that the request came from the site's own pages and passes the session on, and Go resolves the caller from it.

## Limits

| Limit | Value | Where |
| --- | --- | --- |
| Per file | 2MB | `MaxResumeBytes` (`resumefiles/names.go`), and `MAX_RESUME_BYTES` in `lib/resume-file.ts` for the Next check |
| Uploads per person | 6/hour | `uploadLimit` |
| ZIPs per staff member | 10/hour | `ratelimit.TenPerHour` in `Book` |
| ZIP prefetch window | 8 | `prefetch` |
| Hand-picked ids in a ZIP | 200 | `maxBookIDs` |
| Table page | 100 (the API allows up to 200) | `PAGE_SIZE` |

The hourly limits are counted in Upstash Redis when the service has it configured, so they hold across Cloud Run instances, and per instance otherwise. The Go service runs without Redis today (`ci.yml` leaves the Upstash variables out on purpose), so each instance counts for itself.
2MB is a quality call now, not a storage one — a Word or LaTeX resume runs 100-500KB, and files needing more are scans, which read badly through an applicant tracker. Raising it is one constant plus the copy beside it.

There is no total-storage ceiling. Cloud Storage does not fill up, and blocking uploads to protect a bucket would be theatre. Watch `dsgt_resume_bytes_stored` and `dsgt_resumes_stored` on `/api/metrics` for the bill, not for a wall.

## What happens to an uploaded PDF

1. A request with no `Content-Length`, or one over 2MB, is refused before the body is read. So is a body that turns out longer than 2MB.
2. Rejected unless the first five bytes are `%PDF-`. The extension is not evidence.
3. The file is parsed with pdfcpu (`readable` in `resumefiles/names.go`: `api.Validate` in relaxed mode, with a stateless configuration, so nothing is read from or written to disk). A truncated file, a file that is well framed but corrupt, and anything else pdfcpu cannot read is refused with 400 "That PDF could not be read. Try exporting it again, or print it to a new PDF.", rather than reaching a sponsor broken. The refusal comes before the bucket is touched, so the member's earlier resume stays as it was. Relaxed mode tolerates the quirks real exporters leave, as pdf-lib did when the Next route loaded the file. It validates only; it does not rewrite the file.

Every attempt counts toward the 6 uploads an hour, refused ones included: the limit is taken before the body is read.

The file is stored as uploaded. The earlier pdf-lib re-save (5-15% off a text resume) did not come across, so the response's `originalBytes` always equals `sizeBytes`. Embedded images are untouched either way.

## Access

- A member can read and delete their own resume, nobody else's.
- Staff (an unexpired `super_admin`, `admin` or `moderator` row; volunteers and the bug tester are not staff) can read any resume and build books. Anyone else asking for another person's resume, or for the book, gets 404, the same answer as for a resume that does not exist.
- `/api/resume/me` resolves to the caller, so the settings page never puts a user id in its markup.
- Writes must come from the site's own pages: the Next upload route answers 403 to a cross-origin request, because the body is raw bytes and a cross-origin form could otherwise carry a valid PDF with the Lax cookie. The book route answers 403 to a navigation from another site (`Sec-Fetch-Site`), which would start the multi-GB stream.
- Single PDFs are **proxied**, not redirected to a signed URL: a redirect off-origin takes the response out of `frame-src 'self'` and out of the auth check. Both PDF and ZIP responses are `private, no-store` and `nosniff`.
- Download and ZIP entry names come from the name on file, never the uploaded filename, which is attacker-controlled text heading for a `Content-Disposition` header and for a path inside an archive thousands of people will extract.

## CSP

Previews are same-origin `<iframe>`s, which needs `'self'` in `frame-src` (`sites/mainweb/next.config.mjs`). It was missing before this feature — the policy is now enforced in production (`CSP_ENFORCE=true`), so a missing `frame-src` entry blanks every same-origin frame.

## Known ceiling

A full 5000-resume ZIP is ~1.5 GB, through two Cloud Run requests: mainweb's, to the browser, and Go's, to mainweb. Streaming keeps memory flat in both, but each request still has to finish inside its timeout: 300s on the Go service (`--timeout` in the `Deploy the service` step of `ci.yml`) and Cloud Run's default on mainweb. At ~20MB/s to the client that is around 75 seconds, so it fits — with less headroom as the archive grows.

When it stops fitting, the fix is a job that builds the ZIP into the bucket and hands back a signed URL, not a bigger timeout. `runConfig.timeoutSeconds` in `apphosting.yaml` and `--timeout` on the Go service buy time in the meantime.

## Deploying

`member_resume` comes from the baseline migration, and `deploy-backend` runs `queryctl migrate up` before each Go deploy ([Deployment](./operations/deployment.md#go-backend--cloud-run)). The Go service needs `RESUME_BUCKET` and `query-backend@`'s `roles/storage.objectAdmin` on the bucket; both are already in place in `dsgt-website`.
