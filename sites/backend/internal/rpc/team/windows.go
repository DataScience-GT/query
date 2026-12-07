package team

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// The edition's clock. Every milestone is an offset from the hacking start time.
const (
	submissionOpens    = 12 * time.Hour
	teamWindowCloses   = 34 * time.Hour
	submissionDeadline = 36 * time.Hour
	// Rosters freeze 12 hours before the hard submission deadline.
	leaveLocks = submissionDeadline - 12*time.Hour
)

// teamWindow is when teams may form and change. They form any time before +34h, so
// accepted people can find teammates before kickoff; who may form one is
// checkAdmitted's job, not the clock's. Leaving shuts earlier than the rest so
// rosters are stable through the final crunch and judging.
type teamWindow struct {
	closesAt, leaveLocksAt               time.Time
	isOpen, canCreate, canJoin, canLeave bool
}

func newTeamWindow(base, now time.Time) teamWindow {
	closes := base.Add(teamWindowCloses)
	locks := base.Add(leaveLocks)
	open := !now.After(closes)
	return teamWindow{closesAt: closes, leaveLocksAt: locks, isOpen: open, canCreate: open, canJoin: open, canLeave: open && now.Before(locks)}
}

// submissionWindow is the submission clock as three moments and the state between
// them. SubmitProject uses it itself, so the page and the call cannot disagree.
type submissionWindow struct {
	opensAt, editsCloseAt, closesAt     time.Time
	isOpen, notYetOpen, canEditExisting bool
}

func newSubmissionWindow(base, now time.Time) submissionWindow {
	opens, edits, closes := base.Add(submissionOpens), base.Add(teamWindowCloses), base.Add(submissionDeadline)
	return submissionWindow{
		opensAt: opens, editsCloseAt: edits, closesAt: closes,
		isOpen: !now.Before(opens) && !now.After(closes), notYetOpen: now.Before(opens),
		// After this, an existing submission is frozen. New ones still land.
		canEditExisting: !now.Before(opens) && !now.After(edits),
	}
}

// baseTime is when the clock starts: the hacking start, or else the start date.
func baseTime(h dbq.Hackathon) time.Time {
	if h.HackingStartTime != nil {
		return *h.HackingStartTime
	}
	return h.StartDate
}

func (s *Service) hackathon(ctx context.Context, id string) (dbq.Hackathon, error) {
	h, err := s.q.TeamHackathon(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, rpc.Refuse(connect.CodeNotFound, "Hackathon not found.")
	}
	return h, err
}

func (s *Service) teamWindow(ctx context.Context, hackathonID string) (teamWindow, error) {
	h, err := s.hackathon(ctx, hackathonID)
	if err != nil {
		return teamWindow{}, err
	}
	return newTeamWindow(baseTime(h), s.now()), nil
}

// checkTeamEditWindow refuses once the team window has closed.
func (s *Service) checkTeamEditWindow(ctx context.Context, hackathonID string) (teamWindow, error) {
	w, err := s.teamWindow(ctx, hackathonID)
	if err != nil {
		return w, err
	}
	if !w.isOpen {
		return w, rpc.Refuse(connect.CodePermissionDenied, "Team creation and editing is closed. It ends 34 hours after the hacking begins.")
	}
	return w, nil
}

// checkWithdrawWindow follows the submission window, not the team one. On the team
// window it shut at +34h while submitting ran to +36h, so for two hours a project
// could be filed and then not taken back.
func (s *Service) checkWithdrawWindow(ctx context.Context, hackathonID string) error {
	h, err := s.hackathon(ctx, hackathonID)
	if err != nil {
		return err
	}
	now := s.now()
	w := newSubmissionWindow(baseTime(h), now)
	if w.notYetOpen {
		return rpc.Refuse(connect.CodePermissionDenied, "Project submission is not open yet. It starts 12 hours after the hacking begins.")
	}
	if now.After(w.closesAt) {
		return rpc.Refuse(connect.CodePermissionDenied, "The submission window has closed. Ask an organizer if a project needs to be pulled.")
	}
	return nil
}
