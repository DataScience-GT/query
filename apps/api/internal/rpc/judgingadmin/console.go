package judgingadmin

import (
	"cmp"
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/intake"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

const (
	// seatedWindow: presence older than this is a closed laptop, not a judge in the room.
	seatedWindow = 15 * time.Minute
	// overviewTTL is one round of aggregates per edition per window, not one per open tab.
	overviewTTL = 5 * time.Second
)

func overviewKey(hackathonID string) string { return "judging:" + hackathonID + ":overview" }

// Overview is the console header. It also starts the late-push check when one is due,
// outside the cache so a hit still starts it, and without waiting: GitHub never holds
// up the poll. Any write evicts the judging namespace, so an organiser's own change
// shows on the refetch that follows it.
func (s *Service) Overview(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceOverviewRequest]) (*connect.Response[queryv1.JudgingAdminServiceOverviewResponse], error) {
	id := req.Msg.HackathonId
	// A bug tester only reads: the check is a write, so they do not start it.
	if !auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role) {
		s.checker.IfDue(ctx, id, s.now())
	}
	res, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), overviewKey(id), overviewTTL, func(ctx context.Context) (*queryv1.JudgingAdminServiceOverviewResponse, error) {
		return s.overview(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

func (s *Service) overview(ctx context.Context, id string) (*queryv1.JudgingAdminServiceOverviewResponse, error) {
	hackathon, err := judging.AssertHackathonExists(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	config, err := judging.EnsureConfig(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.pool)
	counts, err := q.JudgingAdminCounts(ctx, dbq.JudgingAdminCountsParams{HackathonID: id, SeatedSince: s.clock().Add(-seatedWindow)})
	if err != nil {
		return nil, err
	}
	evaluations, err := q.JudgingAdminEvaluationCounts(ctx, id)
	if err != nil {
		return nil, err
	}
	schedule, err := q.JudgingAdminSchedule(ctx, id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	saved := err == nil
	flags, err := checkin.OpenFlagCount(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}

	hasEvaluations := evaluations.Total+counts.Drafts > 0
	res := &queryv1.JudgingAdminServiceOverviewResponse{
		Hackathon: &queryv1.JudgingAdminServiceHackathon{
			Id: hackathon.ID, Name: hackathon.Name, StartDate: rpc.TS(hackathon.StartDate), EndDate: rpc.TS(hackathon.EndDate),
		},
		Config: &queryv1.JudgingAdminServiceConfig{
			State: config.State, OpenedAt: rpc.TSPtr(config.OpenedAt), ClosedAt: rpc.TSPtr(config.ClosedAt),
			ShowAllScores: config.ShowAllScores, InventoryLockedAt: rpc.TSPtr(config.InventoryLockedAt),
			GroupsInitializedAt: rpc.TSPtr(config.GroupsInitializedAt), ItineraryPublished: config.ItineraryPublished,
			EmergencyMode: config.EmergencyMode, ClaimsStartedAt: rpc.TSPtr(config.ClaimsStartedAt),
		},
		Counts: &queryv1.JudgingAdminServiceCounts{
			Entries:       &queryv1.JudgingAdminServiceEntryCounts{Devpost: counts.Devpost, Portal: counts.Portal, Removed: counts.Removed},
			Members:       &queryv1.JudgingAdminServiceMemberCounts{Total: counts.MembersTotal, Linked: counts.MembersLinked},
			Challenges:    &queryv1.JudgingAdminServiceChallengeCounts{Total: counts.ChallengesTotal, Groups: counts.ChallengesGroups},
			Rooms:         &queryv1.JudgingAdminServiceRoomCounts{Active: counts.RoomsActive, Tables: counts.RoomsTables, Archived: counts.RoomsArchived, Linked: counts.RoomsLinked},
			Rubric:        &queryv1.JudgingAdminServiceRubricCounts{Ratings: counts.RubricRatings, Responses: counts.RubricResponses},
			Evaluations:   &queryv1.JudgingAdminServiceEvaluationCounts{Total: evaluations.Total, Complete: evaluations.Complete, Drafts: counts.Drafts},
			Announcements: counts.Announcements, JudgesSeated: counts.JudgesSeated,
			CheckInFlags: &queryv1.JudgingAdminServiceFlagCounts{Open: rpc.N32(flags)},
		},
		Locks: &queryv1.JudgingAdminServiceLocks{
			Structure: saved || hasEvaluations,
			Rubric:    reason(judging.RubricLockReason(config.State, saved, hasEvaluations)),
		},
	}
	if saved {
		res.Schedule = &queryv1.JudgingAdminServiceSchedule{
			Id: schedule.ID, WindowStart: rpc.TS(schedule.WindowStart), WindowEnd: rpc.TS(schedule.WindowEnd),
			FirstResultAt: rpc.TSPtr(schedule.FirstResultAt), CreatedAt: rpc.TS(schedule.CreatedAt), Appointments: schedule.Appointments,
		}
	}
	return res, nil
}

// reason is a lock reason as an optional field: absent when nothing locks.
func reason(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// Checklist is what still stands between this edition and judging day.
func (s *Service) Checklist(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceChecklistRequest]) (*connect.Response[queryv1.JudgingAdminServiceChecklistResponse], error) {
	id := req.Msg.HackathonId
	if _, err := judging.AssertHackathonExists(ctx, s.pool, id); err != nil {
		return nil, err
	}
	facts, err := judging.ReadChecklistFacts(ctx, s.pool, id)
	if err != nil {
		return nil, err
	}
	res := &queryv1.JudgingAdminServiceChecklistResponse{}
	for _, item := range judging.BuildChecklist(facts) {
		res.Items = append(res.Items, &queryv1.JudgingAdminServiceChecklistItem{Key: item.Key, Label: item.Label, Done: item.Done, Hint: item.Hint})
		if item.Done {
			res.Done++
		}
	}
	res.Total = rpc.N32(len(res.Items))
	return connect.NewResponse(res), nil
}

// ImportDevpost applies a Devpost submissions export. The client reads the file and
// sends its text.
func (s *Service) ImportDevpost(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceImportDevpostRequest]) (*connect.Response[queryv1.JudgingAdminServiceImportDevpostResponse], error) {
	m := req.Msg
	requested := cmp.Or(m.GetMode(), "automatic")
	result, err := intake.ImportDevpost(ctx, s.pool, intake.ImportInput{
		HackathonID: m.HackathonId, CSV: m.Csv, Mode: requested, Confirmation: m.Confirmation, UserID: userID(ctx),
	}, s.now())
	if err != nil {
		return nil, err
	}

	severity := dbq.SecuritySeverityWarn
	if result.Mode == "replace" {
		severity = dbq.SecuritySeverityCritical
	}
	// Counts and a tag of the file only: the file holds hackers' emails.
	s.record(ctx, "judging.importDevpost", m.HackathonId, severity, map[string]any{
		"requestedMode": requested, "mode": result.Mode, "imported": result.Imported, "skipped": result.Skipped,
		"removed": result.Removed, "rejected": len(result.Rejected), "drafts": result.Drafts,
		"collapsedRows": result.CollapsedRows, "newChallenges": result.NewChallenges, "linksRevoked": result.LinksRevoked,
		"guestsSignedOut": result.GuestsSignedOut, "bytes": result.Bytes, "fileTag": result.FileTag,
	})

	res := &queryv1.JudgingAdminServiceImportDevpostResponse{
		Mode: result.Mode, Imported: rpc.N32(result.Imported), Skipped: rpc.N32(result.Skipped), Removed: rpc.N32(result.Removed),
		NewChallenges: rpc.N32(result.NewChallenges), LinksRevoked: rpc.N32(result.LinksRevoked),
		GuestsSignedOut: rpc.N32(result.GuestsSignedOut), CollapsedRows: rpc.N32(result.CollapsedRows),
		Drafts: rpc.N32(result.Drafts), FileTag: result.FileTag, Bytes: rpc.N32(result.Bytes),
	}
	for _, r := range result.Rejected {
		res.Rejected = append(res.Rejected, &queryv1.JudgingAdminServiceRejection{Project: r.Project, Reason: r.Reason})
	}
	return connect.NewResponse(res), nil
}

// PromoteSubmissions copies portal submissions into judging. Safe to run again.
func (s *Service) PromoteSubmissions(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServicePromoteSubmissionsRequest]) (*connect.Response[queryv1.JudgingAdminServicePromoteSubmissionsResponse], error) {
	id := req.Msg.HackathonId
	result, err := intake.PromoteSubmissions(ctx, s.pool, id, s.now())
	if err != nil {
		return nil, err
	}
	s.record(ctx, "judging.promoteSubmissions", id, dbq.SecuritySeverityWarn, map[string]any{
		"promoted": result.Promoted, "alreadyPromoted": result.AlreadyPromoted,
		"unlinkedMembers": result.UnlinkedMembers, "newChallenges": result.NewChallenges,
	})
	return connect.NewResponse(&queryv1.JudgingAdminServicePromoteSubmissionsResponse{
		Promoted: rpc.N32(result.Promoted), AlreadyPromoted: rpc.N32(result.AlreadyPromoted),
		UnlinkedMembers: rpc.N32(result.UnlinkedMembers), NewChallenges: rpc.N32(result.NewChallenges),
	}), nil
}

// InitializeGroups creates the General and MLH Challenges groups if they never were.
func (s *Service) InitializeGroups(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceInitializeGroupsRequest]) (*connect.Response[queryv1.JudgingAdminServiceInitializeGroupsResponse], error) {
	id := req.Msg.HackathonId
	var created bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		edition, err := intake.LockEdition(ctx, tx, id)
		if err != nil {
			return err
		}
		if created, err = intake.InitializeGroups(ctx, tx, id, &edition.Config, s.clock()); err != nil || !created {
			return err
		}
		return intake.RebuildDerivedMemberships(ctx, tx, id, nil)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceInitializeGroupsResponse{Created: created}), nil
}
