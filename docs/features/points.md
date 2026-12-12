# Hackathon points and the store

Points are a hackathon feature, not a club one. A hacker earns points by checking in to weekend events, staff can add or remove points by hand, and hackers spend them at a physical store table run from the portal. Hackers read their balance and a leaderboard. Door volunteers run sales. Admins build the catalog and void mistakes.

Club event attendance is separate and carries no points: see [Club events](./events.md). Hackathon editions, registration and weekend events are in [Hackathons](./hackathons.md).

## There is no balance column

A balance is always computed from rows that explain it (tables in `sites/backend/db/migrations/00001_baseline.sql`, sums in `sites/backend/internal/points/balances.go` and `points.go`):

```
earned    = sum(hackathon_event_attendee.points_awarded) + sum(hackathon_point_adjustment.delta)
spent     = sum(hackathon_store_purchase.total) where voided_at is null
available = max(0, earned - spent)
```

Undoing a check-in or voiding a sale needs no second write to correct a running total. `ReadBalance` does this for one person, `BalancesFor` for a whole edition in one grouped query, and `ReadLedger` returns the rows themselves.

An attendee row copies the event's `points` at the moment of check-in into `points_awarded`, so editing an event later does not rewrite what people earned. Older rows with null count as zero.

## Earning by code

Staff show an event's six character code on a screen. A hacker enters it on their hackathon page (or `/hackathons/[id]/checkin`).

```mermaid
flowchart TD
  A["Hacker enters 6 character code<br/>PointsService.MyCheckIn"] --> B{"Rate limit<br/>10 tries, refill 1 per 10s"}
  B -- over --> X1["resource_exhausted"]
  B -- ok --> B2{"Code well formed?"}
  B2 -- no --> X4["invalid_argument"]
  B2 -- yes --> B3{"Registered for this hackathon?"}
  B3 -- no --> X5["not_found"]
  B3 -- yes --> C{"Registration is checked_in?"}
  C -- no --> X2["permission_denied"]
  C -- yes --> D{"Event found, self check-in on,<br/>inside window?"}
  D -- no --> X3["not_found or permission_denied"]
  D -- yes --> E["RecordEventAttendance<br/>locks participant row"]
  E --> F{"Overlaps another event,<br/>or under 30 min since last?"}
  F -- yes --> G["Refuse, write hackathon_check_in_flag<br/>on the pool after rollback"]
  F -- no --> H["Insert attendee row<br/>points_awarded copied from event"]
```

| Rule | Value | Where |
| --- | --- | --- |
| Code alphabet | `ABCDEFGHJKMNPQRSTUVWXYZ23456789` (no 0, 1, I, L, O) | `CodeAlphabet` in `sites/backend/internal/points/codes.go` |
| Code length | 6. Input is uppercased and spaces and dashes are stripped | `NormalizeCode` |
| Window | Opens 15 minutes before start, closes at end time | `selfCheckInLead`, `SelfCheckInWindow` |
| Gap between events | 30 minutes | `GapBetweenEvents` in `attendance.go` |
| Who | `rpc.RequireNotBanned`, and registration status `checked_in` (badge scanned at the desk) | `PointsService.MyCheckIn` |
| Event needs | `selfCheckIn` true and a `checkInCode` | `hackathon_event` columns |

Meals are exempt from the overlap and gap rules, and a meal does not block other events either. The rest of the rule: an event that overlaps one the person already attended in time is refused (`overlap`); any other event within 30 minutes of their last check-in is refused (`too_soon`) with a message that says how many minutes remain. Staff are told to remove the earlier check-in first if it was a mistake.

Codes are issued by staff through `HackathonCheckInService` (`sites/backend/internal/rpc/hackathoncheckin/events.go`): `CreateEvent` and `UpdateEvent` assign one automatically when `selfCheckIn` is on, `GenerateEventCheckInCode` and `ClearEventCheckInCode` (admin) rotate or remove it, and `GetEventCheckInCode` (scanner) reads it. `AssignCode` (`internal/points/codes.go`) retries up to 5 times on a collision, since codes are unique per hackathon among non-null values.

