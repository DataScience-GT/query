package intake

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// There is no worker. The organiser's overview calls IfDue, which starts a run in
// the background at most every 15 minutes, so a poll never waits on GitHub and the
// next one sees the results.

const (
	githubAPI = "https://api.github.com"
	// runStale is how old a run is taken for stuck, and no longer blocks the next.
	runStale = 10 * time.Minute
)

// RepoChecker runs the late-push check for the editions this process serves. It
// holds the two bits of state a run needs between calls: which editions are running,
// so two never overlap, and when each was last asked, so a poll costs nothing most
// of the time.
type RepoChecker struct {
	db judging.DB
	// token is a GitHub token, "" for none; without one GitHub allows 60 requests
	// an hour, which is one small edition.
	token string
	// api is GitHub's address; a test points it at its own server.
	api string
	// parallel is how many projects are looked at at once.
	parallel int

	mu       sync.Mutex
	running  map[string]*time.Time
	throttle map[string]time.Time
}

// NewRepoChecker is a checker that reads GitHub with the token.
func NewRepoChecker(db judging.DB, token string) *RepoChecker {
	return &RepoChecker{
		db: db, token: token, api: githubAPI, parallel: maxInFlight,
		running: map[string]*time.Time{}, throttle: map[string]time.Time{},
	}
}

// HasToken reports whether requests carry a GitHub token.
func (c *RepoChecker) HasToken() bool { return c.token != "" }

// Running reports whether a run for the edition is going in this process.
func (c *RepoChecker) Running(hackathonID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.live(hackathonID)
}

// live is Running, with the lock held.
func (c *RepoChecker) live(hackathonID string) bool {
	at := c.running[hackathonID]
	return at != nil && time.Since(*at) < runStale
}

// Run checks every project of the edition, five repos at a time. When GitHub's rate
// limit runs out the rest are recorded as an error (unless they already carry a
// decision) and the next run picks them up. It does nothing while the edition is
// running already, and logs rather than returns a failure: nothing awaits a
// background run, so the log is the only record, and the next run starts afresh.
func (c *RepoChecker) Run(ctx context.Context, hackathonID string, now time.Time) {
	mine := new(time.Now())
	c.mu.Lock()
	if c.live(hackathonID) {
		c.mu.Unlock()
		return
	}
	c.running[hackathonID] = mine
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.running[hackathonID] == mine {
			delete(c.running, hackathonID)
		}
		c.mu.Unlock()
	}()

	if err := c.run(ctx, hackathonID, jstime.Millis(now)); err != nil {
		slog.Error("judging repo check failed", "hackathonId", hackathonID, "err", err)
	}
}

