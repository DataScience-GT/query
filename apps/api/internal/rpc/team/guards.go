package team

import (
	"context"
	"errors"
	"log/slog"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// failed is what a transaction that broke for a reason the caller cannot act on
// answers with. A refusal passes through untouched.
func failed(what string, err error) error {
	if err == nil {
		return nil
	}
	if ce := new(*connect.Error); errors.As(err, ce) {
		return err
	}
	slog.Error("team: "+what+" failed", "err", err)
	return rpc.Refuse(connect.CodeInternal, "Failed to "+what+".")
}

// ownProject is the single project row a participant owns: their team's entry, or
// the solo entry they filed. SubmitProject and MySubmission share it so the form is
// prefilled from exactly the row a resubmit updates: two copies of this rule
// drifting apart is how a resubmit files a duplicate instead of an edit.
func ownProject(ctx context.Context, q *dbq.Queries, hackathonID string, teamID *string, participantID string) (p dbq.HackathonProject, found bool, err error) {
	if teamID != nil {
		p, err = q.TeamProject(ctx, dbq.TeamProjectParams{HackathonID: hackathonID, TeamID: *teamID})
	} else {
		p, err = q.TeamSoloProject(ctx, dbq.TeamSoloProjectParams{HackathonID: hackathonID, SubmittedByID: &participantID})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// participant is the caller's registration for an edition, or the refusal for
// someone who has none.
func participant(ctx context.Context, q *dbq.Queries, hackathonID string) (dbq.HackathonParticipant, error) {
	p, err := q.TeamParticipant(ctx, dbq.TeamParticipantParams{HackathonID: hackathonID, UserID: rpc.CallerFrom(ctx).ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return p, rpc.NotFound("You are not registered for this hackathon.")
	}
	return p, err
}

// checkAdmitted: only admitted applicants take part. This used to block rejected
// and waitlisted alone, and every participant starts pending, so teams formed and
// projects were submitted with no review at all while organisers were shown an
// approve or reject screen that decided only an email. checked_in counts: a
// scanned badge at the door is plainly admitted.
func checkAdmitted(registrationStatus string) error {
	switch registrationStatus {
	case "approved", "checked_in":
		return nil
	case "pending":
		return rpc.Forbidden("Your registration is still being reviewed. You can form a team once you have been accepted.")
	}
	return rpc.Forbidden("Your registration for this hackathon is " + registrationStatus + ".")
}

// checkCheckedIn: submitting needs more than acceptance, because the person has to
// be in the building. Acceptance is a decision made weeks earlier and says nothing
// about turning up, and the table numbers, printed cards and in-person scoring all
// assume they did.
func checkCheckedIn(registrationStatus string) error {
	if registrationStatus == "checked_in" {
		return nil
	}
	if err := checkAdmitted(registrationStatus); err != nil {
		return err
	}
	return rpc.Forbidden("You need to check in at the event before submitting. Find a volunteer and have your badge scanned.")
}

// requireNoLiveSoloSubmission: joining a team after submitting solo orphans the
// solo row. ownProject then resolves to the team's entry, so the solo one stays
// submitted, stays in the gallery, and is promoted into judging with nobody able
// to withdraw it. A draft is fine: it reaches neither.
func requireNoLiveSoloSubmission(ctx context.Context, q *dbq.Queries, hackathonID, participantID string) error {
	solo, found, err := ownProject(ctx, q, hackathonID, nil, participantID)
	if err != nil {
		return err
	}
	if found && solo.Status != "draft" {
		return rpc.Conflict("You already have a solo project submitted. Ask an organizer to withdraw it before you join a team.")
	}
	return nil
}

// holdsSeat reports whether the caller sits on the team. The captain on record is
// not enough: a team kept for its draft still names the rejected person who left.
func holdsSeat(ctx context.Context, q *dbq.Queries, hackathonID, teamID string) (bool, error) {
	p, err := q.TeamParticipant(ctx, dbq.TeamParticipantParams{HackathonID: hackathonID, UserID: rpc.CallerFrom(ctx).ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && p.TeamID != nil && *p.TeamID == teamID, err
}

// seatRefused answers a seat claim that changed nothing. The registration is read
// again first: a rejection that landed during the call is the reason then, not a
// team they already have.
func seatRefused(ctx context.Context, q *dbq.Queries, hackathonID, taken string) error {
	p, err := participant(ctx, q, hackathonID)
	if err != nil {
		return err
	}
	if err := checkAdmitted(p.RegistrationStatus); err != nil {
		return err
	}
	return rpc.Conflict(taken)
}
