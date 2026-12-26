# Load simulations

Results of full-size simulated events, for deciding how far to trust the [scheduler](./scheduler.md).

**The harness is not in this repository**, so these numbers cannot be reproduced from this checkout. They come from local runs in October 2026, before the backend moved from tRPC to Go.

## The method

A Playwright driver acted as the organiser and the judges against the real web app, with Postgres in Docker. Judge bots behaved like phones in a hall: they polled the desk, sent heartbeats, graded, walked out and sometimes never showed up.

## The scenario

300 projects, 63 tables, 60 judges. Each presentation was 2 minutes setup, 3 presenting and 2 teardown (a 7 minute slot), from 11am to 2pm.

## What the runs found

### Trimming tables to what judges can staff

Before trimming, a run graded 360 presentations and 48 had no judge: 63 tables need 63 judges in their seats, and 60 judges fill about 48 ([seat capacity](./scheduler.md#seat-capacity)).

Presentations without a judge:

| Projects | Before trimming | After trimming |
| --- | --- | --- |
| 300 | 48 | 0 |
| 500 | 129 | 0 |
| 1,200 | 360 | 120 |

At 1,200 projects, 120 still had no judge.

### A fixed run

With trimming, a run graded 410 of 420 presentations and none lacked a judge. The 10 misses were judge no-shows. Submit latency was p50 1.1 s and p95 2.2 s.

### Advice on real data

On real event data the preview used 44 rooms, left 27 out, and every presentation had a judge. The [advice](./adaptive.md#1-setup-advice) said:

- The four sponsor challenges decide when judging ends, and one more room each would finish about 50 minutes sooner.
- 27 tables would not be used with 60 judges.

`SuggestTiming` proposed a 180 minute window with 30 minutes spare.

### Walkout run

Six judges left at once. The next re-balance, 5 minutes later, moved all 22 of their upcoming presentations to judges who were present, and nothing else. There were 0 errors.

| Outcome | Presentations |
| --- | --- |
| Graded | 387 |
| Had a judge but no grade (no-shows, and presentations under way at the walkout) | 15 |
| No judge, because 54 judges could not cover 47 tables | 18 |

## Known follow-up

Re-balance does not move an unjudged presentation to a later slot, so it stays unjudged even when a judge would be free later.

## What backs this in the repo

These tests check the behaviour, not timing under load.

| Check | Path |
| --- | --- |
| Full event: 63 tables, 4 sponsors with 2 rooms each, 60 judges, 420 presentations. Uses 10 minute slots from 16:00 to 19:00, not the simulation's timing | `apps/api/internal/rpc/judgingschedule/fullevent_test.go` |
| Re-balance on reads, throttle, absent judges | `apps/api/internal/rpc/judgingschedule/rebalance_test.go`, `apps/api/internal/judging/schedule/rebalance_test.go` |
| Solver, judge assigner, advice | `solver_test.go`, `judges_test.go`, `advice_test.go` in `apps/api/internal/judging/schedule/` |
