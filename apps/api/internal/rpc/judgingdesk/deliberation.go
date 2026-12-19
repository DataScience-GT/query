package judgingdesk

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// The judge's private shortlist: sections of projects with notes. Writes need judging
// open, like evaluations.

const alreadyListed = "That project is already in this section."

// shortlist runs a deliberation write: judging open, the judge still seated. check,
// when not nil, validates the rest of the request once the judge is let in.
func (s *Service) shortlist(ctx context.Context, h http.Header, hackathonID string, check func() error, write func(judge *judging.Principal, tx pgx.Tx) error) error {
	judge, err := s.judge(ctx, h, hackathonID, true)
	if err != nil {
		return err
	}
	if check != nil {
		if err := check(); err != nil {
			return err
		}
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := grade.AssertJudgingOpen(ctx, tx, hackathonID); err != nil {
			return err
		}
		if err := grade.AssertGuestSeated(ctx, tx, judge, rpc.Now()); err != nil {
			return err
		}
		return write(judge, tx)
	})
}

// titled is the check that raw is a section's name, 1 to 80 characters once trimmed,
// and keeps it trimmed in *name.
func titled(raw string, name *string) func() error {
	return func() (err error) {
		*name, err = text("title", raw, 80, "Give the section a name.", "Keep section names under 80 characters.")
		return err
	}
}

// ownedSection is the judge's section, locked.
func ownedSection(ctx context.Context, q *dbq.Queries, judgeID, sectionID string) (string, error) {
	id, err := q.DeskSectionOwned(ctx, dbq.DeskSectionOwnedParams{ID: sectionID, JudgeID: judgeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", rpc.NotFound("That section is gone. Reload your shortlist.")
	}
	return id, err
}

// ownedRow is the judge's shortlist row, locked.
func ownedRow(ctx context.Context, q *dbq.Queries, judgeID, rowID string) (dbq.DeskRowOwnedRow, error) {
	row, err := q.DeskRowOwned(ctx, dbq.DeskRowOwnedParams{ID: rowID, JudgeID: judgeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, rpc.NotFound("That project is no longer on your shortlist. Reload it.")
	}
	return row, err
}

// appendOrder is the display order for a row added to the end of a section.
func appendOrder(ctx context.Context, q *dbq.Queries, sectionID string) (int32, error) {
	orders, err := q.DeskRowOrders(ctx, sectionID)
	return grade.NextOrder(orders), err
}

// DeliberationList is the judge's shortlist.
func (s *Service) DeliberationList(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationListRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationListResponse], error) {
	judge, err := s.judge(ctx, req.Header(), req.Msg.HackathonId, false)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	sections, err := q.DeskSections(ctx, judge.JudgeID)
	if err != nil {
		return nil, err
	}
	res := &queryv1.JudgingDeskServiceDeliberationListResponse{}
	if len(sections) == 0 {
		return connect.NewResponse(res), nil
	}
	ids := make([]string, len(sections))
	for i, section := range sections {
		ids[i] = section.ID
	}
	rows, err := q.DeskSectionRows(ctx, ids)
	if err != nil {
		return nil, err
	}

	groups := grade.GroupSections(sections, rows,
		func(s dbq.DeskSectionsRow) (string, int32) { return s.ID, s.DisplayOrder },
		func(r dbq.DeskSectionRowsRow) (string, int32) { return r.SectionID, r.DisplayOrder })
	for _, group := range groups {
		section := &queryv1.JudgingDeskServiceSection{Id: group.Section.ID, Title: group.Section.Title, DisplayOrder: group.Section.DisplayOrder}
		for _, row := range group.Entries {
			section.Entries = append(section.Entries, &queryv1.JudgingDeskServiceShortlisted{
				Id: row.ID, SectionId: row.SectionID, EntryId: row.EntryID, Note: row.Note, DisplayOrder: row.DisplayOrder,
				Title: row.Title, Withdrawn: row.DeletedAt != nil,
			})
		}
		res.Items = append(res.Items, section)
	}
	return connect.NewResponse(res), nil
}

// DeliberationAddSection adds a section to the end of the judge's shortlist.
func (s *Service) DeliberationAddSection(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationAddSectionRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationAddSectionResponse], error) {
	res := &queryv1.JudgingDeskServiceDeliberationAddSectionResponse{}
	var title string
	err := s.shortlist(ctx, req.Header(), req.Msg.HackathonId, titled(req.Msg.Title, &title), func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		orders, err := q.DeskSectionOrders(ctx, judge.JudgeID)
		if err != nil {
			return err
		}
		section, err := q.DeskSectionInsert(ctx, dbq.DeskSectionInsertParams{JudgeID: judge.JudgeID, Title: title, DisplayOrder: grade.NextOrder(orders)})
		res.Id, res.Title = section.ID, section.Title
		return err
	})
	return respond(res, err)
}

