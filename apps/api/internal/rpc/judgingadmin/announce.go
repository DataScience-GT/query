package judgingadmin

import (
	"context"
	"errors"
	"regexp"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/judging/intake"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/judgingschedule"
)

// unshowable is what an announcement may not hold. Line breaks are allowed; other
// control characters are not, since they render as nothing or as boxes.
var unshowable = regexp.MustCompile("[\x00-\x09\x0b-\x1f\x7f]")

// ListAnnouncements is the messages on judges' screens now: one for everyone, one per room.
func (s *Service) ListAnnouncements(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceListAnnouncementsRequest]) (*connect.Response[queryv1.JudgingAdminServiceListAnnouncementsResponse], error) {
	rows, err := dbq.New(s.pool).JudgingAdminAnnouncements(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	res := &queryv1.JudgingAdminServiceListAnnouncementsResponse{Items: make([]*queryv1.JudgingAdminServiceAnnouncementView, len(rows))}
	for i, r := range rows {
		res.Items[i] = &queryv1.JudgingAdminServiceAnnouncementView{
			Id: r.ID, RoomId: r.RoomID, RoomName: r.RoomName, Message: r.Message, IncludeGuests: r.IncludeGuests,
			IsUrgent: r.IsUrgent, CreatedAt: rpc.TS(r.CreatedAt),
		}
	}
	return connect.NewResponse(res), nil
}

// SetAnnouncement replaces the message for everyone (no room) or for one room.
func (s *Service) SetAnnouncement(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSetAnnouncementRequest]) (*connect.Response[queryv1.JudgingAdminServiceSetAnnouncementResponse], error) {
	m := req.Msg
	var form initiative.Form
	message := form.Text("message", m.Message, 1, 1000, "")
	if unshowable.MatchString(message) {
		form.Violate("message", "The announcement contains characters that cannot be shown.")
	}
	if err := form.Err(); err != nil {
		return nil, err
	}

	var row dbq.JudgingAnnouncement
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if _, err = intake.LockEdition(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		q := dbq.New(tx)
		if m.RoomId != nil {
			active, err := q.JudgingAdminActiveRoom(ctx, dbq.JudgingAdminActiveRoomParams{ID: *m.RoomId, HackathonID: m.HackathonId})
			if err != nil {
				return err
			}
			if !active {
				return rpc.BadRequest("That room is not an active room of this hackathon.")
			}
		}
		if err = q.JudgingAdminAnnouncementsReplace(ctx, dbq.JudgingAdminAnnouncementsReplaceParams{Now: s.clock(), HackathonID: m.HackathonId, RoomID: m.RoomId}); err != nil {
			return err
		}
		row, err = q.JudgingAdminAnnouncementInsert(ctx, dbq.JudgingAdminAnnouncementInsertParams{
			HackathonID: m.HackathonId, RoomID: m.RoomId, Message: message, IncludeGuests: m.IncludeGuests == nil || *m.IncludeGuests,
			IsUrgent: m.GetIsUrgent(), CreatedByID: new(userID(ctx)),
		})
		return err
	})
	if err != nil {
		return nil, err
	}

	scope := "everyone"
	if m.RoomId != nil {
		scope = "room"
	}
	s.record(ctx, "judging.setAnnouncement", row.ID, "", map[string]any{
		"hackathonId": m.HackathonId, "scope": scope, "isUrgent": row.IsUrgent, "includeGuests": row.IncludeGuests,
	})
	return connect.NewResponse(&queryv1.JudgingAdminServiceSetAnnouncementResponse{
		Id: row.ID, HackathonId: row.HackathonID, RoomId: row.RoomID, Message: row.Message, IncludeGuests: row.IncludeGuests,
		IsUrgent: row.IsUrgent, CreatedById: row.CreatedByID, CreatedAt: rpc.TS(row.CreatedAt), ClearedAt: rpc.TSPtr(row.ClearedAt),
	}), nil
}

