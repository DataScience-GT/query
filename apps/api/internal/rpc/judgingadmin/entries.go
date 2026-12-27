package judgingadmin

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/judging/intake"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
)

// likeEscape makes % and _ in a search box text, not wildcards.
var likeEscape = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`)

// ListEntries is a page of the edition's projects, with their people, challenges,
// counts and check-in flags. The flags name other people, so this is organiser-only
// and never part of a cached payload.
func (s *Service) ListEntries(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceListEntriesRequest]) (*connect.Response[queryv1.JudgingAdminServiceListEntriesResponse], error) {
	m := req.Msg
	var form initiative.Form
	search := form.Optional("search", m.Search, 200)
	if err := form.Err(); err != nil {
		return nil, err
	}
	filter := dbq.JudgingAdminEntriesCountParams{
		HackathonID: m.HackathonId, Source: cmp.Or(m.GetSource(), "all"), Status: cmp.Or(m.GetStatus(), "live"), ChallengeID: m.ChallengeId,
	}
	// A bug tester gets no addresses, and cannot search by one.
	blind := rpc.IsBugTester(ctx)
	filter.HideEmail = blind
	if search != nil && *search != "" {
		filter.Pattern = new("%" + likeEscape.Replace(*search) + "%")
	}
	q := dbq.New(s.pool)

	// Settled before the query so the filter narrows the page and the total together
	// instead of thinning out a page afterwards.
	if m.GetFlagged() {
		live, err := q.JudgingAdminLiveEntryIDs(ctx, m.HackathonId)
		if err != nil {
			return nil, err
		}
		flagged, err := checkin.FlaggedEntryIDs(ctx, s.pool, m.HackathonId, live)
		if err != nil {
			return nil, err
		}
		filter.OnlyIds = []string{}
		for id := range flagged {
			filter.OnlyIds = append(filter.OnlyIds, id)
		}
	}

	page, pageSize := cmp.Or(m.GetPage(), 1), cmp.Or(m.GetPageSize(), 50)
	total, err := q.JudgingAdminEntriesCount(ctx, filter)
	if err != nil {
		return nil, err
	}
	rows, err := q.JudgingAdminEntriesPage(ctx, dbq.JudgingAdminEntriesPageParams{
		HackathonID: filter.HackathonID, Source: filter.Source, Status: filter.Status, OnlyIds: filter.OnlyIds,
		HideEmail:   filter.HideEmail,
		ChallengeID: filter.ChallengeID, Pattern: filter.Pattern, Skip: (page - 1) * pageSize, PageSize: pageSize,
	})
	if err != nil {
		return nil, err
	}

	res := &queryv1.JudgingAdminServiceListEntriesResponse{Total: total, Page: page, PageSize: pageSize, Entries: []*queryv1.JudgingAdminServiceEntry{}}
	if len(rows) == 0 {
		return connect.NewResponse(res), nil
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	members, memberships, appointments, evaluations, flags, err := s.entryDetails(ctx, m.HackathonId, ids)
	if err != nil {
		return nil, err
	}

	if blind {
		for _, team := range members {
			for _, member := range team {
				member.Email, member.Name = "", rpc.HideAddress(member.Name)
			}
		}
	}

	for _, r := range rows {
		entry := &queryv1.JudgingAdminServiceEntry{
			Id: r.ID, Source: r.Source, SourceProjectId: r.SourceProjectID, Title: r.Title, SubmissionUrl: r.SubmissionUrl,
			Description: r.Description, DemoLinks: r.DemoLinks, VideoUrl: r.VideoUrl, Technologies: r.Technologies,
			Universities: r.Universities, PrizeCategories: r.PrizeCategories, ParticipantCount: r.ParticipantCount,
			SubmittedAt: rpc.TSPtr(r.SubmittedAt), DeletedAt: rpc.TSPtr(r.DeletedAt), PrizeIneligible: r.PrizeIneligible, CreatedAt: rpc.TS(r.CreatedAt),
			Appointments: appointments[r.ID], CompleteEvaluations: evaluations[r.ID],
			Members: members[r.ID], Challenges: memberships[r.ID], CheckInFlags: []*queryv1.JudgingAdminServiceCheckInFlag{},
		}
		for _, f := range flags[r.ID] {
			name := f.ParticipantName
			if blind {
				name = rpc.HideAddress(name)
			}
			entry.CheckInFlags = append(entry.CheckInFlags, &queryv1.JudgingAdminServiceCheckInFlag{
				Id: f.ID, ParticipantName: name, Rule: f.Rule, EventName: f.EventName,
				ConflictEventName: f.ConflictEventName, Method: f.Method, Attempts: f.Attempts,
				CreatedAt: rpc.TS(f.CreatedAt), LastAttemptAt: rpc.TS(f.LastAttemptAt), Dismissed: f.Dismissed,
			})
		}
		res.Entries = append(res.Entries, entry)
	}
	return connect.NewResponse(res), nil
}

// entryDetails is what a page of projects carries besides their own columns, by
// project id.
func (s *Service) entryDetails(ctx context.Context, hackathonID string, ids []string) (
	members map[string][]*queryv1.JudgingAdminServiceEntryMember, memberships map[string][]*queryv1.JudgingAdminServiceEntryChallenge,
	appointments, evaluations map[string]int32, flags map[string][]*checkin.FlagView, err error,
) {
	q := dbq.New(s.pool)
	memberRows, err := q.JudgingAdminEntryMembers(ctx, ids)
	if err != nil {
		return
	}
	members = map[string][]*queryv1.JudgingAdminServiceEntryMember{}
	for _, r := range memberRows {
		members[r.EntryID] = append(members[r.EntryID], &queryv1.JudgingAdminServiceEntryMember{
			Id: r.ID, Name: r.Name, Email: r.Email, Linked: r.Linked, ClaimedAt: rpc.TSPtr(r.ClaimedAt), Invited: r.Invited,
		})
	}
	membershipRows, err := q.JudgingAdminEntryMemberships(ctx, ids)
	if err != nil {
		return
	}
	memberships = map[string][]*queryv1.JudgingAdminServiceEntryChallenge{}
	for _, r := range membershipRows {
		memberships[r.EntryID] = append(memberships[r.EntryID], &queryv1.JudgingAdminServiceEntryChallenge{
			ChallengeId: r.ChallengeID, IsOptIn: r.IsOptIn, Label: r.Label, IsGroup: r.IsGroup, IsGeneral: r.IsGeneral,
		})
	}
	appointmentRows, err := q.JudgingAdminEntryAppointments(ctx, ids)
	if err != nil {
		return
	}
	appointments = map[string]int32{}
	for _, r := range appointmentRows {
		appointments[r.EntryID] = r.Total
	}
	evaluationRows, err := q.JudgingAdminEntryEvaluations(ctx, dbq.JudgingAdminEntryEvaluationsParams{EntryIds: ids, HackathonID: hackathonID})
	if err != nil {
		return
	}
	evaluations = map[string]int32{}
	for _, r := range evaluationRows {
		evaluations[r.EntryID] = r.Total
	}
	flags, err = checkin.FlagsForEntries(ctx, s.pool, hackathonID, ids)
	return
}

// SetEntryChallenges sets the challenges a project opted into. Group and general
// memberships follow. A challenge the project already presented or was scored in
// cannot be taken away.
func (s *Service) SetEntryChallenges(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSetEntryChallengesRequest]) (*connect.Response[queryv1.JudgingAdminServiceSetEntryChallengesResponse], error) {
	var hackathonID string
	var keep []string
	var dropped int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		entry, err := intake.LockEntry(ctx, tx, req.Msg.EntryId)
		if err != nil {
			return err
		}
		hackathonID = entry.HackathonID
		if entry.DeletedAt != nil {
			return rpc.BadRequest("Restore the project before changing its challenges.")
		}

		challenges, err := intake.ReadChallenges(ctx, tx, hackathonID)
		if err != nil {
			return err
		}
		labelOf := func(id string) (dbq.JudgingChallenge, bool) {
			i := slices.IndexFunc(challenges, func(c dbq.JudgingChallenge) bool { return c.ID == id })
			if i < 0 {
				return dbq.JudgingChallenge{}, false
			}
			return challenges[i], true
		}
		var chosen []string
		for _, id := range req.Msg.ChallengeIds {
			if slices.Contains(chosen, id) {
				continue
			}
			challenge, ok := labelOf(id)
			if !ok {
				return rpc.BadRequest("One of those challenges is not part of this hackathon.")
			}
			if challenge.IsGroup {
				return rpc.BadRequest(challenge.Label + " is a group. Pick challenges; group membership follows from them.")
			}
			chosen = append(chosen, id)
		}

		optIns := make([]intake.Membership, len(chosen))
		for i, id := range chosen {
			optIns[i] = intake.Membership{EntryID: entry.ID, ChallengeID: id}
		}
		derived := intake.DerivedMemberships(optIns, []string{entry.ID}, challenges)
		keep = slices.Clone(chosen)
		for _, d := range derived {
			if !slices.Contains(keep, d.ChallengeID) {
				keep = append(keep, d.ChallengeID)
			}
		}

		q := dbq.New(tx)
		current, err := q.JudgingAdminEntryChallengeIDs(ctx, entry.ID)
		if err != nil {
			return err
		}
		droppedIDs := slices.DeleteFunc(current, func(id string) bool { return slices.Contains(keep, id) })
		dropped = len(droppedIDs)
		if dropped > 0 {
			used, err := q.JudgingAdminUsedChallenge(ctx, dbq.JudgingAdminUsedChallengeParams{ForEntry: entry.ID, ChallengeIds: droppedIDs})
			if err == nil {
				name := "One of those challenges"
				if c, ok := labelOf(used); ok {
					name = c.Label
				}
				return rpc.Conflict(name + " already has a presentation or a judge's scores for this project, so it stays.")
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}

		if err := q.JudgingAdminEntryChallengesDelete(ctx, entry.ID); err != nil {
			return err
		}
		memberIDs := slices.Clone(chosen)
		isOptIn := slices.Repeat([]bool{true}, len(chosen))
		for _, d := range derived {
			memberIDs = append(memberIDs, d.ChallengeID)
			isOptIn = append(isOptIn, false)
		}
		if len(memberIDs) > 0 {
			if _, err := tx.Exec(ctx, entryChallengesInsert, entry.ID, hackathonID, memberIDs, isOptIn); err != nil {
				return err
			}
		}

		categories := []string{}
		for _, id := range chosen {
			if c, _ := labelOf(id); !c.IsGeneral {
				categories = append(categories, c.Label)
			}
		}
		slices.SortStableFunc(categories, jstext.LocaleCompare)
		return q.JudgingAdminEntryPrizeCategories(ctx, dbq.JudgingAdminEntryPrizeCategoriesParams{PrizeCategories: categories, Now: s.clock(), ID: entry.ID})
	})
	if err != nil {
		return nil, err
	}

	if dropped > 0 {
		s.record(ctx, "judging.setEntryChallenges", req.Msg.EntryId, "", map[string]any{
			"hackathonId": hackathonID, "challenges": len(keep), "dropped": dropped,
		})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceSetEntryChallengesResponse{ChallengeIds: keep}), nil
}

// entryChallengesInsert puts a project in each challenge; opted says which it chose.
const entryChallengesInsert = `INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id, is_opt_in)
SELECT $1::uuid, t.challenge_id, $2::uuid, t.opted
FROM unnest($3::uuid[], $4::bool[]) AS t(challenge_id, opted)`

// RemoveEntry takes a project out of judging. Its evaluations stay, pointing at it. A
// portal submission removed here cannot be resubmitted by its team.
func (s *Service) RemoveEntry(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceRemoveEntryRequest]) (*connect.Response[queryv1.JudgingAdminServiceRemoveEntryResponse], error) {
	var entry dbq.JudgingEntry
	var removed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if entry, err = intake.LockEntry(ctx, tx, req.Msg.EntryId); err != nil || entry.DeletedAt != nil {
			return err
		}
		q := dbq.New(tx)
		scheduled, err := q.JudgingAdminEntryAppointmentCount(ctx, entry.ID)
		if err != nil {
			return err
		}
		if scheduled > 0 {
			return rpc.PreconditionFailed(entry.Title + " is on the saved schedule (" + jstext.Plural(int(scheduled), "presentation", "presentations") + "). If the team withdrew, mark it ineligible for prizes instead.")
		}
		removed = true
		return q.IntakeEntryRemove(ctx, dbq.IntakeEntryRemoveParams{Now: s.clock(), UserID: new(userID(ctx)), ID: entry.ID})
	})
	if err != nil {
		return nil, err
	}
	if removed {
		evictResults(ctx, entry.HackathonID)
		s.record(ctx, "judging.removeEntry", entry.ID, dbq.SecuritySeverityWarn, map[string]any{"hackathonId": entry.HackathonID, "source": entry.Source})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceRemoveEntryResponse{Removed: removed}), nil
}

// RestoreEntry puts a removed project back into judging.
func (s *Service) RestoreEntry(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceRestoreEntryRequest]) (*connect.Response[queryv1.JudgingAdminServiceRestoreEntryResponse], error) {
	var entry dbq.JudgingEntry
	var restored bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if entry, err = intake.LockEntry(ctx, tx, req.Msg.EntryId); err != nil || entry.DeletedAt == nil {
			return err
		}
		restored = true
		return intake.RestoreLockedEntry(ctx, tx, entry, s.clock())
	})
	if err != nil {
		return nil, err
	}
	if restored {
		evictResults(ctx, entry.HackathonID)
		s.record(ctx, "judging.restoreEntry", entry.ID, "", map[string]any{"hackathonId": entry.HackathonID})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceRestoreEntryResponse{Restored: restored}), nil
}

// DismissCheckInFlag clears a check-in flag an organiser has looked into, or opens it
// again. The flag stays on record either way; judges stop seeing the marker while it
// is dismissed. The edition is part of the match so a flag id from another edition
// cannot be touched from this one.
func (s *Service) DismissCheckInFlag(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceDismissCheckInFlagRequest]) (*connect.Response[queryv1.JudgingAdminServiceDismissCheckInFlagResponse], error) {
	m := req.Msg
	params := dbq.JudgingAdminFlagDismissParams{ID: m.FlagId, HackathonID: m.HackathonId}
	action := "judging.reopenCheckInFlag"
	if m.Dismissed {
		params.At, params.By = new(s.clock()), new(userID(ctx))
		action = "judging.dismissCheckInFlag"
	}
	flagID, err := dbq.New(s.pool).JudgingAdminFlagDismiss(ctx, params)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That flag is gone. Refresh the list.")
	}
	if err != nil {
		return nil, err
	}
	s.record(ctx, action, flagID, "", map[string]any{"hackathonId": m.HackathonId})
	return connect.NewResponse(&queryv1.JudgingAdminServiceDismissCheckInFlagResponse{Dismissed: m.Dismissed}), nil
}

// SetPrizeEligibility pulls a project from prizes, or puts it back. Judges still score
// it and the room schedule is untouched; only placements and public results leave it
// out, so the cached results go at once.
func (s *Service) SetPrizeEligibility(ctx context.Context, req *connect.Request[queryv1.JudgingAdminServiceSetPrizeEligibilityRequest]) (*connect.Response[queryv1.JudgingAdminServiceSetPrizeEligibilityResponse], error) {
	m := req.Msg
	var changed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := intake.LockEdition(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		q := dbq.New(tx)
		pulledAt, err := q.JudgingAdminPrizeStanding(ctx, dbq.JudgingAdminPrizeStandingParams{ID: m.EntryId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("That project is gone. Refresh the list.")
		}
		if err != nil {
			return err
		}
		if (pulledAt == nil) == m.Eligible {
			return nil
		}
		now := s.clock()
		params := dbq.JudgingAdminPrizeSetParams{ID: m.EntryId, Now: now}
		if !m.Eligible {
			params.At, params.By = &now, new(userID(ctx))
		}
		changed = true
		return q.JudgingAdminPrizeSet(ctx, params)
	})
	if err != nil {
		return nil, err
	}
	if changed {
		evictResults(ctx, m.HackathonId)
		s.record(ctx, "judging.setPrizeEligibility", m.EntryId, dbq.SecuritySeverityWarn, map[string]any{"hackathonId": m.HackathonId, "eligible": m.Eligible})
	}
	return connect.NewResponse(&queryv1.JudgingAdminServiceSetPrizeEligibilityResponse{Changed: changed}), nil
}
