package judgingadmin

import (
	"context"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/judging"
	"github.com/DataScience-GT/query/sites/backend/internal/judging/intake"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
)

func rubricView(r dbq.JudgingRubricItem) *queryv1.JudgingAdminServiceRubricItem {
	return &queryv1.JudgingAdminServiceRubricItem{
		Id: r.ID, HackathonId: r.HackathonID, Kind: r.Kind, Label: r.Label, Description: r.Description,
		DisplayOrder: r.DisplayOrder, Required: r.Required, MemberVisibility: r.MemberVisibility,
		GuestVisibility: r.GuestVisibility, CreatedAt: ts(r.CreatedAt),
	}
}

// GetRubric is the rubric, and why it cannot be edited if it cannot.
func (s *Service) GetRubric(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceGetRubricRequest]) (*connect.Response[queryv1.JudgingAdminServiceGetRubricResponse], error) {
	id := req.Msg.HackathonId
	if _, err := judging.AssertHackathonExists(ctx, s.pool, id); err != nil {
		return nil, err
	}
	config, err := judging.EnsureConfig(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	items, err := dbq.New(s.pool).JudgingAdminRubric(ctx, id)
	if err != nil {
		return nil, err
	}
	lock, err := intake.ReadSetupLock(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	res := &queryv1.JudgingAdminServiceGetRubricResponse{
		Items:         make([]*queryv1.JudgingAdminServiceRubricItem, len(items)),
		LockedBecause: reason(judging.RubricLockReason(config.State, lock.ScheduleSaved, lock.HasEvaluations)),
	}
	for i, r := range items {
		res.Items[i] = rubricView(r)
	}
	return connect.NewResponse(res), nil
}

// SaveRubric replaces the rubric. Ratings are 1 to 5 and always required; a response's
// visibility is chosen for guests only, since member judges' feedback is always shown
// to the team.
func (s *Service) SaveRubric(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSaveRubricRequest]) (*connect.Response[queryv1.JudgingAdminServiceSaveRubricResponse], error) {
	m := req.Msg
	var form initiative.Form
	items := make([]dbq.JudgingAdminRubricInsertParams, len(m.Items))
	for i, item := range m.Items {
		row := dbq.JudgingAdminRubricInsertParams{
			HackathonID: m.HackathonId, Kind: item.Kind, Label: form.Text("items.label", item.Label, 1, 120, ""),
			DisplayOrder: n32(i), Required: true,
		}
		if d := form.Optional("items.description", item.Description, 500); d != nil && *d != "" {
			row.Description = d
		}
		if item.Kind == "response" {
			if item.GuestVisibility == nil {
				form.Violate("items.guest_visibility", "a response needs a guest visibility")
			}
			row.Required, row.MemberVisibility, row.GuestVisibility = item.GetRequired() || item.Required == nil, new("public"), item.GuestVisibility
		}
		items[i] = row
	}
	if err := form.Err(); err != nil {
		return nil, err
	}

	var saved []dbq.JudgingRubricItem
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		edition, err := intake.LockEdition(ctx, tx, m.HackathonId)
		if err != nil {
			return err
		}
		lock, err := intake.ReadSetupLock(ctx, tx, m.HackathonId)
		if err != nil {
			return err
		}
		if lockReason := judging.RubricLockReason(edition.Config.State, lock.ScheduleSaved, lock.HasEvaluations); lockReason != "" {
			return preconditionFailed(lockReason)
		}
		q := dbq.New(tx)
		if err := q.JudgingAdminRubricClear(ctx, m.HackathonId); err != nil {
			return err
		}
		saved = make([]dbq.JudgingRubricItem, len(items))
		for i, item := range items {
			if saved[i], err = q.JudgingAdminRubricInsert(ctx, item); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingAdminServiceSaveRubricResponse{Items: make([]*queryv1.JudgingAdminServiceRubricItem, len(saved))}
	ratings := 0
	for i, r := range saved {
		res.Items[i] = rubricView(r)
		if r.Kind == "rating" {
			ratings++
		}
	}
	s.record(ctx, "judging.saveRubric", m.HackathonId, "", map[string]any{"ratings": ratings, "responses": len(saved) - ratings})
	return connect.NewResponse(res), nil
}

// SetState moves judging from draft to open, open and closed back and forth, and back
// to draft before any scoring.
func (s *Service) SetState(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSetStateRequest]) (*connect.Response[queryv1.JudgingAdminServiceSetStateResponse], error) {
	m := req.Msg
	var config dbq.JudgingConfig
	var from string
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		edition, err := intake.LockEdition(ctx, tx, m.HackathonId)
		if err != nil {
			return err
		}
		config, from = edition.Config, edition.Config.State
		if from == m.State {
			return nil
		}

		q := dbq.New(tx)
		ratings, err := q.JudgingRatingItemCount(ctx, m.HackathonId)
		if err != nil {
			return err
		}
		lock, err := intake.ReadSetupLock(ctx, tx, m.HackathonId)
		if err != nil {
			return err
		}
		if problem := judging.StateChangeProblem(from, m.State, ratings, lock.HasEvaluations); problem != "" {
			return preconditionFailed(problem)
		}

		now := s.clock()
		params := dbq.JudgingAdminStateSetParams{HackathonID: m.HackathonId, State: m.State, Now: now, OpenedAt: config.OpenedAt}
		switch m.State {
		case judging.StateDraft:
			params.OpenedAt = nil
		case judging.StateOpen:
			if params.OpenedAt == nil {
				params.OpenedAt = &now
			}
		case judging.StateClosed:
			params.ClosedAt = &now
		}
		changed = true
		config, err = q.JudgingAdminStateSet(ctx, params)
		return err
	})
	if err != nil {
		return nil, err
	}

	if changed {
		s.record(ctx, "judging.setState", m.HackathonId, dbq.SecuritySeverityWarn, map[string]any{"from": from, "to": m.State})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceSetStateResponse{State: config.State, OpenedAt: tsp(config.OpenedAt), ClosedAt: tsp(config.ClosedAt)}), nil
}

