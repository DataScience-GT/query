package initiative

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/ratelimit"
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/clubproject"
)

// RequireActiveMember refuses a user whose membership has lapsed or never was,
// with message. Applying is a member benefit, and it is keyed on the person
// alone: it used to resolve a "current edition" and check against it, so between
// hackathons it refused everybody. SubteamService shares it.
func RequireActiveMember(ctx context.Context, q *dbq.Queries, userID, message string) error {
	active, err := q.InitiativeMemberActive(ctx, userID)
	if err != nil {
		return err
	}
	if !active {
		return rpc.Refuse(connect.CodePermissionDenied, message)
	}
	return nil
}

const (
	msgNeedMember = "An active membership is required to join a project."
	// A queue an admin has to read is a shared resource. Three open at once is
	// plenty for one person and stops a single member flooding it.
	maxWaitingProposals = 3
	// Pending and accepted applications to projects that are not archived, per
	// person.
	maxActiveApplications = 2
)

// List is the open initiatives. It is visible to any signed-in user, not just
// members: somebody deciding whether to join should see what they would get.
// Applying is where the membership check bites. While the semester being
// prepared is closed there are none.
func (s *Service) List(ctx context.Context, _ *connect.Request[queryv1.InitiativeServiceListRequest]) (*connect.Response[queryv1.InitiativeServiceListResponse], error) {
	q := dbq.New(s.db)
	term, open, err := clubproject.Season(ctx, q, s.Now())
	if err != nil {
		return nil, err
	}
	if !open {
		return connect.NewResponse(&queryv1.InitiativeServiceListResponse{Term: term}), nil
	}
	rows, err := q.InitiativeListOpen(ctx, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.InitiativeServiceOpenInitiative, len(rows))
	for i, r := range rows {
		// withdrawn reads as no application, because re-applying is allowed.
		mine := r.MyStatus
		if mine != nil && *mine == "withdrawn" {
			mine = nil
		}
		items[i] = &queryv1.InitiativeServiceOpenInitiative{
			Id: r.ID, Title: r.Title, Summary: r.Summary, Description: r.Description, Commitment: r.Commitment,
			Status: r.Status, MaxMembers: r.MaxMembers, ArchivedAt: rpc.TSPtr(r.ArchivedAt),
			LeaderName: r.LeaderName, LeaderImage: r.LeaderImage, Accepted: r.Accepted, MyStatus: mine,
			IsFull: r.MaxMembers != nil && r.Accepted >= *r.MaxMembers,
		}
	}
	return connect.NewResponse(&queryv1.InitiativeServiceListResponse{Items: items, Term: term, Open: open}), nil
}

// MyApplications is the caller's applications. The leader's address is contact
// detail for people on the initiative, so it is left out here and not in the
// component: what a component does not render still rides along in the payload.
func (s *Service) MyApplications(ctx context.Context, _ *connect.Request[queryv1.InitiativeServiceMyApplicationsRequest]) (*connect.Response[queryv1.InitiativeServiceMyApplicationsResponse], error) {
	rows, err := dbq.New(s.db).InitiativeMyApplications(ctx, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.InitiativeServiceApplication, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.InitiativeServiceApplication{
			Id: r.ID, Title: r.Title, Summary: r.Summary, Status: r.Status, MaxMembers: r.MaxMembers,
			ArchivedAt: rpc.TSPtr(r.ArchivedAt), LeaderName: r.LeaderName, MyStatus: r.MyStatus,
			AppliedAt: rpc.TS(r.AppliedAt), DecidedAt: rpc.TSPtr(r.DecidedAt),
		}
		if r.MyStatus == "accepted" {
			items[i].LeaderEmail = &rows[i].LeaderEmail
		}
	}
	return connect.NewResponse(&queryv1.InitiativeServiceMyApplicationsResponse{Items: items}), nil
}

// hidden is whether an initiative answers as a made-up id does.
func hidden(i dbq.Initiative) bool {
	return i.ArchivedAt != nil || i.Status == "draft" || i.Status == "proposed" || i.Status == "declined"
}

const msgNoUpload = "Resume uploads are unavailable right now. Try again later."

// mayUpload is whether the caller may put a resume in the bucket at all. The
// transaction still judges the application; this keeps strangers and loops from
// filling the bucket. It refuses in the order the transaction would.
func (s *Service) mayUpload(ctx context.Context, initiativeID, userID string) error {
	q := dbq.New(s.db)
	initiative, err := q.InitiativeByID(ctx, initiativeID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && hidden(initiative)) {
		return errProject()
	}
	if err != nil {
		return err
	}
	if err := RequireActiveMember(ctx, q, userID, msgNeedMember); err != nil {
		return err
	}
	if s.files == nil {
		return rpc.Refuse(connect.CodeUnavailable, msgNoUpload)
	}
	if shared := rpc.SharedFrom(ctx); shared != nil && !shared.Consume(ctx, "project-resume:"+userID, ratelimit.TenPerHour, 1).Allowed {
		return rpc.Refuse(connect.CodeResourceExhausted, "Too many resume uploads. Try again later.")
	}
	return nil
}

