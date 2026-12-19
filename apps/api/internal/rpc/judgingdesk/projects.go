package judgingdesk

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
	"github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// tagsOf is the opted-in challenges of each entry a judge may see, as tags.
func tagsOf(ctx context.Context, db dbq.DBTX, judge *judging.Principal, challenges []dbq.JudgingChallenge, entryIDs []string) (map[string][]*queryv1.JudgingDeskServiceTag, error) {
	tags := map[string][]*queryv1.JudgingDeskServiceTag{}
	if len(entryIDs) == 0 {
		return tags, nil
	}
	visible := map[string]bool{}
	if judge.Kind == judging.KindGuest {
		visible = grade.GuestScope(challenges, judge.RoomChallengeID)
	} else {
		for _, c := range challenges {
			visible[c.ID] = true
		}
	}
	labels := labelOf(challenges)
	rows, err := dbq.New(db).DeskTags(ctx, entryIDs)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if visible[row.ChallengeID] {
			tags[row.EntryID] = append(tags[row.EntryID], &queryv1.JudgingDeskServiceTag{Id: row.ChallengeID, Label: labels[row.ChallengeID]})
		}
	}
	return tags, nil
}

// presentation is a project's slot, with who it is assigned to for the timing rules.
type presentation struct {
	dbq.DeskPresentationsRow
	slot *judging.SlotMinutes
}

func (p presentation) appointment() *judging.TimingAppointment {
	return &judging.TimingAppointment{ID: p.ID, StartsAt: p.StartsAt, DeadlineAt: p.DeadlineAt, AssignedJudgeID: p.AssignedJudgeID, Slot: p.slot}
}

// standing orders projects by what the judge can still do: theirs and open ones,
// then those another judge is grading or holds, then those another judge graded.
func standing(state grade.GradingState) int {
	switch state {
	case grade.StateGraded:
		return 2
	case grade.StateInProgress, grade.StateReserved:
		return 1
	}
	return 0
}

