# Bootcamp materials

Each week of a bootcamp has one workshop row: a title, a materials ZIP, a solution ZIP and a recording link. Staff manage the rows at `/admin/bootcamp` and publish each one when it's ready. Members download from `/club/bootcamp`. Nobody else can download, including members who haven't added the bootcamp.

Sessions themselves are `event` rows with `kind` set to `bootcamp`, carrying `bootcamp_week` and `bootcamp_term`; see [Architecture](./architecture.md). A workshop row finds its session by `(term, week)`. There is no foreign key, so deleting a session never deletes the notebooks.

## Getting in

The bootcamp is a free optional add-on, chosen one semester at a time. An active member adds it on `/club/bootcamp` (`BootcampService.SetEnrolled`) or while joining (`MemberService.Join` with `bootcamp: true`); either way `member.bootcamp_term` holds the term, which is what every bootcamp read checks. Removing it (`SetEnrolled(false)`) only takes off the current semester. The rules are in [Membership](./features/membership.md#the-bootcamp-add-on).

The current semester comes from the date alone: spring from January 5 and fall from July 25. Staff can prepare the next one before it starts, by picking it under Term on `/admin/bootcamp` or by copying the last semester's weeks on `/admin/semester`; see [New semester](./new-semester.md).

## Where things are

| Piece | Path |
| --- | --- |
| Table (metadata only) | `apps/api/db/migrations/00001_baseline.sql` (`bootcamp_workshop`) |
| API | `BootcampService` in `packages/contract/proto/query/v1/bootcamp.proto`, handler `apps/api/internal/rpc/bootcamp/bootcamp.go`, SQL `apps/api/db/queries/bootcamp.sql` (`Workshops`, `AdminWorkshops`, `CreateWorkshop`, `UpdateWorkshop`, `UpsertSession`, `SetPublished`) |
| Copy last semester's weeks as drafts | `SemesterService.CopyBootcamp`, handler `apps/api/internal/rpc/semester/semester.go`, SQL `apps/api/db/queries/semester.sql` |
| Upload / serve / clear one ZIP | `apps/web/app/(portal)/api/bootcamp/materials/[workshopId]/[kind]/route.ts`, which forwards to Go's `/files/bootcamp/:workshopId/:kind` (`Files.Upload`, `Download` and `Clear` in `apps/api/internal/rpc/bootcamp/files.go`, mounted in `apps/api/cmd/server/routes_bootcamp.go`) |
| Delete a workshop | `apps/web/app/(portal)/api/bootcamp/materials/[workshopId]/route.ts`, forwarded to `Files.DeleteWorkshop` |
| ZIP rules (signature, cap, names) | `zipBody`, `uploadedFileName` and `downloadName` in `files.go` |
| Download rule | `canDownload` in `files.go` |
| Caller lookup | `Files.caller` in `files.go` (the session through `auth.Store`) |
| Bucket client | `apps/api/internal/rpc/bootcamp/gcs.go` |
| Member table / staff modal | `apps/web/components/portal/BootcampMaterialsTable.tsx`, `BootcampWorkshopModal.tsx` |

## Who can download a file

- Staff can download anything, drafts and past terms included.
- A member can download a **published** file when their `member.bootcamp_term` equals the **workshop's term**, not the current term. Someone who added the fall bootcamp keeps the fall notebooks in January. They don't get the spring ones.
- Everyone else gets **404, not 403**, so a guessed workshop id can't confirm that a draft exists.

Publishing is its own method (`SetPublished`), separate from saving. That keeps a row hidden until its uploads have landed, and a failed upload can't leave it visible.

## Session dates

The modal's date and room fields call `UpsertSession`, but only when the officer changed one of them. So saving a TBA workshop never touches an event. Term and week come from the workshop row, never from the clock, so editing a past cohort can't reach the current one.

- **Setting a date** creates the week's event, or reschedules the existing one. The QR code is minted on insert only, so printed signs keep working. The event's title is left alone on reschedule.
- **Clearing a date** clears `bootcamp_week` rather than deleting the event, because deleting an event destroys its check-ins. `bootcamp_term` stays, so the row is still a bootcamp row and does not appear on `/events`. Session lists skip it because it has no week.
- A workshop's **week is fixed** once it's created, because moving it would leave its session behind. To renumber a workshop, delete it and create it again.

## Storage

ZIPs live in `gs://dsgt-bootcamp` under `bootcamp/<workshopId>/<kind>.zip`. Postgres holds the object key, file name and size. Objects are keyed by the workshop id, which never changes. A key based on `(term, week)` would let one row's upload overwrite another row's file.

Uploads bypass Connect: the Next route forwards the raw body to Go, which streams it straight into the bucket with no base64 step (Connect's upload input caps at 2MB, so it could not carry a ZIP). The first four bytes are held until the ZIP signature checks out, and the stream stops at 20MB, counted from the bytes that arrive, which leaves headroom under Cloud Run's 32MiB request limit.

Downloads are proxied, never redirected to a signed URL, which would leave the origin and the auth check behind. The bucket keeps uniform bucket-level access and public access prevention **enforced**. The Go service's account (`query-backend@dsgt-website.iam.gserviceaccount.com`) has `roles/storage.objectAdmin` on it.

Credentials are Application Default Credentials. Locally, run `gcloud auth application-default login`. With `BOOTCAMP_BUCKET` unset, the file routes return 503.

## Known limitation

An upload and a removal of the same file can race, because the object write and the row update can't be one transaction. With a handful of officers, the impact is low.

## Legacy table

`bootcamp_material` (#390's per-event handouts) was dropped in November 2026 and is not in the goose baseline (`apps/api/db/migrations/00001_baseline.sql`); nothing had read or written it since `bootcamp_workshop` replaced it.