func (c *RepoChecker) run(ctx context.Context, hackathonID string, now time.Time) error {
	q := dbq.New(c.db)
	grace, err := q.IntakeRepoGrace(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	deadline, err := SubmissionDeadline(ctx, c.db, hackathonID)
	if err != nil {
		return err
	}
	entries, err := q.IntakeRepoCheckEntries(ctx, hackathonID)
	if err != nil {
		return err
	}
	checks, err := q.IntakeRepoChecks(ctx, hackathonID)
	if err != nil {
		return err
	}
	before := make(map[string]dbq.JudgingRepoCheck, len(checks))
	for _, check := range checks {
		before[check.EntryID] = check
	}

	// A removed project is looked at only if it was disqualified here, to see whether
	// it was pushed to again. Longest unchecked first, so with a small rate limit the
	// tail still gets its turn over successive runs.
	todo := slices.DeleteFunc(entries, func(e dbq.IntakeRepoCheckEntriesRow) bool {
		return e.DeletedAt != nil && before[e.ID].Decision != DecisionDisqualified
	})
	slices.SortStableFunc(todo, func(a, b dbq.IntakeRepoCheckEntriesRow) int {
		return cmp.Compare(before[a.ID].CheckedAt.UnixMilli(), before[b.ID].CheckedAt.UnixMilli())
	})

	client := &githubClient{http: http.DefaultClient, base: c.api, token: c.token}
	group, gctx := errgroup.WithContext(ctx)
	group.SetLimit(c.parallel)
	for _, entry := range todo {
		if gctx.Err() != nil {
			break
		}
		group.Go(func() error {
			found := client.checkEntry(gctx, reposOfEntry(entry.GithubUrl, entry.DemoLinks), deadline, grace)
			return c.save(gctx, hackathonID, entry.ID, found, grace, now)
		})
	}
	return group.Wait()
}

// SubmissionDeadline is when the edition's submissions close: 36 hours after hacking
// begins, or after the event does when no hacking time is set.
func SubmissionDeadline(ctx context.Context, db dbq.DBTX, hackathonID string) (time.Time, error) {
	base, err := dbq.New(db).IntakeHackathonBase(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, rpc.Refuse(connect.CodeNotFound, "Hackathon not found.")
	}
	return jstime.Millis(base).Add(submissionWindow), err
}

// save stores what a run found for one project. It runs under the edition lock the
// decision procedures take, and against the row and the grace as they are now: an
// organiser may have decided, or changed the grace, while GitHub answered.
func (c *RepoChecker) save(ctx context.Context, hackathonID, entryID string, found repoFound, fallbackGrace int32, now time.Time) error {
	return pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
		if _, err := LockEdition(ctx, tx, hackathonID); err != nil {
			return err
		}
		q := dbq.New(tx)
		grace, err := q.IntakeRepoGrace(ctx, hackathonID)
		if errors.Is(err, pgx.ErrNoRows) {
			grace, err = fallbackGrace, nil
		}
		if err != nil {
			return err
		}
		deadline, err := SubmissionDeadline(ctx, tx, hackathonID)
		if err != nil {
			return err
		}
		result := settle(found, deadline, grace)

		var existing *checkState
		current, err := q.IntakeRepoCheckByEntry(ctx, entryID)
		if err == nil {
			existing = new(stateOf(current))
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		row := nextCheck(existing, result, now)
		if row == nil {
			return nil
		}
		params, err := row.params(entryID, hackathonID)
		if err != nil {
			return err
		}
		return q.IntakeRepoCheckUpsert(ctx, params)
	})
}

// IfDue starts a run in the background unless one was started less than 15 minutes
// ago, here or on another instance (the claim on the config row), the switch is off,
// or judging is not open. It returns once the run is under way, with a channel that
// closes when it ends (nil when none started); callers on a read do not wait for it.
// It never fails: a problem is logged.
func (c *RepoChecker) IfDue(ctx context.Context, hackathonID string, now time.Time) <-chan struct{} {
	now = jstime.Millis(now)
	c.mu.Lock()
	last, asked := c.throttle[hackathonID]
	if asked && now.Sub(last) < RepoCheckEvery {
		c.mu.Unlock()
		return nil
	}
	c.throttle[hackathonID] = now
	c.mu.Unlock()

	claimed, err := dbq.New(c.db).IntakeRepoCheckClaim(ctx, dbq.IntakeRepoCheckClaimParams{Now: now, HackathonID: hackathonID, Before: now.Add(-RepoCheckEvery)})
	if err != nil {
		slog.Error("judging repo check failed", "hackathonId", hackathonID, "err", err)
		return nil
	}
	if claimed == 0 {
		return nil
	}
	return c.background(ctx, hackathonID, now)
}

// background runs the check beyond the request that asked for it.
func (c *RepoChecker) background(ctx context.Context, hackathonID string, now time.Time) <-chan struct{} {
	done := make(chan struct{})
	ctx = context.WithoutCancel(ctx)
	go func() {
		defer close(done)
		c.Run(ctx, hackathonID, now)
	}()
	return done
}

// StartNow runs the check at once, on an organiser's say-so. started is false when a
// run is going already. The channel closes when the run ends; the caller may stop
// waiting for it, as every project is saved as it is done, so what finished by then
// is kept and the run carries on for the rest.
func (c *RepoChecker) StartNow(ctx context.Context, hackathonID string, now time.Time) (done <-chan struct{}, started bool, err error) {
	now = jstime.Millis(now)
	if _, err := judging.AssertHackathonExists(ctx, c.db, hackathonID); err != nil {
		return nil, false, err
	}
	if _, err := judging.EnsureConfig(ctx, c.db, hackathonID); err != nil {
		return nil, false, err
	}
	if c.Running(hackathonID) {
		return nil, false, nil
	}
	if err := dbq.New(c.db).IntakeRepoCheckStamp(ctx, dbq.IntakeRepoCheckStampParams{Now: now, HackathonID: hackathonID}); err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	c.throttle[hackathonID] = now
	c.mu.Unlock()
	return c.background(ctx, hackathonID, now), true, nil
}

