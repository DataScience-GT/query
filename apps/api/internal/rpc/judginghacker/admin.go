package judginghacker

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/fanout"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// ClaimOverview is the officer view of claims: every project's team list with who
// has claimed, their Devpost email, and whether a claim email went out.
func (s *Service) ClaimOverview(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceClaimOverviewRequest]) (*connect.Response[queryv1.JudgingHackerServiceClaimOverviewResponse], error) {
	m := req.Msg
	needle := ""
	if m.Search != nil {
		search, err := trimmed("search", *m.Search, 0, 200)
		if err != nil {
			return nil, err
		}
		needle = strings.ToLower(search)
	}
	hackathon, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}
	config, err := judging.ReadConfigFlags(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}
	rows, err := dbq.New(s.pool).HackerClaimRows(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}

	// A bug tester gets the claim states without the addresses, and cannot search
	// by one.
	blind := rpc.IsBugTester(ctx)
	// The rows arrive by project, so a project's places are one run of them.
	type project struct {
		entry            *queryv1.JudgingHackerServiceClaimEntry
		participantCount int32
	}
	var projects []*project
	byEntry := map[string]*project{}
	for _, r := range rows {
		p := byEntry[r.EntryID]
		if p == nil {
			p = &project{entry: &queryv1.JudgingHackerServiceClaimEntry{EntryId: r.EntryID, Title: r.Title, Source: r.Source}, participantCount: r.ParticipantCount}
			byEntry[r.EntryID] = p
			projects = append(projects, p)
		}
		member := &queryv1.JudgingHackerServiceClaimMember{
			MemberId: r.MemberID, Name: r.Name, Email: r.Email, Claimed: r.UserID != nil, ClaimedAt: rpc.TSPtr(r.ClaimedAt),
			AddedByTeammate: r.InvitedByID != nil, EmailedAt: rpc.TSPtr(r.LinkSentAt), LinkUsedAt: rpc.TSPtr(r.LinkUsedAt),
		}
		if r.UserID != nil && r.ClaimedByEmail != nil {
			member.ClaimedBy = &queryv1.JudgingHackerServiceClaimedBy{Name: r.ClaimedByName, Email: *r.ClaimedByEmail}
		}
		if blind {
			member.Email, member.Name = "", rpc.HideAddress(member.Name)
			if member.ClaimedBy != nil {
				member.ClaimedBy.Email, member.ClaimedBy.Name = "", rpc.HideAddressPtr(member.ClaimedBy.Name)
			}
		}
		p.entry.Members = append(p.entry.Members, member)
	}

	summary := &queryv1.JudgingHackerServiceClaimSummary{Projects: rpc.N32(len(projects))}
	res := &queryv1.JudgingHackerServiceClaimOverviewResponse{ClaimsStartedAt: rpc.TSPtr(config.ClaimsStartedAt), LinksExpireAt: rpc.TS(hackathon.EndDate), Summary: summary}
	for _, p := range projects {
		size := judging.TeamSize(p.participantCount, rpc.N32(len(p.entry.Members)))
		p.entry.TeamSize, p.entry.TeamTooLarge = size, size > judging.MaxTeamSize
		if p.entry.TeamTooLarge {
			summary.TeamsTooLarge++
		}
		for _, member := range p.entry.Members {
			summary.Members++
			if member.Claimed {
				summary.Claimed++
			}
			if member.EmailedAt != nil {
				summary.Emailed++
			}
			if !p.entry.TeamTooLarge && !member.Claimed && member.EmailedAt == nil {
				summary.Unsent++
			}
		}
		if needle == "" || matches(p.entry, needle) {
			res.Entries = append(res.Entries, p.entry)
		}
	}
	summary.Unclaimed = summary.Members - summary.Claimed
	return connect.NewResponse(res), nil
}

// matches says whether a project's title, or a member's name or email, holds the
// lower-cased needle.
func matches(entry *queryv1.JudgingHackerServiceClaimEntry, needle string) bool {
	if strings.Contains(strings.ToLower(entry.Title), needle) {
		return true
	}
	for _, m := range entry.Members {
		if strings.Contains(strings.ToLower(m.Name), needle) || strings.Contains(strings.ToLower(m.Email), needle) {
			return true
		}
	}
	return false
}

// ClaimLink is the member's claim link, issued if they have none, for an organiser
// to copy into a message. Audited: it is a credential for someone's place.
func (s *Service) ClaimLink(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceClaimLinkRequest]) (*connect.Response[queryv1.JudgingHackerServiceClaimLinkResponse], error) {
	m := req.Msg
	hackathon, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}
	if !hackathon.EndDate.After(rpc.Now()) {
		return nil, rpc.PreconditionFailed(linksClosed)
	}

	var token, entryID string
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := judging.LockConfig(ctx, tx, m.HackathonId); err != nil {
			return err
		}
		place, err := judging.LockPlaceForLink(ctx, tx, m.HackathonId, m.MemberId)
		if err != nil {
			return err
		}
		entryID = place.EntryID
		token, err = judging.IssueClaimToken(ctx, tx, m.HackathonId, place.ID, hackathon.EndDate)
		return err
	})
	if err != nil {
		return nil, err
	}

	s.record(ctx, "judging.hacker.claimLink", m.MemberId, "", map[string]any{"hackathonId": m.HackathonId, "entryId": entryID})
	return connect.NewResponse(&queryv1.JudgingHackerServiceClaimLinkResponse{Url: s.claimURL(m.HackathonId, token), ExpiresAt: rpc.TS(hackathon.EndDate)}), nil
}

