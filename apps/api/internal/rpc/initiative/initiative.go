// Package initiative serves query.v1.InitiativeService: club projects that a
// leader runs, members apply to and admins approve.
package initiative

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/resumefiles"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/clubproject"
)

// DB is what the service reads and writes through: a pool, or anything that
// begins a transaction.
type DB interface {
	dbq.DBTX
	Begin(context.Context) (pgx.Tx, error)
}

// Service is query.v1.InitiativeService. Decisions are mailed through sender, after
// the change is committed.
type Service struct {
	db   DB
	mail mail.Sender
	// files is the bucket of the applicants' resumes. Nil when none is configured.
	files resumefiles.Store
	// Now is the clock that names the semester being prepared. A test sets it; New
	// leaves time.Now.
	Now func() time.Time
}

// New reads and writes through db, and keeps resume PDFs in files, which may be
// nil.
func New(db DB, sender mail.Sender, files resumefiles.Store) *Service {
	return &Service{db: db, mail: sender, files: files, Now: time.Now}
}

// A team is the leader plus the people they accept, so the stored cap counts
// accepted members only and is one less than this. Applied when a leader names
// no cap; an explicit "uncapped" still means uncapped.
const defaultTeamSize = 4

// errProject is what a project the caller may not manage answers, rather than a
// refusal, so guessing another leader's id does not reveal that it exists.
func errProject() *connect.Error { return rpc.NotFound("Project not found") }

// send mails a notice. It is called after the change commits, and a failure is
// logged and not returned: the decision stands, and this is the only record that
// the notice did not go out.
func (s *Service) send(ctx context.Context, e mail.Email) {
	if err := s.mail.Send(ctx, e); err != nil {
		slog.Error("initiative: notice not sent", "subject", e.Subject, "err", err)
	}
}

// discard deletes a resume object no row points at. It runs even if the caller
// has hung up. One that will not go stays in the bucket, and the log line names
// it.
func (s *Service) discard(ctx context.Context, key string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := resumefiles.DeleteProjectKey(ctx, s.files, key); err != nil {
		slog.Error("initiative: resume object not deleted", "key", key, "err", err)
	}
}

// manageable is the initiative id, when the caller may manage it: staff manage
// every one and a leader their own. read is q.InitiativeByID, or
// q.InitiativeForUpdate to hold the row.
func manageable(ctx context.Context, read func(context.Context, string) (dbq.Initiative, error), c *rpc.Caller, id string) (dbq.Initiative, error) {
	initiative, err := read(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !c.PlatformAdmin && initiative.LeaderUserID != c.ID) {
		return dbq.Initiative{}, errProject()
	}
	return initiative, err
}

// fields are the settable columns of an initiative once the request passed its
// checks.
type fields struct {
	title                            string
	summary, description, commitment *string
	maxMembers                       *int32
}

// checkFields is what the schema cannot say of a request that names an
// initiative: its text, trimmed, and its cap. A cap that is neither a number nor
// "uncapped" is the default.
func checkFields(title string, summary, description, commitment *string, maxMembers int32, uncapped bool) (fields, error) {
	f := &Form{}
	out := fields{
		title:       f.Text("title", title, 1, 200, ""),
		summary:     f.Optional("summary", summary, 300),
		description: f.Optional("description", description, 4000),
		commitment:  f.Optional("commitment", commitment, 120),
	}
	switch {
	case uncapped:
	case maxMembers > 0:
		out.maxMembers = &maxMembers
	default:
		capacity := int32(defaultTeamSize - 1)
		out.maxMembers = &capacity
	}
	return out, f.Err()
}

// ListMine is what the leader screen lists: the initiatives that exist, with the
// applications each has waiting and accepted.
func (s *Service) ListMine(ctx context.Context, _ *connect.Request[queryv1.InitiativeServiceListMineRequest]) (*connect.Response[queryv1.InitiativeServiceListMineResponse], error) {
	c, q := rpc.CallerFrom(ctx), dbq.New(s.db)
	term, open, err := clubproject.Season(ctx, q, s.Now())
	if err != nil {
		return nil, err
	}
	rows, err := q.InitiativeListMine(ctx, dbq.InitiativeListMineParams{Every: c.PlatformAdmin, UserID: c.ID})
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.InitiativeServiceLeaderInitiative, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.InitiativeServiceLeaderInitiative{
			Id: r.ID, Title: r.Title, Summary: r.Summary, Description: r.Description, Commitment: r.Commitment,
			Status: r.Status, MaxMembers: r.MaxMembers, ArchivedAt: rpc.TSPtr(r.ArchivedAt),
			LeaderUserId: r.LeaderUserID, LeaderName: r.LeaderName, CreatedAt: rpc.TS(r.CreatedAt),
			Pending: r.Pending, Accepted: r.Accepted, IsMine: r.LeaderUserID == c.ID,
		}
	}
	return connect.NewResponse(&queryv1.InitiativeServiceListMineResponse{Items: items, Term: term, Open: open}), nil
}