// SetShowAllScores lets member judges see every project's scores, not only ones they
// judged.
func (s *Service) SetShowAllScores(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSetShowAllScoresRequest]) (*connect.Response[queryv1.JudgingAdminServiceSetShowAllScoresResponse], error) {
	m := req.Msg
	if _, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId); err != nil {
		return nil, err
	}
	if _, err := judging.EnsureConfig(ctx, s.pool, m.HackathonId); err != nil {
		return nil, err
	}
	if err := dbq.New(s.pool).JudgingAdminShowAllScores(ctx, dbq.JudgingAdminShowAllScoresParams{HackathonID: m.HackathonId, ShowAllScores: m.ShowAllScores, Now: s.clock()}); err != nil {
		return nil, err
	}
	s.record(ctx, "judging.setShowAllScores", m.HackathonId, "", map[string]any{"showAllScores": m.ShowAllScores})
	return connect.NewResponse(&queryv1.JudgingAdminServiceSetShowAllScoresResponse{ShowAllScores: m.ShowAllScores}), nil
}

// SetLaunch flips the hacker-facing switches: whether the itinerary shows times and
// rooms, and emergency mode for when the schedule falls over.
func (s *Service) SetLaunch(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSetLaunchRequest]) (*connect.Response[queryv1.JudgingAdminServiceSetLaunchResponse], error) {
	m := req.Msg
	if m.ItineraryPublished == nil && m.EmergencyMode == nil {
		return nil, rpc.Invalid(rpc.Violation{Message: "Say which switch to change."})
	}
	if _, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId); err != nil {
		return nil, err
	}
	if _, err := judging.EnsureConfig(ctx, s.pool, m.HackathonId); err != nil {
		return nil, err
	}
	q := dbq.New(s.pool)
	// Off to on is decided by the row, not a read before it: of two clicks racing to
	// publish, only one still finds it off, so teams hear once.
	var switchedOn int64
	if m.GetItineraryPublished() {
		var err error
		if switchedOn, err = q.JudgingAdminItineraryOn(ctx, m.HackathonId); err != nil {
			return nil, err
		}
	}
	config, err := q.JudgingAdminLaunchSet(ctx, dbq.JudgingAdminLaunchSetParams{
		HackathonID: m.HackathonId, ItineraryPublished: m.ItineraryPublished, EmergencyMode: m.EmergencyMode, Now: s.clock(),
	})
	if err != nil {
		return nil, err
	}

	switches := map[string]any{}
	if m.ItineraryPublished != nil {
		switches["itineraryPublished"] = *m.ItineraryPublished
	}
	if m.EmergencyMode != nil {
		switches["emergencyMode"] = *m.EmergencyMode
	}
	s.record(ctx, "judging.setLaunch", m.HackathonId, dbq.SecuritySeverityWarn, switches)

	// Teams learn their times the moment they appear, once per switch on. Not awaited:
	// a few hundred messages must not hold the organiser's click, and it never fails.
	if switchedOn > 0 {
		s.background.Go(func() { s.notice.ItineraryPosted(context.WithoutCancel(ctx), m.HackathonId) })
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceSetLaunchResponse{ItineraryPublished: config.ItineraryPublished, EmergencyMode: config.EmergencyMode}), nil
}