// DeliberationRenameSection renames a section.
func (s *Service) DeliberationRenameSection(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationRenameSectionRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationRenameSectionResponse], error) {
	res := &queryv1.JudgingDeskServiceDeliberationRenameSectionResponse{}
	var title string
	err := s.shortlist(ctx, req.Header(), req.Msg.HackathonId, titled(req.Msg.Title, &title), func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		id, err := ownedSection(ctx, q, judge.JudgeID, req.Msg.SectionId)
		if err != nil {
			return err
		}
		res.Id, res.Title = id, title
		return q.DeskSectionRename(ctx, dbq.DeskSectionRenameParams{ID: id, Title: title})
	})
	return respond(res, err)
}

// DeliberationRemoveSection takes the section's projects and notes with it.
func (s *Service) DeliberationRemoveSection(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationRemoveSectionRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationRemoveSectionResponse], error) {
	res := &queryv1.JudgingDeskServiceDeliberationRemoveSectionResponse{}
	err := s.shortlist(ctx, req.Header(), req.Msg.HackathonId, nil, func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		id, err := ownedSection(ctx, q, judge.JudgeID, req.Msg.SectionId)
		if err != nil {
			return err
		}
		res.Removed = true
		return q.DeskSectionDelete(ctx, id)
	})
	return respond(res, err)
}

// DeliberationReorderSections puts the sections in the order given.
func (s *Service) DeliberationReorderSections(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationReorderSectionsRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationReorderSectionsResponse], error) {
	res := &queryv1.JudgingDeskServiceDeliberationReorderSectionsResponse{}
	err := s.shortlist(ctx, req.Header(), req.Msg.HackathonId, nil, func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		current, err := q.DeskSectionsLock(ctx, judge.JudgeID)
		if err != nil {
			return err
		}
		if !grade.IsReordering(current, req.Msg.SectionIds) {
			return rpc.Conflict("Your sections changed in another window. Reload, then reorder again.")
		}
		for place, id := range req.Msg.SectionIds {
			if err := q.DeskSectionPlace(ctx, dbq.DeskSectionPlaceParams{ID: id, DisplayOrder: int32(place)}); err != nil {
				return err
			}
		}
		res.Reordered = true
		return nil
	})
	return respond(res, err)
}

// DeliberationAdd puts a project on a section. Only a project the judge has finished: a
// shortlist ranks what they saw. Finished is what placings count: every rating in,
// written response or not.
func (s *Service) DeliberationAdd(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationAddRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationAddResponse], error) {
	m := req.Msg
	res := &queryv1.JudgingDeskServiceDeliberationAddResponse{}
	err := s.shortlist(ctx, req.Header(), m.HackathonId, nil, func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		section, err := ownedSection(ctx, q, judge.JudgeID, m.SectionId)
		if err != nil {
			return err
		}
		_, err = q.DeskFinished(ctx, dbq.DeskFinishedParams{JudgeID: judge.JudgeID, EntryID: m.EntryId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.PreconditionFailed("Finish judging this project before you add it to your shortlist.")
		}
		if err != nil {
			return err
		}
		order, err := appendOrder(ctx, q, section)
		if err != nil {
			return err
		}
		res.Id, err = q.DeskRowInsert(ctx, dbq.DeskRowInsertParams{SectionID: section, EntryID: m.EntryId, Note: jstext.Trim(m.GetNote()), DisplayOrder: order})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.Conflict(alreadyListed)
		}
		return err
	})
	return respond(res, err)
}