### Other ways to be checked in

Staff check people in without a code through the scanner-gated methods of `HackathonCheckInService` (`sites/backend/internal/rpc/hackathoncheckin/hackathoncheckin.go`). `ScanParticipantPass` records method `scan`. `Admit` and `ManualEventCheckIn` record `manual`. All call the same `RecordEventAttendance`, so the overlap and gap rules apply to them too. All three refuse an event that has already ended; `ManualEventCheckIn`'s message says to credit the person with a points adjustment instead.

A pass scan and `Admit` also do the registration-desk job: the first scan moves an `approved` participant to `checked_in` in the same transaction as the attendance row. That status is what later unlocks codes, the store and project submission. Each attendee row stores the `method` and `checked_in_by_id`.

### Rule-break flags

A refused check-in rolls its transaction back, so the attempt is written afterwards, outside it, by `checkin.FlaggingRuleBreaks` (`sites/backend/internal/checkin/flags.go`). Rows go to `hackathon_check_in_flag`, deduplicated on `(participant, event, conflict event)` with an `attempts` counter. A dismissed flag stays dismissed but keeps counting. Flags are for organisers and judging: they reach staff through `JudgingAdminService.ListEntries` and `JudgingResultsService.List`, judges see only a boolean, and hackers never see them. Writing the flag is best effort; a failure is logged and the person at the door still gets the normal refusal. Admins clear flags with `JudgingAdminService.DismissCheckInFlag`. See [Judging setup](../judging/setup.md) and [Judging day](../judging/judging-day.md).

## Methods

`PointsService` (`packages/contract/proto/query/v1/points.proto`, handlers in `sites/backend/internal/rpc/points/`). The method name carries the group: `My*`, `Admin*` and `Store*`.

### Hacker (`My*`, `me.go`)

All take a `hackathonId`. A hacker must have a participant row, and for reads must be `approved` or `checked_in` ("Points open once your registration is accepted.").

| Method | Gate | Returns |
| --- | --- | --- |
| `MySummary` | signed in | `balance`, `checkedIn`, events earned, staff adjustments with reasons, purchases |
| `MyLeaderboard` | signed in | Top `limit` (1 to 100, default 10) with the caller's own rank. Names shown as "First L." Only `checked_in` participants rank, ties share a rank |
| `MyStore` | signed in | Store status (`catalogVisible`, `open`, `location`) and, when the hacker is checked in and the catalog is visible, items with `soldOut` and `pointsShort` |
| `MyCheckIn` | not banned | Redeem an event code. See above |

Staff names and void reasons are not sent to hackers.

### Staff (`Admin*`, `admin.go`)

| Method | Gate | Notes |
| --- | --- | --- |
| `AdminAdjust` | admin | `delta` from -1000 to 1000, not 0, with a `reason` of 1 to 300 characters that the hacker can see. Row-locks the participant. Audit `points.adjust` (`warn` when negative) |
| `AdminLedger` | admin | Everything behind one person's balance, with who acted |
| `AdminLeaderboard` | admin | Full board with full names, email, earned, spent and available |
| `AdminAttendance` | admin | Per event: total, by scan, by code, by manual, points paid out. Events with nobody still get a row |

### Store (`Store*`, `store.go`)