// Projects is the projects to judge for one challenge. By default: in presentation
// order, only those presenting in the judge's room, not yet judged by them. Each says
// whether it is still open to grade: a project is graded once, so one another judge
// graded or holds is listed after the open ones, as is one still reserved for the
// judge assigned to it, with when it opens. Presentations assigned to this judge
// come first, marked as theirs.
func (s *Service) Projects(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceProjectsRequest]) (*connect.Response[queryv1.JudgingDeskServiceProjectsResponse], error) {
	m := req.Msg
	hackathonID := m.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, false)
	if err != nil {
		return nil, err
	}
	search := jstext.Trim(m.GetSearch())
	if jstext.UTF16Len(search) > 100 {
		return nil, rpc.Invalid(rpc.Violation{Field: "search", Message: "value length must be at most 100 characters"})
	}
	// Left out, a judge's judged projects are hidden and only their room's are listed.
	hideJudged, inMyRoomOnly, sortByTitle := m.HideJudged == nil || *m.HideJudged, m.InMyRoomOnly == nil || *m.InMyRoomOnly, m.GetSort() == "title"

	at := rpc.Now()
	if err := grade.ReconcileDueDrafts(ctx, s.db, hackathonID, at); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	challenges, err := q.GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	seat, err := grade.SeatOf(ctx, s.db, judge.JudgeID, challenges)
	if err != nil {
		return nil, err
	}
	challenge, err := grade.EvaluatedChallenge(judge, challenges, m.GetChallengeId(), seat)
	if err != nil {
		return nil, err
	}
	mode := modeOf(challenges, challenge)
	schedule, err := q.GradeSchedule(ctx, hackathonID)
	hasSchedule := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// Why the room filter is or is not applied, so the desk can say so.
	roomFilter := "applied"
	switch {
	case !inMyRoomOnly:
		roomFilter = "off"
	case !hasSchedule || mode != judging.ModeScheduled:
		roomFilter = "untimed"
	case seat == nil || seat.ChallengeID != challenge.ID:
		roomFilter = "no-room"
	}

	prizeID := cmp.Or(m.GetChallengeId(), challenge.ID)
	find := dbq.DeskEntriesParams{ChallengeID: prizeID, HackathonID: hackathonID}
	if search != "" {
		find.Search = new(points.LikeEscape(search))
	}
	entries, err := q.DeskEntries(ctx, find)
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingDeskServiceProjectsResponse{
		Challenge:  &queryv1.JudgingDeskServiceChallenge{Id: challenge.ID, Label: challenge.Label, Mode: mode},
		RoomFilter: roomFilter,
		ServerNow:  rpc.TS(rpc.Now()),
	}
	if len(entries) == 0 {
		return connect.NewResponse(res), nil
	}
	entryIDs := make([]string, len(entries))
	for i, entry := range entries {
		entryIDs[i] = entry.ID
	}

	var presentations []dbq.DeskPresentationsRow
	if hasSchedule {
		presentations, err = q.DeskPresentations(ctx, dbq.DeskPresentationsParams{ScheduleID: schedule.ID, ChallengeID: challenge.ID, EntryIds: entryIDs})
		if err != nil {
			return nil, err
		}
	}
	// Every judge's, to tell which projects someone has: a judge is only ever shown
	// their own.
	evaluations, err := q.DeskEvaluations(ctx, dbq.DeskEvaluationsParams{HackathonID: hackathonID, ChallengeID: challenge.ID, EntryIds: entryIDs})
	if err != nil {
		return nil, err
	}
	drafts, err := q.GradeQueueDrafts(ctx, dbq.GradeQueueDraftsParams{ChallengeID: challenge.ID, EntryIds: entryIDs})
	if err != nil {
		return nil, err
	}
	tags, err := tagsOf(ctx, s.db, judge, challenges, entryIDs)
	if err != nil {
		return nil, err
	}
	// One yes or no per project and nothing else. Who was flagged and why is for
	// organizers; this list is polled by every judge, guests included.
	flagged, err := checkin.FlaggedEntryIDs(ctx, s.db, hackathonID, entryIDs)
	if err != nil {
		return nil, err
	}

	presentationOf := map[string]presentation{}
	for _, row := range presentations {
		presentationOf[row.EntryID] = presentation{row, &judging.SlotMinutes{SetupMinutes: schedule.SetupMinutes, JudgingMinutes: schedule.JudgingMinutes}}
	}
	evaluationOf := map[string]dbq.DeskEvaluationsRow{}
	heldEvaluations := make([]grade.EntryEvaluation, len(evaluations))
	for i, e := range evaluations {
		heldEvaluations[i] = grade.EntryEvaluation{EntryID: e.EntryID, JudgeID: e.JudgeID}
		if e.JudgeID == judge.JudgeID {
			evaluationOf[e.EntryID] = e
		}
	}
	// A draft the judge has saved to. Opening a project makes an empty one
	// (StartGrading), and that is not a draft saved.
	drafted := map[string]bool{}
	heldDrafts := make([]grade.EntryDraft, len(drafts))
	for i, d := range drafts {
		heldDrafts[i] = grade.EntryDraft{EntryID: d.EntryID, JudgeID: d.JudgeID, UpdatedAt: d.UpdatedAt, DeadlineAt: d.DeadlineAt}
		if d.JudgeID == judge.JudgeID && d.Revision > 0 {
			drafted[d.EntryID] = true
		}
	}

	// A scheduled challenge's presentation assigned to another judge is kept for
	// them until its takeover time. Never says which judge.
	at = rpc.Now()
	timed := hasSchedule && mode == judging.ModeScheduled
	reserved, isReserved := map[string]*time.Time{}, map[string]bool{}
	if timed {
		for entryID, p := range presentationOf {
			if until := judging.ReservedUntil(p.appointment(), judge.JudgeID, at); until != nil {
				reserved[entryID], isReserved[entryID] = until, true
			}
		}
	}
	states := grade.States(judge.JudgeID, entryIDs, heldEvaluations, heldDrafts, at, isReserved)

	var inView []dbq.DeskEntriesRow
	for _, entry := range entries {
		if roomFilter == "applied" && presentationOf[entry.ID].RoomID != seat.RoomID {
			continue
		}
		inView = append(inView, entry)
	}
	// Judged means the evaluation counts, as placings count it: every rating in,
	// written response or not. One missing a rating is not hidden.
	for _, entry := range inView {
		if evaluationOf[entry.ID].Counted {
			res.JudgedCount++
		}
	}

	type listed struct {
		item *queryv1.JudgingDeskServiceProjectItem
		// startsAt is when its presentation starts; nil with none.
		startsAt *time.Time
		state    grade.GradingState
	}
	var projects []listed
	for _, entry := range inView {
		evaluation, judged := evaluationOf[entry.ID]
		if hideJudged && judged && evaluation.Counted {
			continue
		}
		item := &queryv1.JudgingDeskServiceProjectItem{
			Id: entry.ID, Title: entry.Title, ParticipantCount: entry.ParticipantCount,
			Challenges: tags[entry.ID], Flagged: flagged[entry.ID], HasDraft: drafted[entry.ID],
			Grading: string(states[entry.ID]),
		}
		var startsAt *time.Time
		if p, ok := presentationOf[entry.ID]; ok {
			startsAt = &p.StartsAt
			item.Presentation = &queryv1.JudgingDeskServicePresentation{
				Id: p.ID, RoomId: p.RoomID, RoomName: p.RoomName, BuildingName: p.BuildingName,
				StartsAt: rpc.TS(p.StartsAt), DeadlineAt: rpc.TS(p.DeadlineAt), EndsAt: rpc.TS(p.EndsAt),
			}
			item.AssignedToYou = timed && p.AssignedJudgeID != nil && *p.AssignedJudgeID == judge.JudgeID
		}
		if judged {
			item.MyEvaluation = &queryv1.JudgingDeskServiceMyEvaluation{Revision: evaluation.Revision, Counted: evaluation.Counted}
		}
		// When a reserved project opens to this judge.
		if states[entry.ID] == grade.StateReserved {
			item.ReservedUntil = rpc.TSPtr(reserved[entry.ID])
		}
		projects = append(projects, listed{item, startsAt, states[entry.ID]})
	}

	// Nothing is timed here, so open projects follow the judge's own queue, the order
	// Grade next project walks: the natural pick is the fair one.
	var queued map[string]int
	if !sortByTitle && (!hasSchedule || mode != judging.ModeScheduled) {
		var open []string
		for _, p := range projects {
			if p.state == grade.StateOpen {
				open = append(open, p.item.Id)
			}
		}
		queued = map[string]int{}
		for place, id := range grade.QueueOrder(judge.JudgeID, challenge.ID, open) {
			queued[id] = place
		}
	}
	slices.SortStableFunc(projects, func(a, b listed) int {
		if c := standing(a.state) - standing(b.state); c != 0 {
			return c
		}
		switch {
		case queued != nil:
			// The judge's own come first, then the open ones in queue order.
			if c := boolInt(b.state == grade.StateMine) - boolInt(a.state == grade.StateMine); c != 0 {
				return c
			}
			at, aok := queued[a.item.Id]
			bt, bok := queued[b.item.Id]
			if aok && bok && at != bt {
				return at - bt
			}
		case !sortByTitle:
			// Their own assigned presentations lead, in start order.
			if c := boolInt(b.item.AssignedToYou) - boolInt(a.item.AssignedToYou); c != 0 {
				return c
			}
			switch {
			case a.startsAt != nil && b.startsAt != nil:
				if c := a.startsAt.Compare(*b.startsAt); c != 0 {
					return c
				}
			case a.startsAt != nil:
				return -1
			case b.startsAt != nil:
				return 1
			}
		}
		return jstext.LocaleCompare(a.item.Title, b.item.Title)
	})
	for _, p := range projects {
		res.Projects = append(res.Projects, p.item)
	}
	return connect.NewResponse(res), nil
}