// claimEmailBatch is how many claim emails one organiser click sends; the client
// pages on.
const claimEmailBatch = 5

// SendClaimEmails emails claim links to unclaimed team members who have not had one,
// five per call; pass back next_cursor until it is absent. With member_id, it resends
// to that one person. The first send marks claims as started, which stops a Devpost
// import from replacing the projects those emails point at.
func (s *Service) SendClaimEmails(ctx context.Context, req *connect.Request[queryv1.JudgingHackerServiceSendClaimEmailsRequest]) (*connect.Response[queryv1.JudgingHackerServiceSendClaimEmailsResponse], error) {
	m := req.Msg
	hackathon, err := judging.AssertHackathonExists(ctx, s.pool, m.HackathonId)
	if err != nil {
		return nil, err
	}
	at := rpc.Now()
	if !hackathon.EndDate.After(at) {
		return nil, rpc.PreconditionFailed(linksClosed)
	}

	var candidates []string
	if m.MemberId != nil {
		candidates = []string{*m.MemberId}
	} else if candidates, err = dbq.New(s.pool).HackerClaimCandidates(ctx, dbq.HackerClaimCandidatesParams{
		HackathonID: m.HackathonId, Cursor: m.Cursor, RowLimit: claimEmailBatch + 1,
	}); err != nil {
		return nil, err
	}
	batch := candidates[:min(len(candidates), claimEmailBatch)]
	hasMore := len(candidates) > claimEmailBatch

	type ready struct{ memberID, email, title, token string }
	var toSend []ready
	var skipped []*queryv1.JudgingHackerServiceSkipped
	if len(batch) > 0 {
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			if _, err := judging.LockConfig(ctx, tx, m.HackathonId); err != nil {
				return err
			}
			for _, id := range batch {
				// A batch carries on past a team that is too big or a place claimed
				// since the list was read; a single resend says why. These refusals
				// are checks in code, so the transaction is intact.
				place, err := judging.LockPlaceForLink(ctx, tx, m.HackathonId, id)
				var refusal *connect.Error
				if errors.As(err, &refusal) && m.MemberId == nil {
					skipped = append(skipped, &queryv1.JudgingHackerServiceSkipped{MemberId: id, Reason: refusal.Message()})
					continue
				}
				if err != nil {
					return err
				}
				token, err := judging.IssueClaimToken(ctx, tx, m.HackathonId, place.ID, hackathon.EndDate)
				if err != nil {
					return err
				}
				toSend = append(toSend, ready{place.ID, place.Email, place.Title, token})
			}
			if len(toSend) > 0 {
				return judging.MarkClaimsStarted(ctx, tx, m.HackathonId, at)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	// The tokens are issued and committed: every send and its stamp finish even if
	// the caller hangs up, or the people reached would be mailed again.
	sendCtx := context.WithoutCancel(ctx)
	q := dbq.New(s.pool)
	var sent atomic.Int32
	// Set when the mail account is out of quota: every send after that fails too, so
	// none is started.
	var limited atomic.Bool
	failedAt := make([]bool, len(toSend))
	fanout.ForEach(toSend, s.concurrency, func(item ready, i int) {
		err := s.mail.Send(sendCtx, mail.JudgingClaim(mail.JudgingClaimParams{
			To: item.email, HackathonName: hackathon.Name, ProjectTitle: item.title, ClaimURL: s.claimURL(m.HackathonId, item.token),
		}))
		if err == nil {
			// Stamped per message, so a retry after a failure mails only the rest.
			err = q.HackerClaimLinkSent(sendCtx, dbq.HackerClaimLinkSentParams{MemberID: item.memberID, Now: rpc.Now()})
		}
		switch {
		case err == nil:
			sent.Add(1)
		case mail.Limited(err):
			// Not a failed address: unstamped, so the next send mails them.
			limited.Store(true)
		default:
			failedAt[i] = true
			// Deliberate operational logging: the only record of which address the
			// provider rejected.
			slog.Error("judging: claim email failed", "hackathon", m.HackathonId, "member", item.memberID, "err", err)
		}
	}, limited.Load)

	var failed []string
	for i, item := range toSend {
		if failedAt[i] {
			failed = append(failed, item.email)
		}
	}

	var memberID any
	if m.MemberId != nil {
		memberID = *m.MemberId
	}
	s.record(sendCtx, "judging.hacker.sendClaimEmails", m.HackathonId, dbq.SecuritySeverityWarn, map[string]any{
		"sent": sent.Load(), "failed": len(failed), "skipped": len(skipped), "limited": limited.Load(), "memberId": memberID,
	})

	res := &queryv1.JudgingHackerServiceSendClaimEmailsResponse{Sent: sent.Load(), Failed: failed, Skipped: skipped, Limited: limited.Load()}
	// Back to the start when limited: the people this send never reached are behind
	// the cursor otherwise, and are the first the next one owes.
	if hasMore && !limited.Load() {
		res.NextCursor = &batch[len(batch)-1]
	}
	return connect.NewResponse(res), nil
}
