# Bootcamp materials

Each bootcamp week has one workshop row: a title, a materials ZIP, a solution ZIP and a recording link. Staff manage the rows at `/admin/bootcamp` and publish each one when it is ready. Members download from `/club/bootcamp`.

Sessions are `event` rows with `bootcamp_week` and `bootcamp_term` set ([Architecture](./architecture.md)). A workshop row finds its session by `(term, week)`. There is no foreign key, so deleting a session never deletes the notebooks.

## Fall and spring

Fall is the bootcamp taught in person: sessions with a room, check-in, and each week's files as officers publish them. Spring is the same weeks as recordings. Nothing is copied and officers do nothing.

- A spring member (`member.bootcamp_term` is `YYYY-spring`) reads the published workshops of the fall before: the same rows and the same files.
- Week 1 opens as spring starts, on January 5, and each later week seven days after the one before, at midnight Atlanta time. A week added late follows the same rule, and an open week stays open.
- Until a week opens, a spring member gets only its number, title and opening day. File names, sizes, files and the recording link stay on the server. A spring member never gets the fall session's date or room.
- A member who added the fall just before already has every week. Adding the spring is refused with "You already have every Fall 2026 week." Joining with the bootcamp ticked leaves their fall as it is.
- No week can be added to, or copied into, the running or next spring. Add it to the fall. Workshops filed under an older spring term still work for that term's members.
- Setting a fall week back to draft hides it from spring too.

## Getting in

The bootcamp is a free optional add-on, chosen one semester at a time. An active member adds it on `/club/bootcamp` (`BootcampService.SetEnrolled`) or while joining (`MemberService.Join` with `bootcamp: true`). Both set `member.bootcamp_term`, which every bootcamp read checks. `SetEnrolled(false)` only takes off the current semester. Rules: [Membership](./features/membership.md#the-bootcamp-add-on).

Staff can prepare the next fall before it starts: pick it under **Term** on `/admin/bootcamp`, or copy the last semester's weeks on `/admin/semester` ([New semester](./new-semester.md)).

## Who can download a file

- Staff can download anything, drafts and past terms included.
- A member can download a **published** file when their `member.bootcamp_term` equals the **workshop's** term, not the current term. A member who added the fall bootcamp keeps the fall notebooks in January.
- A spring member can also download a published file of the fall before, once its week has opened.
- Every other signed-in user gets **404, not 403**, so a guessed workshop id cannot confirm that a draft exists. A signed-out request gets 401.

Publishing is its own method (`SetPublished`), separate from saving. A new row stays hidden while its files upload, and a failed upload cannot leave it visible.

## Session dates

The modal's date and room fields call `UpsertSession` only when the officer changed one of them, so saving a TBA workshop never touches an event. Term and week come from the workshop row, never from the clock, so editing a past cohort cannot reach the current one.

- **Setting a date** creates the week's event, or reschedules the existing one. The QR code is set on insert only, so printed signs keep working. A reschedule leaves the event's title alone.
- **Clearing a date** clears `bootcamp_week` and keeps the event, because deleting an event destroys its check-ins. `bootcamp_term` stays, so the row does not appear on `/events`. Session lists skip it because it has no week.
- A workshop's **week is fixed** once created, because moving it would leave its session behind. To renumber a workshop, delete it and create it again.

## Storage

- ZIPs live in `gs://dsgt-bootcamp` under `bootcamp/<workshopId>/<kind>.zip`, where `<kind>` is `materials` or `solution`. Postgres holds the object key, file name and size.
- Keys use the workshop id, which never changes. A key built from `(term, week)` would let one row's upload overwrite another row's file.
- Each ZIP is at most 20MB, which leaves headroom under Cloud Run's 32MiB request limit.
- Each user gets 30 file requests an hour (upload, download and clear together) and 10 workshop deletes an hour.

Uploads skip Connect. The Next route forwards the raw body to Go, which checks the ZIP signature (first four bytes) and counts the bytes as they arrive. Go writes to the bucket only after the whole body passes, so a failed upload leaves the previous file in place.

Downloads are proxied through Go. Never redirect to a signed URL, which skips the auth check. The bucket keeps uniform bucket-level access and public access prevention **enforced**. The Go service's account (`query-backend@dsgt-website.iam.gserviceaccount.com`) has `roles/storage.objectAdmin` on it.

Credentials are Application Default Credentials. Locally, run `gcloud auth application-default login`. With `BOOTCAMP_BUCKET` unset, the file routes return 503.

## Where things are

| Piece | Path |
| --- | --- |
| Table (metadata only) | `bootcamp_workshop`, in `apps/api/db/migrations/00001_baseline.sql` |
| API | `BootcampService` in `packages/contract/proto/query/v1/bootcamp.proto`, handler `apps/api/internal/rpc/bootcamp/bootcamp.go`, SQL `apps/api/db/queries/bootcamp.sql` (`WorkshopsForTerm`, `CreateWorkshop`, `UpdateWorkshop`, `UpsertBootcampSession`, `SetPublished`) |
| Which fall a spring reads, and when a week opens | `MaterialTerm` and `WeekOpens` in `apps/api/internal/membership/terms.go`. In the browser, `recordingsFrom` in `apps/web/lib/public-events.ts` |
| Copy last semester's weeks into a fall, as drafts | `SemesterService.CopyBootcamp`, handler `apps/api/internal/rpc/semester/semester.go`, SQL `apps/api/db/queries/semester.sql` |
| Upload, serve or clear one ZIP | `apps/web/app/(portal)/api/bootcamp/materials/[workshopId]/[kind]/route.ts`, forwarded to Go's `/files/bootcamp/:workshopId/:kind` (`Files.Upload`, `Download` and `Clear` in `apps/api/internal/rpc/bootcamp/files.go`, mounted in `apps/api/cmd/server/routes_bootcamp.go`) |
| Delete a workshop | `apps/web/app/(portal)/api/bootcamp/materials/[workshopId]/route.ts`, forwarded to `Files.DeleteWorkshop` |
| ZIP rules (signature, cap, names) | `zipBody`, `uploadedFileName` and `downloadName` in `files.go` |
| Download rule | `canDownload` in `files.go` |
| Caller lookup | `Files.caller` in `files.go` (the session through `auth.Store`) |
| Bucket client | `apps/api/internal/rpc/bootcamp/gcs.go` |
| Member table and staff modal | `apps/web/components/portal/BootcampMaterialsTable.tsx`, `BootcampWorkshopModal.tsx` |

## Known limitation

An upload and a removal of the same file can race, because the object write and the row update are not one transaction.