// GetById is an initiative and who applied to it.
func (s *Service) GetById(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceGetByIdRequest]) (*connect.Response[queryv1.InitiativeServiceGetByIdResponse], error) {
	q := dbq.New(s.db)
	initiative, err := manageable(ctx, q.InitiativeByID, rpc.CallerFrom(ctx), req.Msg.Id)
	if err != nil {
		return nil, err
	}
	rows, err := q.InitiativeApplicants(ctx, initiative.ID)
	if err != nil {
		return nil, err
	}
	accepted := int32(0)
	applicants := make([]*queryv1.InitiativeServiceApplicant, len(rows))
	for i, r := range rows {
		if r.Status == "accepted" {
			accepted++
		}
		applicants[i] = &queryv1.InitiativeServiceApplicant{
			UserId: r.UserID, Name: r.Name, Email: r.Email, Image: r.Image, Status: r.Status, Pitch: r.Pitch,
			ResumeFileName: r.ResumeFileName, AppliedAt: rpc.TS(r.AppliedAt), DecidedAt: rpc.TSPtr(r.DecidedAt),
		}
	}
	return connect.NewResponse(&queryv1.InitiativeServiceGetByIdResponse{
		Initiative: &queryv1.InitiativeServiceInitiative{
			Id: initiative.ID, LeaderUserId: initiative.LeaderUserID, Title: initiative.Title, Summary: initiative.Summary,
			Description: initiative.Description, Commitment: initiative.Commitment, Status: initiative.Status,
			MaxMembers: initiative.MaxMembers, ArchivedAt: rpc.TSPtr(initiative.ArchivedAt), ReviewedAt: rpc.TSPtr(initiative.ReviewedAt),
			ReviewedById: initiative.ReviewedByID, ReviewNote: initiative.ReviewNote,
			CreatedAt: rpc.TS(initiative.CreatedAt), UpdatedAt: rpc.TS(initiative.UpdatedAt),
		},
		Applicants: applicants,
		Accepted:   accepted,
	}), nil
}