// ClearAnnouncement takes a message off judges' screens.
func (s *Service) ClearAnnouncement(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceClearAnnouncementRequest]) (*connect.Response[queryv1.JudgingAdminServiceClearAnnouncementResponse], error) {
	cleared, err := dbq.New(s.pool).JudgingAdminAnnouncementClear(ctx, dbq.JudgingAdminAnnouncementClearParams{ID: req.Msg.AnnouncementId, Now: s.clock()})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.JudgingAdminServiceClearAnnouncementResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, "judging.clearAnnouncement", cleared.ID, "", map[string]any{"hackathonId": cleared.HackathonID})
	return connect.NewResponse(&queryv1.JudgingAdminServiceClearAnnouncementResponse{Cleared: true}), nil
}

// ReopenGrade deletes one evaluation and any draft for the same project and challenge,
// so the project is open for another judge to grade. The ratings, responses and
// revisions go with the evaluation by cascade. Allowed while judging is closed, as
// SetPrizeEligibility is: closing freezes judges' writes, not the organiser's decisions
// on a project. No judge can grade the project until judging is open again.
//
// The draft placings were ranked with the grade in them, in its challenge and overall,
// and a judge's calibration moved with it, so every draft placing is deleted in the
// same transaction. Publishing needs a compute after the project is graded again; until
// then there is nothing to publish.
//
// Refused while results are published: the public list was ranked on it. Also refused
// when the presentation is over and there is no slot left to move it to, since nobody
// could grade the project again.
func (s *Service) ReopenGrade(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceReopenGradeRequest]) (*connect.Response[queryv1.JudgingAdminServiceReopenGradeResponse], error) {
	m := req.Msg
	var evaluation dbq.JudgingAdminEvaluationToReopenRow
	var drafts, placings int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Takes the config lock, which holds off every judge write and a publish while
		// the grade is deleted.
		if _, err := intake.LockEdition(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		q := dbq.New(tx)
		published, err := q.JudgingAdminPublished(ctx, m.HackathonId)
		if err != nil {
			return err
		}
		if published > 0 {
			return rpc.PreconditionFailed("Results are published. Unpublish them first, then reopen the grade and compute results again.")
		}
		evaluation, err = q.JudgingAdminEvaluationToReopen(ctx, dbq.JudgingAdminEvaluationToReopenParams{ID: m.EvaluationId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("That evaluation is gone. Refresh the list.")
		}
		if err != nil {
			return err
		}

		stranded, err := judgingschedule.Stranded(ctx, tx, m.HackathonId, evaluation.EntryID, evaluation.ChallengeID, s.clock())
		if err != nil {
			return err
		}
		if stranded {
			return rpc.PreconditionFailed("Its presentation is over and no free slot is left to move it to, so nobody could grade it again. The grade stays.")
		}

		// The drafts first, then the project's grading lock: the order the deadline
		// submission takes them in, so the two cannot deadlock.
		draftIDs, err := q.JudgingAdminDraftsLock(ctx, dbq.JudgingAdminDraftsLockParams{EntryID: evaluation.EntryID, ChallengeID: evaluation.ChallengeID})
		if err != nil {
			return err
		}
		if err := q.GradeLockGrading(ctx, grade.LockKey(evaluation.EntryID, evaluation.ChallengeID)); err != nil {
			return err
		}
		if len(draftIDs) > 0 {
			if err := q.JudgingAdminDraftsDelete(ctx, draftIDs); err != nil {
				return err
			}
		}
		if err := q.JudgingAdminEvaluationDelete(ctx, m.EvaluationId); err != nil {
			return err
		}
		cleared, err := q.JudgingAdminDraftPlacingsDelete(ctx, m.HackathonId)
		drafts, placings = len(draftIDs), int(cleared)
		return err
	})
	if err != nil {
		return nil, err
	}

	s.record(ctx, "judging.reopenGrade", m.EvaluationId, dbq.SecuritySeverityCritical, map[string]any{
		"hackathonId": m.HackathonId, "entryId": evaluation.EntryID, "challengeId": evaluation.ChallengeID,
		"judgeId": evaluation.JudgeID, "revision": evaluation.Revision, "wasComplete": evaluation.IsComplete,
		"draftsDeleted": drafts, "placingsDeleted": placings,
	})
	return connect.NewResponse(&queryv1.JudgingAdminServiceReopenGradeResponse{Reopened: true, Drafts: rpc.N32(drafts), Placings: rpc.N32(placings)}), nil
}
