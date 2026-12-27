package team

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// checkSubmission is what the schema cannot say of a submission: the name is
// trimmed before its length is checked, and a link is empty or a URL. It returns
// the trimmed name.
func checkSubmission(m *queryv1.TeamServiceSubmitProjectRequest) (string, error) {
	var bad []rpc.Violation
	name := jstext.Trim(m.Name)
	switch n := utf8.RuneCountInString(name); {
	case n < 1:
		bad = append(bad, rpc.Violation{Field: "name", Message: "Project name is required"})
	case n > 120:
		bad = append(bad, rpc.Violation{Field: "name", Message: "Project name must be 120 characters or fewer"})
	}
	for _, l := range []struct {
		field string
		url   *string
	}{{"github_url", m.GithubUrl}, {"demo_url", m.DemoUrl}, {"video_url", m.VideoUrl}} {
		if l.url != nil && *l.url != "" {
			// Shown to everyone as a link, so only a web link may be stored.
			if protocol, ok := jstext.URLProtocol(*l.url); !ok || (protocol != "http:" && protocol != "https:") {
				bad = append(bad, rpc.Violation{Field: l.field, Message: "Must be a valid URL"})
			}
		}
	}
	if len(bad) > 0 {
		return "", rpc.Invalid(bad...)
	}
	return name, nil
}

// keepOffered drops what the edition does not offer from the tracks or challenges
// a project picked. Promotion into judging matches these strings to challenges by
// label, so only what this edition offers is kept. They are dropped, not refused:
// the form pre-fills a saved project's tracks but only shows current ones, so a
// track removed since could not be unticked and every edit would fail.
func keepOffered(offered, picked []string) []string {
	if len(offered) == 0 {
		return picked
	}
	return slices.DeleteFunc(slices.Clone(picked), func(v string) bool { return !slices.Contains(offered, v) })
}

// link is a URL as stored: an empty one is none.
func link(v *string) *string {
	if v == nil || *v == "" {
		return nil
	}
	return v
}