// Create makes a draft. A project leader's own is theirs. Staff may pass the
// gate without being a leader, so they name the leader it belongs to, who must be
// one: defaulting to the caller stored the admin as the leader and showed their
// name to members.
func (s *Service) Create(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceCreateRequest]) (*connect.Response[queryv1.InitiativeServiceCreateResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	in, err := checkFields(m.Title, m.Summary, m.Description, m.Commitment, m.GetMaxMembers(), m.GetUncapped() != nil)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	leader := c.ID
	if named := m.GetLeaderUserId(); named != "" && named != c.ID {
		if !c.PlatformAdmin {
			return nil, rpc.Refuse(connect.CodePermissionDenied, "Only an admin can create a project for someone else.")
		}
		isLeader, err := q.IsProjectLeader(ctx, named)
		if err != nil {
			return nil, err
		}
		if !isLeader {
			return nil, rpc.BadRequest("That person is not a project leader.")
		}
		leader = named
	} else if !c.Leader {
		// An admin who named nobody would otherwise become the leader by default,
		// which is the bug this branch exists to stop.
		return nil, rpc.BadRequest("You are not a project leader. Name the leader this project belongs to.")
	}
	// Nothing reaches members until the leader opens it.
	r, err := q.InitiativeInsert(ctx, dbq.InitiativeInsertParams{
		LeaderUserID: leader, Title: in.title, Summary: in.summary, Description: in.description,
		Commitment: in.commitment, MaxMembers: in.maxMembers, Status: "draft",
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.InitiativeServiceCreateResponse{
		Id: r.ID, LeaderUserId: r.LeaderUserID, Title: r.Title, Summary: r.Summary, Description: r.Description,
		Commitment: r.Commitment, Status: r.Status, MaxMembers: r.MaxMembers, ArchivedAt: rpc.TSPtr(r.ArchivedAt),
		ReviewedAt: rpc.TSPtr(r.ReviewedAt), ReviewedById: r.ReviewedByID, ReviewNote: r.ReviewNote,
		CreatedAt: rpc.TS(r.CreatedAt), UpdatedAt: rpc.TS(r.UpdatedAt),
	}), nil
}

// Update writes every settable column, so a field the request leaves out is
// cleared. The edit form prefills from ListMine and resubmits all of them.
func (s *Service) Update(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceUpdateRequest]) (*connect.Response[queryv1.InitiativeServiceUpdateResponse], error) {
	m := req.Msg
	in, err := checkFields(m.Title, m.Summary, m.Description, m.Commitment, m.GetMaxMembers(), m.GetUncapped() != nil)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	if _, err := manageable(ctx, q.InitiativeByID, rpc.CallerFrom(ctx), m.Id); err != nil {
		return nil, err
	}
	r, err := q.InitiativeUpdate(ctx, dbq.InitiativeUpdateParams{
		ID: m.Id, Title: in.title, Summary: in.summary, Description: in.description, Commitment: in.commitment,
		MaxMembers: in.maxMembers, UpdatedAt: rpc.Now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errProject()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.InitiativeServiceUpdateResponse{
		Id: r.ID, LeaderUserId: r.LeaderUserID, Title: r.Title, Summary: r.Summary, Description: r.Description,
		Commitment: r.Commitment, Status: r.Status, MaxMembers: r.MaxMembers, ArchivedAt: rpc.TSPtr(r.ArchivedAt),
		ReviewedAt: rpc.TSPtr(r.ReviewedAt), ReviewedById: r.ReviewedByID, ReviewNote: r.ReviewNote,
		CreatedAt: rpc.TS(r.CreatedAt), UpdatedAt: rpc.TS(r.UpdatedAt),
	}), nil
}

// SetStatus opens, closes or drafts an initiative. Closing decides nothing:
// queued applications can still be accepted, which is what a leader with enough
// applicants wants. Lowering the cap below the accepted count is likewise left
// alone, because nobody is thrown off by an edit.
func (s *Service) SetStatus(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceSetStatusRequest]) (*connect.Response[queryv1.InitiativeServiceSetStatusResponse], error) {
	q := dbq.New(s.db)
	initiative, err := manageable(ctx, q.InitiativeByID, rpc.CallerFrom(ctx), req.Msg.Id)
	if err != nil {
		return nil, err
	}
	// An archived initiative is hidden from members whatever the status says.
	if initiative.ArchivedAt != nil {
		return nil, rpc.BadRequest("Restore this project before changing its status.")
	}
	// A proposal goes live only through ReviewProposal. Without this a leader whose
	// proposal was declined could open it anyway.
	if initiative.Status == "proposed" || initiative.Status == "declined" {
		return nil, rpc.BadRequest("This proposal has not been approved yet.")
	}
	r, err := q.InitiativeSetStatus(ctx, dbq.InitiativeSetStatusParams{ID: initiative.ID, Status: req.Msg.Status, UpdatedAt: rpc.Now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errProject()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.InitiativeServiceSetStatusResponse{Id: r.ID, Status: r.Status}), nil
}

// SetArchived hides an initiative from members. Archiving shuts the door too, so
// restoring later does not silently re-open applications nobody decided to
// re-open.
func (s *Service) SetArchived(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceSetArchivedRequest]) (*connect.Response[queryv1.InitiativeServiceSetArchivedResponse], error) {
	q := dbq.New(s.db)
	initiative, err := manageable(ctx, q.InitiativeByID, rpc.CallerFrom(ctx), req.Msg.Id)
	if err != nil {
		return nil, err
	}
	stamp := rpc.Now()
	at, status := (*time.Time)(nil), initiative.Status
	if req.Msg.Archived {
		at, status = &stamp, "closed"
	}
	r, err := q.InitiativeSetArchived(ctx, dbq.InitiativeSetArchivedParams{ID: initiative.ID, ArchivedAt: at, Status: status, UpdatedAt: stamp})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errProject()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.InitiativeServiceSetArchivedResponse{Id: r.ID, ArchivedAt: rpc.TSPtr(r.ArchivedAt)}), nil
}

// ApplicantResume is the resume an applicant attached.
func (s *Service) ApplicantResume(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceApplicantResumeRequest]) (*connect.Response[queryv1.InitiativeServiceApplicantResumeResponse], error) {
	q := dbq.New(s.db)
	if _, err := manageable(ctx, q.InitiativeByID, rpc.CallerFrom(ctx), req.Msg.InitiativeId); err != nil {
		return nil, err
	}
	r, err := q.InitiativeApplicantResume(ctx, dbq.InitiativeApplicantResumeParams{InitiativeID: req.Msg.InitiativeId, UserID: req.Msg.UserId})
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && r.ResumeData == nil && r.ResumeKey == nil) {
		return nil, rpc.NotFound(msgNoResume)
	}
	if err != nil {
		return nil, err
	}
	// Only a server still on the old code writes resume_data beside a key, so
	// when both are there the data is the newer one.
	dataURL := ptr.Deref(r.ResumeData)
	if r.ResumeData == nil {
		if dataURL, err = s.stored(ctx, *r.ResumeKey); err != nil {
			return nil, err
		}
	}
	name := "resume.pdf"
	if r.ResumeFileName != nil {
		name = *r.ResumeFileName
	}
	return connect.NewResponse(&queryv1.InitiativeServiceApplicantResumeResponse{FileName: name, DataUrl: dataURL}), nil
}