// Configure turns the check on or off, or sets the grace (nil leaves a setting as it
// is). Either makes the next poll run it.
func (c *RepoChecker) Configure(ctx context.Context, hackathonID string, enabled *bool, graceMinutes *int32, now time.Time) error {
	now = jstime.Millis(now)
	if _, err := judging.AssertHackathonExists(ctx, c.db, hackathonID); err != nil {
		return err
	}
	if _, err := judging.EnsureConfig(ctx, c.db, hackathonID); err != nil {
		return err
	}
	// Under the edition lock, as a run's saves are: a run in flight then settles what
	// it found against the new grace, not the old one.
	err := pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
		if _, err := LockEdition(ctx, tx, hackathonID); err != nil {
			return err
		}
		q := dbq.New(tx)
		if graceMinutes != nil {
			if err := q.IntakeRepoChecksDropPending(ctx, hackathonID); err != nil {
				return err
			}
		}
		return q.IntakeRepoCheckConfigure(ctx, dbq.IntakeRepoCheckConfigureParams{Enabled: enabled, GraceMinutes: graceMinutes, Now: now, HackathonID: hackathonID})
	})
	if err == nil {
		// The throttle here would otherwise hold a new setting back for up to 15 minutes.
		c.mu.Lock()
		delete(c.throttle, hackathonID)
		c.mu.Unlock()
	}
	return err
}

// ---------------------------------------------------------------------------
// An organiser's decision

// LockEntry takes the lock of the entry's edition and reads the entry again under
// it, so the checks see it as it stands.
func LockEntry(ctx context.Context, db dbq.DBTX, entryID string) (dbq.JudgingEntry, error) {
	q := dbq.New(db)
	gone := rpc.Refuse(connect.CodeNotFound, "That project is gone. Refresh the list.")
	hackathonID, err := q.IntakeEntryHackathon(ctx, entryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.JudgingEntry{}, gone
	}
	if err != nil {
		return dbq.JudgingEntry{}, err
	}
	if _, err := LockEdition(ctx, db, hackathonID); err != nil {
		return dbq.JudgingEntry{}, err
	}
	entry, err := q.IntakeEntry(ctx, entryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.JudgingEntry{}, gone
	}
	return entry, err
}