// RequestToJoin applies to an open initiative. It answers a draft, proposed,
// declined or archived one exactly as it answers a made-up id, so nobody learns
// that somebody pitched an idea. While the semester being prepared is closed it
// refuses before reading any project, so then no id tells anything.
func (s *Service) RequestToJoin(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceRequestToJoinRequest]) (*connect.Response[queryv1.InitiativeServiceRequestToJoinResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	term, open, err := clubproject.Season(ctx, dbq.New(s.db), s.Now())
	if err != nil {
		return nil, err
	}
	if !open {
		return nil, rpc.PreconditionFailed("Project applications reopen when " + membership.TermLabel(term) + " projects open.")
	}
	f := &Form{}
	pitch := f.Text("pitch", m.Pitch, 1, 1000, "Tell the leader why you want to join.")
	var fileName *string
	if r := m.Resume; r != nil {
		name := f.Text("resume.file_name", r.FileName, 1, 200, "")
		fileName = &name
	}
	if err := f.Err(); err != nil {
		return nil, err
	}
	// The PDF goes to the bucket before the transaction, so no lock is held over
	// the upload and the row never points at an object that is not there.
	var key *string
	var uploadedAt *time.Time
	if m.Resume != nil {
		pdf, ok := resumefiles.FromDataURL(m.Resume.DataUrl)
		if !ok {
			return nil, rpc.BadRequest("That file is not a PDF.")
		}
		if err := s.mayUpload(ctx, m.InitiativeId, c.ID); err != nil {
			return nil, err
		}
		newKey := resumefiles.NewProjectKey()
		if err := s.files.Put(ctx, newKey, pdf); err != nil {
			slog.Error("initiative: resume not uploaded", "key", newKey, "err", err)
			// It may have landed all the same.
			s.discard(ctx, newKey)
			return nil, rpc.Refuse(connect.CodeUnavailable, msgNoUpload)
		}
		stamp := rpc.Now()
		key, uploadedAt = &newKey, &stamp
	}

	var replaced *string
	// Set once the transaction is about to commit. A commit that fails may still
	// have happened, so from then on the new object has to stay.
	committing := false
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) (err error) {
		defer func() { committing = err == nil }()
		q := dbq.New(tx)
		// One person's applications take turns, or two to different projects would
		// each count without the other. Taken before the initiative row, so whoever
		// waits here holds no lock that somebody else needs.
		if err := q.InitiativeLockApplicant(ctx, "project-application:"+c.ID); err != nil {
			return err
		}
		// Locked before it is read, so every guard sees the row as it is now:
		// otherwise a leader closing, archiving or lowering the cap mid-flight is
		// invisible and the application lands anyway.
		initiative, err := q.InitiativeForUpdate(ctx, m.InitiativeId)
		if errors.Is(err, pgx.ErrNoRows) {
			return errProject()
		}
		if err != nil {
			return err
		}
		if hidden(initiative) {
			return errProject()
		}
		if err := RequireActiveMember(ctx, q, c.ID, msgNeedMember); err != nil {
			return err
		}
		if initiative.Status != "open" {
			return rpc.BadRequest("This project is not taking applications.")
		}
		if initiative.LeaderUserID == c.ID {
			return rpc.BadRequest("You already lead this project.")
		}
		existing, err := q.InitiativeApplicationFor(ctx, dbq.InitiativeApplicationForParams{InitiativeID: initiative.ID, UserID: c.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		applied := err == nil
		// Tested before capacity: somebody who already applied is a duplicate, not an
		// extra body, so they are told where they stand.
		if applied && existing.Status != "withdrawn" {
			return rpc.Refuse(connect.CodeAlreadyExists, alreadyApplied(existing.Status))
		}
		active, err := q.InitiativeActiveApplications(ctx, c.ID)
		if err != nil {
			return err
		}
		if active >= maxActiveApplications {
			return rpc.BadRequest("You can apply to 2 projects at most. Withdraw from one first.")
		}
		if initiative.MaxMembers != nil {
			taken, err := q.InitiativeAcceptedSeats(ctx, initiative.ID)
			if err != nil {
				return err
			}
			if taken >= *initiative.MaxMembers {
				return rpc.BadRequest("This project is full.")
			}
		}
		if applied {
			if key != nil {
				replaced = existing.ResumeKey
			}
			return q.InitiativeApplicationReapply(ctx, dbq.InitiativeApplicationReapplyParams{
				ID: existing.ID, Pitch: &pitch, AppliedAt: rpc.Now(),
				ResumeFileName: fileName, ResumeKey: key, ResumeUploadedAt: uploadedAt,
			})
		}
		err = q.InitiativeApplicationInsert(ctx, dbq.InitiativeApplicationInsertParams{
			InitiativeID: initiative.ID, UserID: c.ID, Pitch: &pitch,
			ResumeFileName: fileName, ResumeKey: key, ResumeUploadedAt: uploadedAt,
		})
		// The read above only rules out rows committed before this transaction began;
		// the unique index settles a true double submit.
		if db.IsUniqueViolation(err) {
			return rpc.Refuse(connect.CodeAlreadyExists, alreadyApplied("pending"))
		}
		return err
	})
	if err != nil {
		switch {
		case key == nil:
		case !committing:
			s.discard(ctx, *key)
		default:
			// Whether the row took the new key is unknown, so both objects stay.
			slog.Error("initiative: commit failed, check which resume object the row has",
				"key", *key, "replaced", ptr.Deref(replaced), "err", err)
		}
		return nil, err
	}
	if replaced != nil {
		s.discard(ctx, *replaced)
	}
	return connect.NewResponse(&queryv1.InitiativeServiceRequestToJoinResponse{Status: "pending"}), nil
}

// alreadyApplied is what an application that stands answers a second one, by its
// status.
func alreadyApplied(status string) string {
	switch status {
	case "pending":
		return "You have already applied to this project."
	case "accepted":
		return "You are already on this project."
	}
	return "The leader has already decided on your application."
}

// Withdraw takes the caller's application back. It reports whether there was one
// to withdraw, so a repeat call is a no-op.
func (s *Service) Withdraw(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceWithdrawRequest]) (*connect.Response[queryv1.InitiativeServiceWithdrawResponse], error) {
	n, err := dbq.New(s.db).InitiativeApplicationWithdraw(ctx, dbq.InitiativeApplicationWithdrawParams{
		InitiativeID: req.Msg.InitiativeId, UserID: rpc.CallerFrom(ctx).ID,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.InitiativeServiceWithdrawResponse{Withdrawn: n > 0}), nil
}

// Propose files a proposal: the initiative at `proposed`, with the proposer as its
// leader. The row is the proposal, so approving is a status change rather than a
// copy from a second table that could drift.
func (s *Service) Propose(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceProposeRequest]) (*connect.Response[queryv1.InitiativeServiceProposeResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	in, err := checkFields(m.Title, m.Summary, m.Description, m.Commitment, m.GetMaxMembers(), m.GetUncapped() != nil)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	if err := RequireActiveMember(ctx, q, c.ID, msgNeedMember); err != nil {
		return nil, err
	}
	waiting, err := q.InitiativeProposedCount(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	if waiting >= maxWaitingProposals {
		return nil, rpc.BadRequest("You already have three proposals waiting. Wait for one to be reviewed, or withdraw it.")
	}
	r, err := q.InitiativeInsert(ctx, dbq.InitiativeInsertParams{
		LeaderUserID: c.ID, Title: in.title, Summary: in.summary, Description: in.description,
		Commitment: in.commitment, MaxMembers: in.maxMembers, Status: "proposed",
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.InitiativeServiceProposeResponse{
		Id: r.ID, LeaderUserId: r.LeaderUserID, Title: r.Title, Summary: r.Summary, Description: r.Description,
		Commitment: r.Commitment, Status: r.Status, MaxMembers: r.MaxMembers, ArchivedAt: rpc.TSPtr(r.ArchivedAt),
		ReviewedAt: rpc.TSPtr(r.ReviewedAt), ReviewedById: r.ReviewedByID, ReviewNote: r.ReviewNote,
		CreatedAt: rpc.TS(r.CreatedAt), UpdatedAt: rpc.TS(r.UpdatedAt),
	}), nil
}

// MyProposals is everything the caller proposed, in any state. It is apart from
// ListMine because a member with a pending proposal is not a leader yet.
func (s *Service) MyProposals(ctx context.Context, _ *connect.Request[queryv1.InitiativeServiceMyProposalsRequest]) (*connect.Response[queryv1.InitiativeServiceMyProposalsResponse], error) {
	rows, err := dbq.New(s.db).InitiativeMyProposals(ctx, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.InitiativeServiceProposal, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.InitiativeServiceProposal{
			Id: r.ID, Title: r.Title, Summary: r.Summary, Description: r.Description, Commitment: r.Commitment,
			Status: r.Status, MaxMembers: r.MaxMembers, ArchivedAt: rpc.TSPtr(r.ArchivedAt),
			ReviewedAt: rpc.TSPtr(r.ReviewedAt), ReviewNote: r.ReviewNote, CreatedAt: rpc.TS(r.CreatedAt),
		}
	}
	return connect.NewResponse(&queryv1.InitiativeServiceMyProposalsResponse{Items: items}), nil
}

// WithdrawProposal takes a proposal back before anyone has reviewed it.
func (s *Service) WithdrawProposal(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceWithdrawProposalRequest]) (*connect.Response[queryv1.InitiativeServiceWithdrawProposalResponse], error) {
	n, err := dbq.New(s.db).InitiativeWithdrawProposal(ctx, dbq.InitiativeWithdrawProposalParams{
		ID: req.Msg.Id, LeaderUserID: rpc.CallerFrom(ctx).ID,
	})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, rpc.NotFound("That proposal is no longer pending.")
	}
	return connect.NewResponse(&queryv1.InitiativeServiceWithdrawProposalResponse{Withdrawn: true}), nil
}