// DeliberationRemove takes a project off the shortlist.
func (s *Service) DeliberationRemove(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationRemoveRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationRemoveResponse], error) {
	res := &queryv1.JudgingDeskServiceDeliberationRemoveResponse{}
	err := s.shortlist(ctx, req.Header(), req.Msg.HackathonId, nil, func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		row, err := ownedRow(ctx, q, judge.JudgeID, req.Msg.RowId)
		if err != nil {
			return err
		}
		res.Removed = true
		return q.DeskRowDelete(ctx, row.ID)
	})
	return respond(res, err)
}

// DeliberationMove moves a project to the end of another section, note and all.
func (s *Service) DeliberationMove(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationMoveRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationMoveResponse], error) {
	m := req.Msg
	res := &queryv1.JudgingDeskServiceDeliberationMoveResponse{}
	err := s.shortlist(ctx, req.Header(), m.HackathonId, nil, func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		row, err := ownedRow(ctx, q, judge.JudgeID, m.RowId)
		if err != nil || row.SectionID == m.SectionId {
			return err
		}
		target, err := ownedSection(ctx, q, judge.JudgeID, m.SectionId)
		if err != nil {
			return err
		}
		_, err = q.DeskRowListed(ctx, dbq.DeskRowListedParams{SectionID: target, EntryID: row.EntryID})
		if err == nil {
			return rpc.Conflict(alreadyListed)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		order, err := appendOrder(ctx, q, target)
		if err != nil {
			return err
		}
		res.Moved = true
		return q.DeskRowMove(ctx, dbq.DeskRowMoveParams{ID: row.ID, SectionID: target, DisplayOrder: order})
	})
	return respond(res, err)
}

// DeliberationReorder puts a section's projects in the order given.
func (s *Service) DeliberationReorder(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationReorderRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationReorderResponse], error) {
	m := req.Msg
	res := &queryv1.JudgingDeskServiceDeliberationReorderResponse{}
	err := s.shortlist(ctx, req.Header(), m.HackathonId, nil, func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		section, err := ownedSection(ctx, q, judge.JudgeID, m.SectionId)
		if err != nil {
			return err
		}
		current, err := q.DeskRowsLock(ctx, section)
		if err != nil {
			return err
		}
		if !grade.IsReordering(current, m.RowIds) {
			return rpc.Conflict("This section changed in another window. Reload, then reorder again.")
		}
		for place, id := range m.RowIds {
			if err := q.DeskRowPlace(ctx, dbq.DeskRowPlaceParams{ID: id, DisplayOrder: int32(place)}); err != nil {
				return err
			}
		}
		res.Reordered = true
		return nil
	})
	return respond(res, err)
}

// DeliberationSetNote sets the note on a shortlisted project.
func (s *Service) DeliberationSetNote(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceDeliberationSetNoteRequest]) (*connect.Response[queryv1.JudgingDeskServiceDeliberationSetNoteResponse], error) {
	m := req.Msg
	res := &queryv1.JudgingDeskServiceDeliberationSetNoteResponse{}
	err := s.shortlist(ctx, req.Header(), m.HackathonId, nil, func(judge *judging.Principal, tx pgx.Tx) error {
		q := dbq.New(tx)
		row, err := ownedRow(ctx, q, judge.JudgeID, m.RowId)
		if err != nil {
			return err
		}
		res.Id, res.Note = row.ID, m.Note
		return q.DeskRowNote(ctx, dbq.DeskRowNoteParams{ID: row.ID, Note: m.Note})
	})
	return respond(res, err)
}

// respond is the connect response of a write that filled res, or its error.
func respond[T any](res *T, err error) (*connect.Response[T], error) {
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}
