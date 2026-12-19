package judgingadmin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/intake"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
)

// ListChallenges is the challenge tree, each with how much hangs on it.
func (s *Service) ListChallenges(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceListChallengesRequest]) (*connect.Response[queryv1.JudgingAdminServiceListChallengesResponse], error) {
	id := req.Msg.HackathonId
	q := dbq.New(s.pool)
	challenges, err := intake.ReadChallenges(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	entryCounts, err := q.JudgingAdminChallengeEntryCounts(ctx, id)
	if err != nil {
		return nil, err
	}
	roomCounts, err := q.JudgingAdminChallengeRoomCounts(ctx, id)
	if err != nil {
		return nil, err
	}
	lock, err := intake.ReadSetupLock(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingAdminServiceListChallengesResponse{
		StructureLocked: lock.ScheduleSaved || lock.HasEvaluations, Challenges: []*queryv1.JudgingAdminServiceChallengeView{},
	}
	for _, c := range challenges {
		view := &queryv1.JudgingAdminServiceChallengeView{
			Id: c.ID, HackathonId: c.HackathonID, Label: c.Label, ParentId: c.ParentID, IsGroup: c.IsGroup,
			ImportLabelMatch: c.ImportLabelMatch, IsGeneral: c.IsGeneral, Mode: c.Mode, DisplayOrder: c.DisplayOrder,
			CreatedAt: rpc.TS(c.CreatedAt), EffectiveMode: judging.EffectiveMode(challenges, c.ID),
		}
		if i := slices.IndexFunc(entryCounts, func(r dbq.JudgingAdminChallengeEntryCountsRow) bool { return r.ChallengeID == c.ID }); i >= 0 {
			view.OptIns, view.Entries = entryCounts[i].OptIns, entryCounts[i].Total
		}
		// Rooms and tables together; tables is how many are tables.
		if i := slices.IndexFunc(roomCounts, func(r dbq.JudgingAdminChallengeRoomCountsRow) bool { return r.ChallengeID == c.ID }); i >= 0 {
			view.Rooms, view.Tables = roomCounts[i].Total, roomCounts[i].Tables
		}
		for _, other := range challenges {
			if other.ParentID != nil && *other.ParentID == c.ID {
				view.Children++
			}
		}
		res.Challenges = append(res.Challenges, view)
	}
	return connect.NewResponse(res), nil
}

// matchOrNil is an import label match as stored: trimmed, nil when empty.
func matchOrNil(match *string) *string {
	if match == nil || *match == "" {
		return nil
	}
	return match
}

func challengeKind(isGroup bool) string {
	if isGroup {
		return "group"
	}
	return "challenge"
}

// CreateChallenge adds a challenge, or a group.
func (s *Service) CreateChallenge(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceCreateChallengeRequest]) (*connect.Response[queryv1.JudgingAdminServiceCreateChallengeResponse], error) {
	m := req.Msg
	var form initiative.Form
	label := form.Text("label", m.Label, 1, 255, "")
	match := matchOrNil(form.Optional("import_label_match", m.ImportLabelMatch, 100))
	if err := form.Err(); err != nil {
		return nil, err
	}
	isGroup := m.GetIsGroup()

	var created dbq.JudgingChallenge
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if _, err = intake.LockEdition(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		if err = intake.AssertStructureEditable(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		challenges, err := intake.ReadChallenges(ctx, tx, m.HackathonId)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(challenges, func(c dbq.JudgingChallenge) bool {
			return c.IsGroup == isGroup && judging.SameLabel(c.Label, label)
		}) {
			return rpc.Conflict(fmt.Sprintf("A %s called %s already exists.", challengeKind(isGroup), label))
		}
		if match != nil && !isGroup {
			return rpc.BadRequest("Only a group collects imported labels.")
		}
		if problem := intake.GroupingProblem(challenges, intake.Child{IsGroup: isGroup, General: m.GetIsGeneral()}, m.ParentId); problem != "" {
			return rpc.BadRequest(problem)
		}
		if created, err = dbq.New(tx).JudgingAdminChallengeInsert(ctx, dbq.JudgingAdminChallengeInsertParams{
			HackathonID: m.HackathonId, Label: judging.NormalizeLabel(label), IsGroup: isGroup, ParentID: m.ParentId,
			Mode: cmp.Or(m.GetMode(), judging.ModeScheduled), ImportLabelMatch: match, IsGeneral: m.GetIsGeneral(),
		}); err != nil {
			return err
		}
		if m.GetIsGeneral() {
			return intake.RebuildDerivedMemberships(ctx, tx, m.HackathonId, nil)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	s.record(ctx, "judging.createChallenge", created.ID, "", map[string]any{
		"hackathonId": m.HackathonId, "isGroup": created.IsGroup, "isGeneral": created.IsGeneral,
	})
	return connect.NewResponse(&queryv1.JudgingAdminServiceCreateChallengeResponse{
		Id: created.ID, HackathonId: created.HackathonID, Label: created.Label, ParentId: created.ParentID, IsGroup: created.IsGroup,
		ImportLabelMatch: created.ImportLabelMatch, IsGeneral: created.IsGeneral, Mode: created.Mode,
		DisplayOrder: created.DisplayOrder, CreatedAt: rpc.TS(created.CreatedAt),
	}), nil
}

// lockChallenge finds the challenge's edition, takes the edition lock, then reads the
// challenges again so the checks see them as they stand under the lock.
func lockChallenge(ctx context.Context, tx pgx.Tx, challengeID string) (challenge dbq.JudgingChallenge, challenges []dbq.JudgingChallenge, err error) {
	gone := rpc.NotFound("That challenge is gone. Refresh the list.")
	hackathonID, err := dbq.New(tx).JudgingAdminChallengeScope(ctx, challengeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return challenge, nil, gone
	}
	if err != nil {
		return challenge, nil, err
	}
	if _, err = intake.LockEdition(ctx, tx, hackathonID); err != nil {
		return challenge, nil, err
	}
	if challenges, err = intake.ReadChallenges(ctx, tx, hackathonID); err != nil {
		return challenge, nil, err
	}
	i := slices.IndexFunc(challenges, func(c dbq.JudgingChallenge) bool { return c.ID == challengeID })
	if i < 0 {
		return challenge, nil, gone
	}
	return challenges[i], challenges, nil
}

// UpdateChallenge renames a challenge or changes its place in the tree. Renaming is
// always allowed; regrouping, mode and general are frozen once a schedule or scores
// depend on them.
func (s *Service) UpdateChallenge(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceUpdateChallengeRequest]) (*connect.Response[queryv1.JudgingAdminServiceUpdateChallengeResponse], error) {
	m := req.Msg
	var form initiative.Form
	var label *string
	if m.Label != nil {
		label = new(form.Text("label", *m.Label, 1, 255, ""))
	}
	match := form.Optional("import_label_match", m.ImportLabelMatch, 100)
	if err := form.Err(); err != nil {
		return nil, err
	}

	var updated dbq.JudgingChallenge
	var structural bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		challenge, challenges, err := lockChallenge(ctx, tx, m.ChallengeId)
		if err != nil {
			return err
		}
		next := dbq.JudgingAdminChallengeUpdateParams{
			ID: challenge.ID, Label: challenge.Label, ParentID: challenge.ParentID, Mode: cmp.Or(m.GetMode(), challenge.Mode),
			ImportLabelMatch: challenge.ImportLabelMatch, IsGeneral: challenge.IsGeneral,
		}
		if label != nil {
			next.Label = judging.NormalizeLabel(*label)
		}
		switch p := m.Parent.(type) {
		case *queryv1.JudgingAdminServiceUpdateChallengeRequest_ParentId:
			next.ParentID = &p.ParentId
		case *queryv1.JudgingAdminServiceUpdateChallengeRequest_TopLevel:
			next.ParentID = nil
		}
		if match != nil {
			next.ImportLabelMatch = matchOrNil(match)
		}
		if m.IsGeneral != nil {
			next.IsGeneral = *m.IsGeneral
		}
		structural = !equalPtr(next.ParentID, challenge.ParentID) || next.Mode != challenge.Mode || next.IsGeneral != challenge.IsGeneral
		if structural {
			if err := intake.AssertStructureEditable(ctx, tx, challenge.HackathonID); err != nil {
				return err
			}
		}

		if slices.ContainsFunc(challenges, func(c dbq.JudgingChallenge) bool {
			return c.ID != challenge.ID && c.IsGroup == challenge.IsGroup && judging.SameLabel(c.Label, next.Label)
		}) {
			return rpc.Conflict(fmt.Sprintf("A %s called %s already exists.", challengeKind(challenge.IsGroup), next.Label))
		}
		if next.ImportLabelMatch != nil && !challenge.IsGroup {
			return rpc.BadRequest("Only a group collects imported labels.")
		}
		if problem := intake.GroupingProblem(challenges, intake.Child{ID: challenge.ID, IsGroup: challenge.IsGroup, General: next.IsGeneral}, next.ParentID); problem != "" {
			return rpc.BadRequest(problem)
		}
		q := dbq.New(tx)
		if next.ParentID != nil && challenge.ParentID == nil {
			room, err := q.JudgingAdminChallengeActiveRoom(ctx, challenge.ID)
			if err == nil {
				return rpc.PreconditionFailed(fmt.Sprintf("%s judges %s directly. Point the room at the group or archive it before moving the challenge in.", room, challenge.Label))
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}

		if updated, err = q.JudgingAdminChallengeUpdate(ctx, next); err != nil {
			return err
		}
		if structural {
			return intake.RebuildDerivedMemberships(ctx, tx, challenge.HackathonID, nil)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if structural {
		s.record(ctx, "judging.updateChallenge", updated.ID, "", map[string]any{
			"hackathonId": updated.HackathonID, "parentId": updated.ParentID, "mode": updated.Mode, "isGeneral": updated.IsGeneral,
		})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceUpdateChallengeResponse{
		Id: updated.ID, HackathonId: updated.HackathonID, Label: updated.Label, ParentId: updated.ParentID, IsGroup: updated.IsGroup,
		ImportLabelMatch: updated.ImportLabelMatch, IsGeneral: updated.IsGeneral, Mode: updated.Mode,
		DisplayOrder: updated.DisplayOrder, CreatedAt: rpc.TS(updated.CreatedAt),
	}), nil
}

func equalPtr(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }

// DeleteChallenge deletes a challenge nothing uses: no projects, rooms or scores.
func (s *Service) DeleteChallenge(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceDeleteChallengeRequest]) (*connect.Response[queryv1.JudgingAdminServiceDeleteChallengeResponse], error) {
	var challenge dbq.JudgingChallenge
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var challenges []dbq.JudgingChallenge
		var err error
		if challenge, challenges, err = lockChallenge(ctx, tx, req.Msg.ChallengeId); err != nil {
			return err
		}
		q := dbq.New(tx)
		use, err := q.JudgingAdminChallengeUse(ctx, challenge.ID)
		if err != nil {
			return err
		}
		children := 0
		for _, c := range challenges {
			if c.ParentID != nil && *c.ParentID == challenge.ID {
				children++
			}
		}
		var inUse []string
		for _, u := range []struct {
			n         int32
			one, many string
		}{
			{use.OptIns, "project opted in", "projects opted in"},
			{rpc.N32(children), "challenge in the group", "challenges in the group"},
			{use.Rooms, "room or table", "rooms and tables (archived ones too)"},
			{use.Appointments, "presentation", "presentations"},
			{use.Evaluations, "evaluation", "evaluations"},
		} {
			switch {
			case u.n == 1:
				inUse = append(inUse, "1 "+u.one)
			case u.n > 1:
				inUse = append(inUse, fmt.Sprintf("%d %s", u.n, u.many))
			}
		}
		if len(inUse) > 0 {
			return rpc.PreconditionFailed(fmt.Sprintf("%s is still in use: %s.", challenge.Label, strings.Join(inUse, ", ")))
		}

		if err := q.JudgingAdminChallengeDelete(ctx, challenge.ID); err != nil {
			return err
		}
		return intake.RebuildDerivedMemberships(ctx, tx, challenge.HackathonID, nil)
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, "judging.deleteChallenge", challenge.ID, dbq.SecuritySeverityWarn, map[string]any{"hackathonId": challenge.HackathonID, "label": challenge.Label})
	return connect.NewResponse(&queryv1.JudgingAdminServiceDeleteChallengeResponse{Deleted: true}), nil
}
