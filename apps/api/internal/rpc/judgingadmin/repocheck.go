package judgingadmin

import (
	"context"
	"slices"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/intake"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
)

// The late-push check: its switch, the flags it raised and what an organiser decides
// about them. Nothing here is shown to hackers or on public results.

// runNowWait is how long RunRepoCheckNow waits for the run it started. Work left
// running after the response may be stalled, so it waits; every project is saved as it
// is done, so what finished by then is kept and the run carries on for the rest.
const runNowWait = 25 * time.Second

func evidenceView(e *intake.Evidence) *queryv1.JudgingAdminServiceRepoEvidence {
	if e == nil {
		return nil
	}
	out := &queryv1.JudgingAdminServiceRepoEvidence{}
	for _, c := range e.Commits {
		out.Commits = append(out.Commits, &queryv1.JudgingAdminServiceRepoCommit{Sha: c.SHA, Message: c.Message, Author: c.Author, CommittedAt: c.CommittedAt, Url: c.URL})
	}
	for _, p := range e.Pushes {
		out.Pushes = append(out.Pushes, &queryv1.JudgingAdminServiceRepoPush{At: p.At, Ref: p.Ref, Pusher: p.Pusher})
	}
	return out
}

// GetRepoCheck is the switch, the grace, the deadline and every project the check could
// not clear.
func (s *Service) GetRepoCheck(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceGetRepoCheckRequest]) (*connect.Response[queryv1.JudgingAdminServiceGetRepoCheckResponse], error) {
	id := req.Msg.HackathonId
	if _, err := judging.AssertHackathonExists(ctx, s.pool, id); err != nil {
		return nil, err
	}
	config, err := judging.EnsureConfig(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	deadline, err := intake.SubmissionDeadline(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	checks, err := dbq.New(s.pool).JudgingAdminRepoChecks(ctx, id)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingAdminServiceGetRepoCheckResponse{
		Enabled: config.RepoCheckEnabled, GraceMinutes: config.RepoCheckGraceMinutes, LastRunAt: rpc.TSPtr(config.RepoCheckLastRunAt),
		Running: s.checker.Running(id), JudgingOpen: config.State == judging.StateOpen,
		// Unauthenticated GitHub allows 60 requests an hour: one small edition.
		HasToken: s.checker.HasToken(), Deadline: rpc.TS(deadline), Checked: rpc.N32(len(checks)),
		Flagged: []*queryv1.JudgingAdminServiceRepoFlag{},
	}
	for _, c := range checks {
		if c.Outcome == "ok" {
			continue
		}
		flag := &queryv1.JudgingAdminServiceRepoFlag{
			EntryId: c.EntryID, Title: c.Title, Removed: rpc.TSPtr(c.Removed), RepoOwner: c.RepoOwner, RepoName: c.RepoName,
			Outcome: c.Outcome, PushedAt: rpc.TSPtr(c.PushedAt), Evidence: evidenceView(intake.DecodeEvidence(c.Evidence)),
			CheckedAt: rpc.TS(c.CheckedAt), Decision: c.Decision, DecidedAt: rpc.TSPtr(c.DecidedAt), Note: c.Note,
			RemovedEntry: c.RemovedEntry, LastOutcome: c.LastOutcome, Repos: []*queryv1.JudgingAdminServiceRepoPart{},
		}
		for _, part := range intake.DecodeRepos(c.Repos) {
			flag.Repos = append(flag.Repos, &queryv1.JudgingAdminServiceRepoPart{
				Owner: part.Owner, Repo: part.Repo, Outcome: part.Outcome, PushedAt: part.PushedAt, Evidence: evidenceView(part.Evidence),
			})
		}
		res.Flagged = append(res.Flagged, flag)
	}
	// What waits for a decision comes first.
	slices.SortStableFunc(res.Flagged, func(a, b *queryv1.JudgingAdminServiceRepoFlag) int {
		return pending(a) - pending(b)
	})
	return connect.NewResponse(res), nil
}

func pending(f *queryv1.JudgingAdminServiceRepoFlag) int {
	if f.Decision == intake.DecisionPending {
		return 0
	}
	return 1
}

// SetRepoCheck turns the check on or off, or sets the grace. Either makes the next poll
// run it.
func (s *Service) SetRepoCheck(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSetRepoCheckRequest]) (*connect.Response[queryv1.JudgingAdminServiceSetRepoCheckResponse], error) {
	m := req.Msg
	if m.Enabled == nil && m.GraceMinutes == nil {
		return nil, rpc.Invalid(rpc.Violation{Message: "Say what to change."})
	}
	if err := s.checker.Configure(ctx, m.HackathonId, m.Enabled, m.GraceMinutes, s.now()); err != nil {
		return nil, err
	}
	changed := map[string]any{}
	if m.Enabled != nil {
		changed["enabled"] = *m.Enabled
	}
	if m.GraceMinutes != nil {
		changed["graceMinutes"] = *m.GraceMinutes
	}
	s.record(ctx, "judging.repoCheck.configure", m.HackathonId, "", changed)
	return connect.NewResponse(&queryv1.JudgingAdminServiceSetRepoCheckResponse{Ok: true}), nil
}

// RunRepoCheckNow runs the check now, and waits for it up to 25 seconds.
func (s *Service) RunRepoCheckNow(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceRunRepoCheckNowRequest]) (*connect.Response[queryv1.JudgingAdminServiceRunRepoCheckNowResponse], error) {
	id := req.Msg.HackathonId
	done, started, err := s.checker.StartNow(ctx, id, s.now())
	if err != nil {
		return nil, err
	}
	if !started {
		return connect.NewResponse(&queryv1.JudgingAdminServiceRunRepoCheckNowResponse{}), nil
	}
	var finished bool
	select {
	case <-done:
		finished = true
	case <-time.After(runNowWait):
	case <-ctx.Done():
	}
	s.record(ctx, "judging.repoCheck.run", id, "", nil)
	return connect.NewResponse(&queryv1.JudgingAdminServiceRunRepoCheckNowResponse{Started: true, Finished: finished}), nil
}