// Itinerary is the presentations assigned to this judge that have not ended, soonest
// first: what they are to judge and where to go for it. Only the judge's own; whether
// another judge graded or took one over is told without saying who. A project has no
// table of its own here: a table is a room whose kind says so.
func (s *Service) Itinerary(ctx context.Context, req *connect.Request[queryv1.JudgingDeskServiceItineraryRequest]) (*connect.Response[queryv1.JudgingDeskServiceItineraryResponse], error) {
	hackathonID := req.Msg.HackathonId
	judge, err := s.judge(ctx, req.Header(), hackathonID, false)
	if err != nil {
		return nil, err
	}
	if err := grade.ReconcileDueDrafts(ctx, s.db, hackathonID, rpc.Now()); err != nil {
		return nil, err
	}
	if s.rebalance != nil {
		s.rebalance(ctx, hackathonID, rpc.Now())
	}

	at := rpc.Now()
	res := &queryv1.JudgingDeskServiceItineraryResponse{ServerNow: rpc.TS(at)}
	q := dbq.New(s.db)
	schedule, err := q.GradeSchedule(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(res), nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := q.DeskItinerary(ctx, dbq.DeskItineraryParams{ScheduleID: schedule.ID, JudgeID: &judge.JudgeID, Now: at})
	if err != nil || len(rows) == 0 {
		return connect.NewResponse(res), err
	}

	challenges, err := q.GradeChallenges(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	labels := labelOf(challenges)
	roomID := judge.RoomID
	if judge.Kind == judging.KindMember {
		seat, err := grade.SeatOf(ctx, s.db, judge.JudgeID, challenges)
		if err != nil {
			return nil, err
		}
		roomID = ""
		if seat != nil {
			roomID = seat.RoomID
		}
	}

	var entryIDs []string
	for _, row := range rows {
		if !slices.Contains(entryIDs, row.EntryID) {
			entryIDs = append(entryIDs, row.EntryID)
		}
	}
	evaluations, err := q.DeskItineraryEvaluations(ctx, entryIDs)
	if err != nil {
		return nil, err
	}
	drafts, err := q.DeskItineraryDrafts(ctx, entryIDs)
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		var graders []string
		var holders []grade.Draft
		for _, e := range evaluations {
			if e.EntryID == row.EntryID && e.ChallengeID == row.ChallengeID {
				graders = append(graders, e.JudgeID)
			}
		}
		for _, d := range drafts {
			if d.EntryID == row.EntryID && d.ChallengeID == row.ChallengeID {
				holders = append(holders, grade.Draft{JudgeID: d.JudgeID, UpdatedAt: d.UpdatedAt, DeadlineAt: d.DeadlineAt})
			}
		}
		res.Presentations = append(res.Presentations, &queryv1.JudgingDeskServiceItineraryItem{
			Id: row.ID, EntryId: row.EntryID, ChallengeId: row.ChallengeID, Title: row.Title,
			RoomId: row.RoomID, RoomName: row.RoomName, RoomKind: row.RoomKind, BuildingName: row.BuildingName,
			StartsAt: rpc.TS(row.StartsAt), DeadlineAt: rpc.TS(row.DeadlineAt), ChallengeLabel: labels[row.ChallengeID],
			// Graded by anyone: nothing is left to do for it.
			Graded: len(graders) > 0,
			// Another judge started it after the takeover time.
			TakenOver: grade.StateOf(judge.JudgeID, graders, holders, at, false) == grade.StateInProgress,
			InRoom:    row.RoomID == roomID,
		})
	}
	return connect.NewResponse(res), nil
}