const msgNoResume = "No resume on this application."

// stored is the resume at key in the bucket, as a data URI.
func (s *Service) stored(ctx context.Context, key string) (string, error) {
	if s.files == nil {
		return "", rpc.Refuse(connect.CodeUnavailable, "Resume storage is not configured.")
	}
	pdf, err := s.files.Get(ctx, key)
	if errors.Is(err, resumefiles.ErrNotFound) {
		return "", rpc.NotFound(msgNoResume)
	}
	if err != nil {
		slog.Error("initiative: resume not read", "key", key, "err", err)
		return "", rpc.Refuse(connect.CodeUnavailable, "Resume storage is unavailable right now.")
	}
	return resumefiles.DataURL(pdf), nil
}

// Decide accepts or rejects an application. A decision can be taken back: a
// rejection reversed, an acceptance revoked and the seat returned. The one
// refused transition is deciding on somebody who withdrew.
func (s *Service) Decide(ctx context.Context, req *connect.Request[queryv1.InitiativeServiceDecideRequest]) (*connect.Response[queryv1.InitiativeServiceDecideResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	var status, title, applicant string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// An acceptance after a rejection counts against the applicant's limit, so it
		// takes their turn as RequestToJoin does: this lock before the initiative row.
		if m.Decision == "accepted" {
			if err := q.InitiativeLockApplicant(ctx, "project-application:"+m.UserId); err != nil {
				return err
			}
		}
		// Locked before it is read: a concurrent archive or lowered cap is seen, and
		// a cap with one seat left holds.
		initiative, err := manageable(ctx, q.InitiativeForUpdate, c, m.InitiativeId)
		if err != nil {
			return err
		}
		title = initiative.Title
		application, err := q.InitiativeApplicationFor(ctx, dbq.InitiativeApplicationForParams{InitiativeID: initiative.ID, UserID: m.UserId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("That member has not applied.")
		}
		if err != nil {
			return err
		}
		if application.Status == "withdrawn" {
			return rpc.BadRequest("They withdrew their application.")
		}
		// Two leaders clicking the same button: the second is a no-op, so decidedAt
		// keeps pointing at the real decision and no second email goes out.
		if application.Status == m.Decision {
			status = application.Status
			return nil
		}
		// A rejected application left the applicant's count, so taking it back
		// needs room there again.
		if m.Decision == "accepted" && application.Status == "rejected" {
			active, err := q.InitiativeActiveApplications(ctx, m.UserId)
			if err != nil {
				return err
			}
			if active >= maxActiveApplications {
				return rpc.BadRequest("They are already on or applying to 2 projects.")
			}
		}
		if m.Decision == "accepted" && initiative.MaxMembers != nil {
			taken, err := q.InitiativeAcceptedSeats(ctx, initiative.ID)
			if err != nil {
				return err
			}
			if taken >= *initiative.MaxMembers {
				return rpc.BadRequest("This project is full.")
			}
		}
		decidedAt := rpc.Now()
		decided, err := q.InitiativeApplicationDecide(ctx, dbq.InitiativeApplicationDecideParams{
			ID: application.ID, Status: m.Decision, DecidedAt: &decidedAt, DecidedByID: &c.ID,
		})
		if err != nil {
			return err
		}
		if decided == 0 {
			return rpc.BadRequest("They withdrew their application.")
		}
		status = m.Decision
		user, err := q.UserEmailName(ctx, m.UserId)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		applicant = user.Email
		return nil
	})
	if err != nil {
		return nil, err
	}
	// After the transaction, never inside: a mail provider timeout must not roll
	// back a decision that has been made.
	if applicant != "" {
		s.send(ctx, mail.InitiativeDecision(mail.InitiativeDecisionParams{
			To: applicant, InitiativeTitle: title, Accepted: m.Decision == "accepted", Kind: "application",
		}))
	}
	return connect.NewResponse(&queryv1.InitiativeServiceDecideResponse{Status: status}), nil
}

// forgetLeader drops what is cached of whether the user leads a project: the
// role gate, and the portal context the sidebar reads. Without both the new
// leader sees a tab the methods refuse.
func forgetLeader(ctx context.Context, userID string) {
	c := rpc.CacheFrom(ctx)
	auth.ForgetLeader(c, userID)
	c.Delete(portalctx.Key(userID))
}