| Method | Gate | Notes |
| --- | --- | --- |
| `StoreSettings` / `StoreUpdateSettings` | admin | `catalogVisible` and `open` are separate, so the catalog can go up the night before while the table opens later. `location` up to 240 characters |
| `StoreItems` | scanner | Catalog. `includeArchived` optional |
| `StoreCreateItem` / `StoreUpdateItem` | admin | Name 120, description 2000, price and stock whole numbers up to 100000, display order up to 10000. `stock: null` means not counted, and `soldOut` is then a manual switch. `StoreUpdateItem` takes the `revision` it opened and returns `already_exists` if someone else saved first |
| `StoreDeleteItem` | admin | Refused once the item is on any purchase. Archive it instead |
| `StoreSearchParticipants` | scanner | Name or email, `approved` and `checked_in` only |
| `StoreLookupParticipant` | scanner | By participant id (the pass QR), with balance |
| `StorePurchase` | scanner | One sale. See below |
| `StoreVoidPurchase` | admin | Reason 1 to 300, optional `restock`. Keeps the row, marks it voided, gives the points back. Voiding twice changes nothing. Audit `points.store.voidPurchase` |
| `StorePurchases` | scanner | Sales log, optionally for one participant. Max 100 per page |

### A sale

`StorePurchase` runs in one transaction. It locks the participant row first, then the item, so two stations cannot overspend one balance or sell the last item twice.

- `purchaseId` (a UUID made by the station's browser) is the idempotency key. A retry with the same id and the same buyer, item, quantity and price returns the existing sale with `replayed: true`. The same id for a different sale returns `already_exists`.
- The buyer must be `checked_in`.
- `unitPrice` is the price the station showed. If the item changed since, the sale fails with the new price so the buyer sees the new total.
- `quantity` is 1 to 20. Stock is checked with `CanSupply`; tracked stock is decremented and the item `revision` bumped.
- `total` must not exceed `available`.
- The purchase row copies the buyer name, item name and prices, so history survives deleted items and renamed people.

## Pages

| Route | What |
| --- | --- |
| `/hackathons/[id]` | Hacker tabs; the points tab is `components/hackathon/points/PointsTab.tsx`, with `CheckInCodeForm.tsx` |
| `/hackathons/[id]/checkin` | Code entry page that event posters link to |
| `/admin/hackathons/[id]` | Admin tab group in `components/admin/hackathons/points/` (`PointsAdminTab`, `StoreTab`, `SaleStation`, `StoreItems`, `StorePurchases`, `StoreSettings`, `PointsLedger`, `ManualCheckIn`, `EventCheckInControls`) |
| `/scan` | Door desk for volunteers |

## Data

| Table | Purpose |
| --- | --- |
| `hackathon_event_attendee` | Check-in per `(event, participant)`, unique. `points_awarded`, `method`, `checked_in_by_id` |
| `hackathon_point_adjustment` | Manual delta with reason and actor |
| `hackathon_store_item` | Catalog: `price`, `stock`, `sold_out`, `archived`, `display_order`, `revision` |
| `hackathon_store_purchase` | Sale: copied names and prices, `stock_tracked`, `voided_at`, `void_reason`, `restocked` |
| `hackathon_check_in_flag` | Refused check-ins for organisers |

Store visibility lives on the edition: `hackathon.store_catalog_visible`, `store_open`, `store_location`.

## Code and tests

| What | Where |
| --- | --- |
| Service | `packages/contract/proto/query/v1/points.proto`, `sites/backend/internal/rpc/points/` |
| Rules and math | `sites/backend/internal/points/` (`attendance.go`, `balances.go`, `codes.go`, `points.go`) |
| Flags | `sites/backend/internal/checkin/flags.go` |
| SQL | `sites/backend/db/queries/points.sql`, `points_rpc.sql`, `checkin.sql` |
| Schema | `sites/backend/db/migrations/00001_baseline.sql` |
| Tests | `sites/backend/internal/points/` (`points_test.go`, `attendance_test.go`, `balances_test.go`), `sites/backend/internal/rpc/points/` (`me_test.go`, `sale_test.go`, `catalog_test.go`, `admin_test.go`), `sites/backend/internal/checkin/` (`flags_test.go`, `flags_read_test.go`), `sites/mainweb/components/admin/hackathons/points/pass.test.ts`, `components/hackathon/points/format.test.ts` |
