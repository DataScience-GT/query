package team_test

import (
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
)

func (r *rig) create(t *testing.T, caller, edition, name string) (*queryv1.TeamServiceCreateTeamResponse, error) {
	t.Helper()
	res, err := r.as(caller).CreateTeam(t.Context(), connect.NewRequest(&queryv1.TeamServiceCreateTeamRequest{HackathonId: edition, Name: name}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) join(t *testing.T, caller, edition, team string) error {
	t.Helper()
	_, err := r.as(caller).JoinTeam(t.Context(), connect.NewRequest(&queryv1.TeamServiceJoinTeamRequest{HackathonId: edition, TeamId: team}))
	return err
}

func (r *rig) leave(t *testing.T, caller, edition string) (*queryv1.TeamServiceLeaveTeamResponse, error) {
	t.Helper()
	res, err := r.as(caller).LeaveTeam(t.Context(), connect.NewRequest(&queryv1.TeamServiceLeaveTeamRequest{HackathonId: edition}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (r *rig) disband(t *testing.T, caller, edition, team string) error {
	t.Helper()
	_, err := r.as(caller).DisbandTeam(t.Context(), connect.NewRequest(&queryv1.TeamServiceDisbandTeamRequest{HackathonId: edition, TeamId: team}))
	return err
}

func (r *rig) setOpen(t *testing.T, caller, edition, team string, open bool) error {
	t.Helper()
	_, err := r.as(caller).SetOpen(t.Context(), connect.NewRequest(&queryv1.TeamServiceSetOpenRequest{HackathonId: edition, TeamId: team, IsOpen: open}))
	return err
}

func (r *rig) withdraw(t *testing.T, caller, edition string) error {
	t.Helper()
	_, err := r.as(caller).WithdrawProject(t.Context(), connect.NewRequest(&queryv1.TeamServiceWithdrawProjectRequest{HackathonId: edition}))
	return err
}

func (r *rig) window(t *testing.T, caller, edition string) *queryv1.TeamServiceWindowResponse {
	t.Helper()
	res, err := r.as(caller).Window(t.Context(), connect.NewRequest(&queryv1.TeamServiceWindowRequest{HackathonId: edition}))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

// entry is a project to submit: a name and a description long enough.
func entry(edition string) *queryv1.TeamServiceSubmitProjectRequest {
	return &queryv1.TeamServiceSubmitProjectRequest{
		HackathonId: edition, Name: "Flood Risk Mapper", Description: "Maps flood risk from open census and elevation data.",
	}
}

func (r *rig) submit(t *testing.T, caller string, req *queryv1.TeamServiceSubmitProjectRequest) (*queryv1.TeamServiceProject, error) {
	t.Helper()
	res, err := r.as(caller).SubmitProject(t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg.Project, nil
}

// hacking is an open edition, offset into its hacking, with a captain checked in
// at the door who leads a team of one.
type hacking struct {
	*rig
	edition, team, captainSeat string
}

func newHacking(t *testing.T, offset time.Duration) hacking {
	t.Helper()
	r := newRig(t)
	h := hacking{rig: r, edition: r.edition(t, "Hacklytics", 0)}
	r.at(t, h.edition, 0)
	h.captainSeat = r.register(t, h.edition, "captain", "checked_in")
	h.team = r.team(t, h.edition, "Flood", "captain")
	r.seat(t, h.captainSeat, h.team)
	h.moveTo(t, offset)
	return h
}

// moveTo puts the clock offset after the hacking began.
func (h hacking) moveTo(t *testing.T, offset time.Duration) {
	t.Helper()
	h.at(t, h.edition, offset)
}
