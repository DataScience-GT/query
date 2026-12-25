# Hackathon points and the store

Hackers earn points by checking in to hackathon events, staff can add or remove points by hand, and hackers spend them at a store table. Club events carry no points: see [Club events](./events.md). Editions, registration and weekend events are in [Hackathons](./hackathons.md).

## Balance

No balance is stored. It is computed from rows (`apps/api/internal/points/balances.go` and `points.go`, tables in `apps/api/db/migrations/00001_baseline.sql`):

```
earned    = sum(hackathon_event_attendee.points_awarded) + sum(hackathon_point_adjustment.delta)
spent     = sum(hackathon_store_purchase.total) where voided_at is null
available = max(0, earned - spent)
```

Undoing a check-in or voiding a sale corrects the balance with no second write.

An attendee row copies the event's `points` into `points_awarded` at check-in, so editing an event later does not change what people already earned. A null counts as zero.

## Earning by event QR

Staff put an event's QR on a screen or poster. A hacker scans it with their phone camera, which opens `/hackathons/[id]/checkin?code=...` and checks them in. Nobody types a code.

```mermaid
flowchart TD
  A["Hacker scans the event QR<br/>PointsService.MyCheckIn"] --> B{"Rate limit<br/>10 tries, refill 1 per 10s"}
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
| Code alphabet | `ABCDEFGHJKMNPQRSTUVWXYZ23456789` (no 0, 1, I, L, O) | `CodeAlphabet` in `apps/api/internal/points/codes.go` |
| Code length | 6. Input is uppercased and spaces and dashes are stripped | `NormalizeCode` |
| Window | Opens 15 minutes before start, closes at end time | `selfCheckInLead`, `SelfCheckInWindow` |
| Gap between events | 30 minutes | `GapBetweenEvents` in `attendance.go` |
| Who | Not banned, and registration status `checked_in` (badge scanned at the desk) | `PointsService.MyCheckIn` |
| Event needs | `selfCheckIn` true and a `checkInCode` | `hackathon_event` columns |

The overlap and gap rules:

- An event that overlaps one the person already attended is refused (`overlap`).
- Any other event within 30 minutes of their last check-in is refused (`too_soon`). The hacker is told how many minutes remain. Staff are told to remove the earlier check-in first if it was a mistake.
- Meals are exempt, and a meal never blocks another event.

### Managing the QR

Admins use the Schedule tab of `/admin/hackathons/[id]`:

- Turning `selfCheckIn` on in `CreateEvent` or `UpdateEvent` assigns a code automatically.
- `GenerateEventCheckInCode` replaces the QR. The old one stops working at once. The door screen updates within 10 seconds; printed posters must be reprinted.
- `ClearEventCheckInCode` removes it.
- The door screen is `/admin/hackathons/[id]/events/[eventId]/code`.

These methods are in `apps/api/internal/rpc/hackathoncheckin/events.go`. `GetEventCheckInCode` is open to scanners. Codes are unique per hackathon, and `AssignCode` retries up to 5 times on a collision.

### Other ways to be checked in

Scanners check people in through `HackathonCheckInService`. A volunteer must be approved and checked in for that edition first:

| Method | Recorded as |
| --- | --- |
| `ScanParticipantPass` | `scan` |
| `Admit`, `ManualEventCheckIn` | `manual` |

The overlap and gap rules apply to all three, and all three refuse an event that has ended. To credit someone for an ended event, add a points adjustment.

A pass scan or `Admit` also does the registration desk's job: it moves an `approved` participant to `checked_in` in the same transaction. That status unlocks QR check-in, the store and project submission. Each attendee row stores `method` and `checked_in_by_id`.

### Rule-break flags

A refused check-in is rolled back, then recorded in `hackathon_check_in_flag` by `checkin.FlaggingRuleBreaks` (`apps/api/internal/checkin/flags.go`).

- One row per `(participant, event, conflict event)`, with an `attempts` counter. A dismissed flag stays dismissed but keeps counting.
- Staff see flags through `JudgingAdminService.ListEntries` and a count in `JudgingResultsService.List`. Judges see only a yes or no. Hackers never see them.
- If writing the flag fails, it is logged and the person still gets the normal refusal.
- Admins clear flags with `JudgingAdminService.DismissCheckInFlag`.

See [Judging setup](../judging/setup.md) and [Judging day](../judging/judging-day.md).

## Methods

`PointsService` (`packages/contract/proto/query/v1/points.proto`, handlers in `apps/api/internal/rpc/points/`).

### Hacker (`My*`, `me.go`)

All take a `hackathonId` and need a participant row. Reads need `approved` or `checked_in`.

| Method | Gate | Returns |
| --- | --- | --- |
| `MySummary` | signed in | `balance`, `checkedIn`, events earned, staff adjustments with reasons, purchases |
| `MyLeaderboard` | signed in | Top `limit` (1 to 100, default 10) and the caller's own rank. Names show as "First L.". Only `checked_in` participants rank, and ties share a rank |
| `MyStore` | signed in | `catalogVisible`, `open`, `location`, and, for a checked-in hacker when the catalog is visible, items with `soldOut` and `pointsShort` |
| `MyCheckIn` | signed in, not banned | Redeem an event code. See above |

Hackers never receive staff names or void reasons.

### Staff (`Admin*`, `admin.go`)

| Method | Gate | Notes |
| --- | --- | --- |
| `AdminAdjust` | admin | `delta` from -1000 to 1000, not 0. `reason` of 1 to 300 characters, which the hacker can see. Locks the participant row. Audit `points.adjust` (`warn` when negative) |
| `AdminLedger` | admin | Everything behind one balance, with who acted |
| `AdminLeaderboard` | admin | Full board with full names, email, earned, spent and available |
| `AdminAttendance` | admin | Per event: total, by scan, by code, by manual, points paid out. Events with nobody still get a row |

### Store (`Store*`, `store.go`)

| Method | Gate | Notes |
| --- | --- | --- |
| `StoreSettings`, `StoreUpdateSettings` | admin | `catalogVisible` and `open` are separate, so the catalog can go up before the table opens. `location` up to 240 characters |
| `StoreItems` | scanner | Catalog, `includeArchived` optional |
| `StoreCreateItem`, `StoreUpdateItem` | admin | Name up to 120, description up to 2000, price and stock up to 100000, display order up to 10000. `stock: null` means not counted, and `soldOut` is then a manual switch. An update sends the `revision` it opened and returns `already_exists` if someone saved or sold first |
| `StoreDeleteItem` | admin | Refused once the item is on a purchase. Archive it instead |
| `StoreSearchParticipants` | scanner | Name or email, `approved` and `checked_in` only |
| `StoreLookupParticipant` | scanner | By participant id (the pass QR), with balance |
| `StorePurchase` | scanner | One sale, see below |
| `StoreVoidPurchase` | admin | `reason` 1 to 300, optional `restock`. Marks the row voided and gives the points back. `restock` is refused if stock was not counted at the sale or is not now. Voiding twice changes nothing. Audit `points.store.voidPurchase` |
| `StorePurchases` | scanner | Sales log, optionally for one participant, 100 per page at most |

### A sale

`StorePurchase` is one transaction that locks the participant, then the item, so two stations cannot overspend a balance or sell the last item twice.

- `purchaseId` is a UUID made by the station's browser. Retrying the same sale returns the existing one with `replayed: true`. Reusing the id for a different sale returns `already_exists`.
- The buyer must be `checked_in`.
- `unitPrice` is the price the station showed. If the price changed since, the sale fails and reports the new price.
- `quantity` is 1 to 20. Counted stock is decremented.
- The total must not exceed the available balance.
- The purchase copies the buyer name, item name and price, so history survives deleted items and renamed people.

## Pages

| Route | What |
| --- | --- |
| `/hackathons/[id]` | Hacker tabs. Points tab: `components/hackathon/points/PointsTab.tsx` |
| `/hackathons/[id]/checkin` | Where an event QR lands. Checks in from the `code` in the link |
| `/admin/hackathons/[id]` | Points and store views (`components/admin/hackathons/points/`). Sales are made here |
| `/scan` | Check-in desk, volunteers included |

The sale methods accept volunteers, but volunteers cannot open `/admin`, so in the portal only admins can sell.

## Data

| Table | Purpose |
| --- | --- |
| `hackathon_event_attendee` | Check-in, unique per `(event, participant)`. `points_awarded`, `method`, `checked_in_by_id` |
| `hackathon_point_adjustment` | Manual change with reason and actor |
| `hackathon_store_item` | Catalog: `price`, `stock`, `sold_out`, `archived`, `display_order`, `revision` |
| `hackathon_store_purchase` | Sale: copied names and prices, `stock_tracked`, `voided_at`, `void_reason`, `restocked` |
| `hackathon_check_in_flag` | Refused check-ins |

Store visibility is on the edition: `hackathon.store_catalog_visible`, `store_open`, `store_location`.

## Code and tests

| What | Where |
| --- | --- |
| Service | `packages/contract/proto/query/v1/points.proto`, `apps/api/internal/rpc/points/` |
| Rules and math | `apps/api/internal/points/` |
| Flags | `apps/api/internal/checkin/flags.go` |
| SQL | `apps/api/db/queries/points.sql`, `points_rpc.sql`, `checkin.sql` |
| Tests | `apps/api/internal/points/`, `apps/api/internal/rpc/points/`, `apps/api/internal/checkin/`, `apps/web/components/admin/hackathons/points/__tests__/`, `apps/web/components/hackathon/points/__tests__/` |