// RestoreLockedEntry puts a removed project back into judging. It is refused for a
// portal submission its team's withdrawal or an organiser's pull took out of the
// gallery. The caller holds the entry's edition lock.
func RestoreLockedEntry(ctx context.Context, db dbq.DBTX, entry dbq.JudgingEntry, now time.Time) error {
	q := dbq.New(db)
	if entry.Source == "portal" && entry.SourceProjectID != nil {
		project, err := q.IntakeProjectStanding(ctx, *entry.SourceProjectID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && (project.WithdrawnByAdminAt != nil || project.Status == "draft") {
			return rpc.Refuse(connect.CodeFailedPrecondition, "This team's portal submission was withdrawn, so it cannot be judged. Ask the team to submit it again.")
		}
	}
	return q.IntakeEntryRestore(ctx, dbq.IntakeEntryRestoreParams{Now: jstime.Millis(now), ID: entry.ID})
}

// lockCheck is what a decision about one entry's repo check needs, under the edition
// lock.
func lockCheck(ctx context.Context, tx pgx.Tx, hackathonID, entryID string) (dbq.JudgingEntry, dbq.JudgingRepoCheck, error) {
	entry, err := LockEntry(ctx, tx, entryID)
	if err != nil {
		return entry, dbq.JudgingRepoCheck{}, err
	}
	if entry.HackathonID != hackathonID {
		return entry, dbq.JudgingRepoCheck{}, rpc.Refuse(connect.CodeNotFound, "That project is gone. Refresh the list.")
	}
	check, err := dbq.New(tx).IntakeRepoCheckByEntry(ctx, entryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return entry, check, rpc.Refuse(connect.CodeNotFound, "That project has not been checked yet.")
	}
	return entry, check, err
}

// noteOrNil is a note trimmed, nil when nothing is left: `note || null`.
func noteOrNil(note string) *string {
	if note = jstext.Trim(note); note != "" {
		return &note
	}
	return nil
}

// Decided is a decision on a flag. Entry is the project as it was before the
// decision; Removed is whether disqualifying took it out of judging.
type Decided struct {
	Entry   dbq.JudgingEntry
	Removed bool
}

// DecideRepoCheck confirms or clears a flag (decision is DecisionDisqualified or
// DecisionCleared). Disqualifying takes the project out of judging the way removing an
// entry does (its not-yet-started presentations stop counting and it leaves results
// and new assignments); clearing only closes the flag. The caller evicts the results
// cache when Removed.
func DecideRepoCheck(ctx context.Context, db judging.DB, hackathonID, entryID, decision, note, userID string, now time.Time) (Decided, error) {
	now = jstime.Millis(now)
	var decided Decided
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		entry, check, err := lockCheck(ctx, tx, hackathonID, entryID)
		if err != nil {
			return err
		}
		if check.Decision == DecisionDisqualified {
			return rpc.Refuse(connect.CodeFailedPrecondition, entry.Title+" is already disqualified. Reinstate it to change that.")
		}
		if decision == DecisionCleared && check.RemovedEntry {
			return rpc.Refuse(connect.CodeFailedPrecondition, entry.Title+" was taken out of judging by an earlier disqualification. Reinstate it instead.")
		}

		q := dbq.New(tx)
		removed := decision == DecisionDisqualified && entry.DeletedAt == nil
		if removed {
			if err := q.IntakeEntryRemove(ctx, dbq.IntakeEntryRemoveParams{Now: now, UserID: &userID, ID: entry.ID}); err != nil {
				return err
			}
		}
		params := dbq.IntakeRepoCheckDecideParams{
			Decision: decision, DecidedByID: &userID, DecidedAt: now, Note: noteOrNil(note),
			RemovedEntry: check.RemovedEntry || removed, RemovedDeletedAt: check.RemovedDeletedAt,
			EntryID: entry.ID, HackathonID: hackathonID,
		}
		if removed {
			params.RemovedDeletedAt = &now
		}
		decided = Decided{Entry: entry, Removed: removed}
		return q.IntakeRepoCheckDecide(ctx, params)
	})
	return decided, err
}

// ReinstateRepoCheck undoes a disqualification: the project comes back and the flag is
// cleared. It returns the project. The caller evicts the results cache.
func ReinstateRepoCheck(ctx context.Context, db judging.DB, hackathonID, entryID, note, userID string, now time.Time) (dbq.JudgingEntry, error) {
	now = jstime.Millis(now)
	var entry dbq.JudgingEntry
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var check dbq.JudgingRepoCheck
		var err error
		if entry, check, err = lockCheck(ctx, tx, hackathonID, entryID); err != nil {
			return err
		}
		if check.Decision != DecisionDisqualified && !check.RemovedEntry {
			return rpc.Refuse(connect.CodeFailedPrecondition, entry.Title+" is not disqualified.")
		}
		// Only the removal the disqualification made: an organiser who restored the
		// project and removed it again for another reason has that removal stand.
		if check.RemovedEntry && entry.DeletedAt != nil && check.RemovedDeletedAt != nil &&
			jstime.Millis(*entry.DeletedAt).Equal(jstime.Millis(*check.RemovedDeletedAt)) {
			if err := RestoreLockedEntry(ctx, tx, entry, now); err != nil {
				return err
			}
		}
		return dbq.New(tx).IntakeRepoCheckDecide(ctx, dbq.IntakeRepoCheckDecideParams{
			Decision: DecisionCleared, DecidedByID: &userID, DecidedAt: now, Note: noteOrNil(note),
			EntryID: entry.ID, HackathonID: hackathonID,
		})
	})
	return entry, err
}