// DecideRepoCheck confirms or clears a flag. Disqualifying takes the project out of
// judging the way RemoveEntry does (its not-yet-started presentations stop counting and
// it leaves results and new assignments); clearing only closes the flag.
func (s *Service) DecideRepoCheck(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceDecideRepoCheckRequest]) (*connect.Response[queryv1.JudgingAdminServiceDecideRepoCheckResponse], error) {
	m := req.Msg
	var form initiative.Form
	note := form.Optional("note", m.Note, 500)
	if err := form.Err(); err != nil {
		return nil, err
	}
	decided, err := intake.DecideRepoCheck(ctx, s.pool, m.HackathonId, m.EntryId, m.Decision, ptr.Deref(note), userID(ctx), s.now())
	if err != nil {
		return nil, err
	}

	if decided.Removed {
		evictResults(ctx, decided.Entry.HackathonID)
	}
	action, severity := "judging.repoCheck.clear", dbq.SecuritySeverityInfo
	if m.Decision == intake.DecisionDisqualified {
		action, severity = "judging.repoCheck.disqualify", dbq.SecuritySeverityWarn
	}
	s.record(ctx, action, decided.Entry.ID, severity, map[string]any{
		"hackathonId": decided.Entry.HackathonID, "removed": decided.Removed, "note": nonEmpty(note),
	})
	return connect.NewResponse(&queryv1.JudgingAdminServiceDecideRepoCheckResponse{Decision: m.Decision}), nil
}

// ReinstateRepoCheck undoes a disqualification: the project comes back (RestoreEntry)
// and the flag is cleared.
func (s *Service) ReinstateRepoCheck(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceReinstateRepoCheckRequest]) (*connect.Response[queryv1.JudgingAdminServiceReinstateRepoCheckResponse], error) {
	m := req.Msg
	var form initiative.Form
	note := form.Optional("note", m.Note, 500)
	if err := form.Err(); err != nil {
		return nil, err
	}
	entry, err := intake.ReinstateRepoCheck(ctx, s.pool, m.HackathonId, m.EntryId, ptr.Deref(note), userID(ctx), s.now())
	if err != nil {
		return nil, err
	}
	evictResults(ctx, entry.HackathonID)
	s.record(ctx, "judging.repoCheck.reinstate", entry.ID, dbq.SecuritySeverityWarn, map[string]any{"hackathonId": entry.HackathonID, "note": nonEmpty(note)})
	return connect.NewResponse(&queryv1.JudgingAdminServiceReinstateRepoCheckResponse{Decision: intake.DecisionCleared}), nil
}

// nonEmpty is a note as the audit row keeps it: null when there is none.
func nonEmpty(note *string) any {
	if note == nil || *note == "" {
		return nil
	}
	return *note
}