// orEmpty is s, or an empty list for none: a NULL array is not what was stored.
func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// SubmitProject files the caller's project, or updates the one already filed.
func (s *Service) SubmitProject(ctx context.Context, req *connect.Request[queryv1.TeamServiceSubmitProjectRequest]) (*connect.Response[queryv1.TeamServiceSubmitProjectResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	name, err := checkSubmission(m)
	if err != nil {
		return nil, err
	}
	p, err := participant(ctx, s.q, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if err := checkCheckedIn(p.RegistrationStatus); err != nil {
		return nil, err
	}
	h, err := s.hackathon(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if h.Status == "cancelled" {
		return nil, rpc.Forbidden("This hackathon has been cancelled.")
	}
	now := s.now()
	w := newSubmissionWindow(baseTime(h), now)
	switch {
	case w.notYetOpen:
		return nil, rpc.Forbidden("Project submission is not open yet. It starts 12 hours after the hacking begins.")
	case now.After(w.closesAt):
		return nil, rpc.Forbidden("Project submission closed. The submission window ended 36 hours after the hacking started.")
	}

	technologies, tracks, challenges := orEmpty(m.Technologies), orEmpty(keepOffered(h.Tracks, m.Tracks)), orEmpty(keepOffered(h.Challenges, m.Challenges))
	github, demo, video := link(m.GithubUrl), link(m.DemoUrl), link(m.VideoUrl)
	submittedAt := jstime.Millis(now)
	// Someone on a team always submits as that team, whether or not the client sent
	// the id.
	teamID := cmp.Or(m.TeamId, p.TeamID)
	userID := rpc.CallerFrom(ctx).ID
	var out dbq.HackathonProject
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Team ownership comes from the team row, not from the request: otherwise this
		// is an IDOR. It locks the team first, so a rejection cannot move the seat
		// or the captaincy while the project is written.
		if teamID != nil {
			if err := requireCaptain(ctx, q, m.HackathonId, *teamID, userID); err != nil {
				return err
			}
		}
		// Read inside the transaction, since the update-or-insert decision turns on it.
		// A solo entry is found by its author exactly as a team entry is found by its
		// team, so editing works the same either way instead of filing a second row or
		// being refused.
		existing, found, err := ownProject(ctx, q, m.HackathonId, teamID, p.ID)
		if err != nil {
			return err
		}
		if found {
			if now.After(w.editsCloseAt) {
				return rpc.Forbidden("Project edits are closed. Submissions must be final 34 hours after the hacking starts.")
			}
			if err := requireNotPulled(ctx, q, existing); err != nil {
				return err
			}
		}
		if found {
			out, err = q.TeamUpdateProject(ctx, dbq.TeamUpdateProjectParams{
				ID: existing.ID, Name: name, Description: m.Description, Technologies: technologies, Tracks: tracks,
				Challenges: challenges, IsCreateX: m.GetIsCreateX(), GithubUrl: github, DemoUrl: demo, VideoUrl: video, SubmittedAt: submittedAt,
			})
		} else {
			out, err = q.TeamInsertProject(ctx, dbq.TeamInsertProjectParams{
				HackathonID: m.HackathonId, TeamID: teamID, SubmittedByID: p.ID, Name: name, Description: m.Description,
				Technologies: technologies, Tracks: tracks, Challenges: challenges, IsCreateX: m.GetIsCreateX(),
				GithubUrl: github, DemoUrl: demo, VideoUrl: video, SubmittedAt: submittedAt,
			})
		}
		if err != nil {
			return err
		}
		return q.TeamSetSubmitted(ctx, dbq.TeamSetSubmittedParams{ID: p.ID, Submitted: true})
	})
	// Two first submissions racing, such as a double click, hit the unique index.
	if db.IsUniqueViolation(err) {
		return nil, rpc.Conflict("Your project was already submitted. Refresh to edit it.")
	}
	if err != nil {
		return nil, failed("submit project", err)
	}
	return connect.NewResponse(&queryv1.TeamServiceSubmitProjectResponse{Project: project(out)}), nil
}

// requireNotPulled: an organiser pulled it, and re-saving would put it back in the
// gallery. The column covers a pull made from the admin projects screen, and a
// removed judging entry covers one made from judging: a team can only withdraw
// before judging has the project, so a removed entry means an organiser did it.
func requireNotPulled(ctx context.Context, q *dbq.Queries, p dbq.HackathonProject) error {
	pulled := p.WithdrawnByAdminAt != nil
	if !pulled {
		var err error
		if pulled, err = q.TeamHasPulledEntry(ctx, p.ID); err != nil {
			return err
		}
	}
	if pulled {
		return rpc.Forbidden("An organizer withdrew this project, so it can no longer be resubmitted.")
	}
	return nil
}

// requireCaptain: only the captain of a team in this edition, still seated on it,
// may submit for it. It holds the team row for the transaction.
func requireCaptain(ctx context.Context, q *dbq.Queries, hackathonID, teamID, userID string) error {
	team, err := q.TeamLock(ctx, dbq.TeamLockParams{ID: teamID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return rpc.NotFound("Team not found for this hackathon.")
	}
	if err != nil {
		return err
	}
	seated, err := holdsSeat(ctx, q, hackathonID, teamID)
	if err != nil {
		return err
	}
	if !seated || team.CaptainID != userID {
		return rpc.Forbidden("Only the team captain can submit the project.")
	}
	return nil
}

// WithdrawProject puts a submission back to draft. DisbandTeam and the sole
// captain's LeaveTeam both refuse while a submitted project exists and say it must
// be withdrawn first, so this has to be something they can actually do: otherwise
// both flows are dead ends.
func (s *Service) WithdrawProject(ctx context.Context, req *connect.Request[queryv1.TeamServiceWithdrawProjectRequest]) (*connect.Response[queryv1.TeamServiceWithdrawProjectResponse], error) {
	m := req.Msg
	if err := s.checkWithdrawWindow(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	userID := rpc.CallerFrom(ctx).ID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		p, err := participant(ctx, q, m.HackathonId)
		if err != nil {
			return err
		}
		project, found, err := ownProject(ctx, q, m.HackathonId, p.TeamID, p.ID)
		if err != nil {
			return err
		}
		if !found {
			return rpc.NotFound("You do not have a submitted project.")
		}
		// Only the captain files or withdraws on a team's behalf, matching the rule
		// SubmitProject applies.
		if p.TeamID != nil {
			team, err := q.TeamInHackathon(ctx, dbq.TeamInHackathonParams{ID: *p.TeamID, HackathonID: m.HackathonId})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil && team.CaptainID != userID {
				return rpc.Forbidden("Only the team captain can withdraw the project.")
			}
		}
		// Once judging has it, withdrawing would pull a project out from under scores
		// that already reference it. Judging has it when the status says so or when it
		// was promoted into a judging entry that is still live.
		live, err := q.TeamHasLiveEntry(ctx, project.ID)
		if err != nil {
			return err
		}
		if project.Status == "judging" || project.Status == "winner" || live {
			return rpc.Forbidden("Judging has started for this project. Ask an organizer if it needs to be pulled.")
		}
		if err := q.TeamWithdrawProject(ctx, project.ID); err != nil {
			return err
		}
		return q.TeamSetSubmitted(ctx, dbq.TeamSetSubmittedParams{ID: p.ID, Submitted: false})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.TeamServiceWithdrawProjectResponse{Success: true}), nil
}
