// Package subteam serves query.v1.SubteamService: members apply to the club's
// subteams with the answers each asks for, and staff decide.
package subteam

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/ratelimit"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
)

// Service is query.v1.SubteamService. Receipts and decisions are mailed through
// sender, after the change is committed.
type Service struct {
	db   initiative.DB
	mail mail.Sender
}

// New reads and writes through db.
func New(db initiative.DB, sender mail.Sender) *Service { return &Service{db: db, mail: sender} }

// Enough for a real form, few enough that applying is not an essay contest.
const (
	maxQuestions = 10
	maxAnswer    = 2000
)

// question and answer are the elements of the questions and answers columns.
type question struct {
	ID       string `json:"id"`
	Prompt   string `json:"prompt"`
	Required bool   `json:"required"`
}

type answer struct {
	QuestionID string `json:"questionId"`
	Prompt     string `json:"prompt"`
	Answer     string `json:"answer"`
}

func badRequest(message string) *connect.Error {
	return rpc.Refuse(connect.CodeInvalidArgument, message)
}

func notFound(message string) *connect.Error { return rpc.Refuse(connect.CodeNotFound, message) }

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsOpt(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// now is the instant a write stamps, as a JavaScript Date held it.
func now() time.Time { return jstime.Millis(time.Now()) }

// send mails a notice, after the change commits. A failure is logged and not
// returned: the write stands, and this is the only record that the notice did not
// go out.
func (s *Service) send(ctx context.Context, e mail.Email) {
	if err := s.mail.Send(ctx, e); err != nil {
		slog.Error("subteam: notice not sent", "subject", e.Subject, "err", err)
	}
}

// receiptLimit is three receipts, then one an hour. Apply and withdraw can
// repeat without end, and each receipt spends the mail account's daily quota,
// which sign-in codes share.
var receiptLimit = ratelimit.Limit{Max: 3, Refill: 1.0 / 3600}

// blankIsNil is what `value || null` made of an optional string.
func blankIsNil(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// newID is a random v4 UUID, to name a question the admin just added.
func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// questionsOf is the questions column as messages.
func questionsOf(raw []byte) ([]*queryv1.SubteamServiceQuestion, error) {
	var stored []question
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("subteam: questions column: %w", err)
	}
	out := make([]*queryv1.SubteamServiceQuestion, len(stored))
	for i, q := range stored {
		out[i] = &queryv1.SubteamServiceQuestion{Id: q.ID, Prompt: q.Prompt, Required: q.Required}
	}
	return out, nil
}

// answersOf is the answers column as messages.
func answersOf(raw []byte) ([]*queryv1.SubteamServiceAnswer, error) {
	var stored []answer
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, fmt.Errorf("subteam: answers column: %w", err)
	}
	out := make([]*queryv1.SubteamServiceAnswer, len(stored))
	for i, a := range stored {
		out[i] = &queryv1.SubteamServiceAnswer{QuestionId: a.QuestionID, Prompt: a.Prompt, Answer: a.Answer}
	}
	return out, nil
}

// List is the open subteams, visible to any signed-in user like club projects:
// somebody deciding whether to join should see what they would get. Applying is
// where the membership check bites.
func (s *Service) List(ctx context.Context, _ *connect.Request[queryv1.SubteamServiceListRequest]) (*connect.Response[queryv1.SubteamServiceListResponse], error) {
	rows, err := dbq.New(s.db).SubteamListOpen(ctx, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.SubteamServiceOpenSubteam, len(rows))
	for i, r := range rows {
		questions, err := questionsOf(r.Questions)
		if err != nil {
			return nil, err
		}
		items[i] = &queryv1.SubteamServiceOpenSubteam{
			Id: r.ID, Name: r.Name, Summary: r.Summary, Description: r.Description, Questions: questions, MyStatus: r.MyStatus,
		}
	}
	return connect.NewResponse(&queryv1.SubteamServiceListResponse{Items: items}), nil
}

// MyApplications is the caller's applications. A withdrawal is an exit, not a
// record to carry on the member's page; it stays in the admins' history.
func (s *Service) MyApplications(ctx context.Context, _ *connect.Request[queryv1.SubteamServiceMyApplicationsRequest]) (*connect.Response[queryv1.SubteamServiceMyApplicationsResponse], error) {
	rows, err := dbq.New(s.db).SubteamMyApplications(ctx, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.SubteamServiceApplication, len(rows))
	for i, r := range rows {
		answers, err := answersOf(r.Answers)
		if err != nil {
			return nil, err
		}
		items[i] = &queryv1.SubteamServiceApplication{
			Id: r.ID, SubteamId: r.SubteamID, SubteamName: r.SubteamName, SubteamArchivedAt: tsOpt(r.SubteamArchivedAt),
			Status: r.Status, Answers: answers, Note: r.Note, DecisionNote: r.DecisionNote,
			AppliedAt: ts(r.AppliedAt), DecidedAt: tsOpt(r.DecidedAt),
		}
	}
	return connect.NewResponse(&queryv1.SubteamServiceMyApplicationsResponse{Items: items}), nil
}

// RequestToJoin applies to an open subteam. Answers are matched to the questions
// as they are now: one for a question that no longer exists is dropped rather than
// stored loose.
func (s *Service) RequestToJoin(ctx context.Context, req *connect.Request[queryv1.SubteamServiceRequestToJoinRequest]) (*connect.Response[queryv1.SubteamServiceRequestToJoinResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	f := &initiative.Form{}
	given := make(map[string]string, len(m.Answers))
	for _, a := range m.Answers {
		given[a.QuestionId] = f.Text("answers.answer", a.Answer, 0, maxAnswer, "")
	}
	note := blankIsNil(f.Optional("note", m.Note, 1000))
	if err := f.Err(); err != nil {
		return nil, err
	}

	var applicant, subteamName string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Locked before it is read, so an admin closing or archiving mid-flight is
		// seen and the application does not land anyway.
		subteam, err := q.SubteamForUpdate(ctx, m.SubteamId)
		// Archived is invisible to members, so it answers like a made-up id.
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && subteam.ArchivedAt != nil) {
			return notFound("Subteam not found")
		}
		if err != nil {
			return err
		}
		if err := initiative.RequireActiveMember(ctx, q, c.ID, "An active membership is required to apply to a subteam."); err != nil {
			return err
		}
		if !subteam.IsOpen {
			return badRequest("This subteam is not taking applications.")
		}
		questions, err := questionsOf(subteam.Questions)
		if err != nil {
			return err
		}
		answers := []answer{}
		for _, asked := range questions {
			text := given[asked.Id]
			if asked.Required && text == "" {
				return badRequest(`"` + asked.Prompt + `" needs an answer.`)
			}
			if text != "" {
				answers = append(answers, answer{QuestionID: asked.Id, Prompt: asked.Prompt, Answer: text})
			}
		}
		status, err := q.SubteamActiveApplication(ctx, dbq.SubteamActiveApplicationParams{SubteamID: subteam.ID, UserID: c.ID})
		if err == nil {
			if status == "accepted" {
				return rpc.Refuse(connect.CodeAlreadyExists, "You are already on this subteam.")
			}
			return rpc.Refuse(connect.CodeAlreadyExists, "You have already applied to this subteam.")
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		raw, err := json.Marshal(answers)
		if err != nil {
			return err
		}
		err = q.SubteamApplicationInsert(ctx, dbq.SubteamApplicationInsertParams{SubteamID: subteam.ID, UserID: c.ID, Answers: raw, Note: note})
		// The read above only rules out rows committed before this transaction began;
		// the partial unique index settles a double submit.
		if db.IsUniqueViolation(err) {
			return rpc.Refuse(connect.CodeAlreadyExists, "You have already applied to this subteam.")
		}
		if err != nil {
			return err
		}
		user, err := q.UserEmailName(ctx, c.ID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		applicant, subteamName = user.Email, subteam.Name
		return nil
	})
	if err != nil {
		return nil, err
	}
	// Past the limit the application stands and only the receipt is skipped.
	if shared := rpc.SharedFrom(ctx); applicant != "" && (shared == nil || shared.Consume(ctx, "subteam-receipt:"+c.ID, receiptLimit, 1).Allowed) {
		s.send(ctx, mail.SubteamApplication(mail.SubteamApplicationParams{To: applicant, SubteamName: subteamName, Outcome: "received"}))
	}
	return connect.NewResponse(&queryv1.SubteamServiceRequestToJoinResponse{Status: "pending"}), nil
}

// Withdraw takes back the caller's own application, while nobody has decided on
// it.
func (s *Service) Withdraw(ctx context.Context, req *connect.Request[queryv1.SubteamServiceWithdrawRequest]) (*connect.Response[queryv1.SubteamServiceWithdrawResponse], error) {
	n, err := dbq.New(s.db).SubteamApplicationWithdraw(ctx, dbq.SubteamApplicationWithdrawParams{ID: req.Msg.ApplicationId, UserID: rpc.CallerFrom(ctx).ID})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, notFound("That application is no longer pending.")
	}
	return connect.NewResponse(&queryv1.SubteamServiceWithdrawResponse{Withdrawn: true}), nil
}

// AdminList is every subteam with its pending and accepted applications.
func (s *Service) AdminList(ctx context.Context, _ *connect.Request[queryv1.SubteamServiceAdminListRequest]) (*connect.Response[queryv1.SubteamServiceAdminListResponse], error) {
	rows, err := dbq.New(s.db).SubteamAdminList(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.SubteamServiceAdminSubteam, len(rows))
	for i, r := range rows {
		questions, err := questionsOf(r.Questions)
		if err != nil {
			return nil, err
		}
		items[i] = &queryv1.SubteamServiceAdminSubteam{
			Id: r.ID, Name: r.Name, Summary: r.Summary, Description: r.Description, Questions: questions,
			IsOpen: r.IsOpen, ArchivedAt: tsOpt(r.ArchivedAt), CreatedById: r.CreatedByID,
			CreatedAt: ts(r.CreatedAt), UpdatedAt: ts(r.UpdatedAt), Pending: r.Pending, Accepted: r.Accepted,
		}
	}
	return connect.NewResponse(&queryv1.SubteamServiceAdminListResponse{Items: items}), nil
}

// fields are the settable columns of a subteam once the request passed its
// checks.
type fields struct {
	name                 string
	summary, description *string
	questions            []byte
}

// checkFields is what the schema cannot say of a request that names a subteam:
// its text, trimmed, and its questions. A question keeps the id it came with, so
// answers already given stay matched to it, and a new one, or one that repeats an
// id, is named here.
func checkFields(name string, summary, description *string, questions []*queryv1.SubteamServiceQuestionInput) (fields, error) {
	f := &initiative.Form{}
	out := fields{
		name:        f.Text("name", name, 1, 120, "Give the subteam a name."),
		summary:     blankIsNil(f.Optional("summary", summary, 300)),
		description: blankIsNil(f.Optional("description", description, 4000)),
	}
	if len(questions) > maxQuestions {
		f.Violate("questions", fmt.Sprintf("A subteam can ask at most %d questions.", maxQuestions))
	}
	seen := map[string]bool{}
	stored := make([]question, len(questions))
	for i, q := range questions {
		id := ""
		if q.Id != nil {
			id = f.Text("questions.id", *q.Id, 1, 64, "")
		}
		prompt := f.Text("questions.prompt", q.Prompt, 1, 300, "Every question needs a prompt.")
		if id == "" || seen[id] {
			id = newID()
		}
		seen[id] = true
		stored[i] = question{ID: id, Prompt: prompt, Required: q.Required}
	}
	if err := f.Err(); err != nil {
		return fields{}, err
	}
	var err error
	out.questions, err = json.Marshal(stored)
	return out, err
}

// Create makes a subteam, closed until somebody opens it.
func (s *Service) Create(ctx context.Context, req *connect.Request[queryv1.SubteamServiceCreateRequest]) (*connect.Response[queryv1.SubteamServiceCreateResponse], error) {
	m := req.Msg
	in, err := checkFields(m.Name, m.Summary, m.Description, m.Questions)
	if err != nil {
		return nil, err
	}
	createdBy := rpc.CallerFrom(ctx).ID
	r, err := dbq.New(s.db).SubteamInsert(ctx, dbq.SubteamInsertParams{
		Name: in.name, Summary: in.summary, Description: in.description, IsOpen: m.IsOpen, Questions: in.questions, CreatedByID: &createdBy,
	})
	if err != nil {
		return nil, err
	}
	questions, err := questionsOf(r.Questions)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.SubteamServiceCreateResponse{
		Id: r.ID, Name: r.Name, Summary: r.Summary, Description: r.Description, Questions: questions, IsOpen: r.IsOpen,
		ArchivedAt: tsOpt(r.ArchivedAt), CreatedById: r.CreatedByID, CreatedAt: ts(r.CreatedAt), UpdatedAt: ts(r.UpdatedAt),
	}), nil
}

// Update replaces a subteam's fields and questions. Archived, it cannot be opened
// until it is restored.
func (s *Service) Update(ctx context.Context, req *connect.Request[queryv1.SubteamServiceUpdateRequest]) (*connect.Response[queryv1.SubteamServiceUpdateResponse], error) {
	m := req.Msg
	in, err := checkFields(m.Name, m.Summary, m.Description, m.Questions)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	subteam, err := q.SubteamByID(ctx, m.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Subteam not found")
	}
	if err != nil {
		return nil, err
	}
	if subteam.ArchivedAt != nil && m.IsOpen {
		return nil, badRequest("Restore this subteam before opening it.")
	}
	r, err := q.SubteamUpdate(ctx, dbq.SubteamUpdateParams{
		ID: m.Id, Name: in.name, Summary: in.summary, Description: in.description, IsOpen: m.IsOpen, Questions: in.questions, UpdatedAt: now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Subteam not found")
	}
	if err != nil {
		return nil, err
	}
	questions, err := questionsOf(r.Questions)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.SubteamServiceUpdateResponse{
		Id: r.ID, Name: r.Name, Summary: r.Summary, Description: r.Description, Questions: questions, IsOpen: r.IsOpen,
		ArchivedAt: tsOpt(r.ArchivedAt), CreatedById: r.CreatedByID, CreatedAt: ts(r.CreatedAt), UpdatedAt: ts(r.UpdatedAt),
	}), nil
}

// SetArchived is soft: the row and every application to it stay, so the history of
// who was on a subteam outlives the subteam.
func (s *Service) SetArchived(ctx context.Context, req *connect.Request[queryv1.SubteamServiceSetArchivedRequest]) (*connect.Response[queryv1.SubteamServiceSetArchivedResponse], error) {
	stamp := now()
	var at *time.Time
	if req.Msg.Archived {
		at = &stamp
	}
	r, err := dbq.New(s.db).SubteamSetArchived(ctx, dbq.SubteamSetArchivedParams{ID: req.Msg.Id, ArchivedAt: at, Archived: req.Msg.Archived, UpdatedAt: stamp})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Subteam not found")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.SubteamServiceSetArchivedResponse{Id: r.ID, ArchivedAt: tsOpt(r.ArchivedAt)}), nil
}

// Applicants is one subteam's applications, filtered by status and by name or
// email, with how many each status holds regardless of the filter.
func (s *Service) Applicants(ctx context.Context, req *connect.Request[queryv1.SubteamServiceApplicantsRequest]) (*connect.Response[queryv1.SubteamServiceApplicantsResponse], error) {
	m := req.Msg
	f := &initiative.Form{}
	search := blankIsNil(f.Optional("search", m.Search, 100))
	if err := f.Err(); err != nil {
		return nil, err
	}
	var pattern *string
	if search != nil {
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(*search) + "%"
		pattern = &like
	}
	q := dbq.New(s.db)
	rows, err := q.SubteamApplicants(ctx, dbq.SubteamApplicantsParams{SubteamID: m.SubteamId, Status: m.Status, Pattern: pattern})
	if err != nil {
		return nil, err
	}
	tallies, err := q.SubteamStatusCounts(ctx, m.SubteamId)
	if err != nil {
		return nil, err
	}
	applicants := make([]*queryv1.SubteamServiceApplicant, len(rows))
	for i, r := range rows {
		answers, err := answersOf(r.Answers)
		if err != nil {
			return nil, err
		}
		applicants[i] = &queryv1.SubteamServiceApplicant{
			Id: r.ID, UserId: r.UserID, Name: r.Name, Email: r.Email, Status: r.Status, Answers: answers,
			Note: r.Note, DecisionNote: r.DecisionNote, AppliedAt: ts(r.AppliedAt), DecidedAt: tsOpt(r.DecidedAt),
		}
	}
	counts := &queryv1.SubteamServiceCounts{}
	for _, t := range tallies {
		switch t.Status {
		case "pending":
			counts.Pending = t.Total
		case "accepted":
			counts.Accepted = t.Total
		case "rejected":
			counts.Rejected = t.Total
		case "withdrawn":
			counts.Withdrawn = t.Total
		case "removed":
			counts.Removed = t.Total
		}
	}
	return connect.NewResponse(&queryv1.SubteamServiceApplicantsResponse{Applicants: applicants, Counts: counts}), nil
}

// Roster is who is on the subteam now.
func (s *Service) Roster(ctx context.Context, req *connect.Request[queryv1.SubteamServiceRosterRequest]) (*connect.Response[queryv1.SubteamServiceRosterResponse], error) {
	rows, err := dbq.New(s.db).SubteamRoster(ctx, req.Msg.SubteamId)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.SubteamServiceRosterMember, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.SubteamServiceRosterMember{Id: r.ID, UserId: r.UserID, Name: r.Name, Email: r.Email, DecidedAt: tsOpt(r.DecidedAt)}
	}
	return connect.NewResponse(&queryv1.SubteamServiceRosterResponse{Items: items}), nil
}

// Decide accepts or rejects a pending application and tells the applicant.
func (s *Service) Decide(ctx context.Context, req *connect.Request[queryv1.SubteamServiceDecideRequest]) (*connect.Response[queryv1.SubteamServiceDecideResponse], error) {
	m := req.Msg
	f := &initiative.Form{}
	note := blankIsNil(f.Optional("note", m.Note, 1000))
	if err := f.Err(); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	application, err := q.SubteamApplicationForDecision(ctx, m.ApplicationId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Application not found.")
	}
	if err != nil {
		return nil, err
	}
	if application.SubteamArchivedAt != nil {
		return nil, badRequest("Restore this subteam before deciding on applications.")
	}
	if application.Status != "pending" {
		if application.Status == "withdrawn" {
			return nil, badRequest("They withdrew their application.")
		}
		return nil, badRequest("That application has already been decided.")
	}
	// Status is in the UPDATE's WHERE too: two admins deciding at once both pass the
	// read above, and only one of them may apply, and send one email.
	decidedAt, by := now(), rpc.CallerFrom(ctx).ID
	n, err := q.SubteamApplicationDecide(ctx, dbq.SubteamApplicationDecideParams{
		ID: m.ApplicationId, Status: m.Decision, DecidedAt: &decidedAt, DecidedByID: &by, DecisionNote: note,
	})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, badRequest("That application has already been decided.")
	}
	user, err := q.UserEmailName(ctx, application.UserID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if user.Email != "" {
		p := mail.SubteamApplicationParams{To: user.Email, SubteamName: application.SubteamName, Outcome: m.Decision}
		if note != nil {
			p.Note = *note
		}
		s.send(ctx, mail.SubteamApplication(p))
	}
	return connect.NewResponse(&queryv1.SubteamServiceDecideResponse{Status: m.Decision}), nil
}

// RemoveMember takes somebody off the roster. It is a status, not a delete, so the
// record of having been on the subteam stays.
func (s *Service) RemoveMember(ctx context.Context, req *connect.Request[queryv1.SubteamServiceRemoveMemberRequest]) (*connect.Response[queryv1.SubteamServiceRemoveMemberResponse], error) {
	m := req.Msg
	f := &initiative.Form{}
	note := blankIsNil(f.Optional("note", m.Note, 1000))
	if err := f.Err(); err != nil {
		return nil, err
	}
	removedAt, by := now(), rpc.CallerFrom(ctx).ID
	n, err := dbq.New(s.db).SubteamRemoveMember(ctx, dbq.SubteamRemoveMemberParams{ID: m.ApplicationId, DecidedAt: &removedAt, DecidedByID: &by, DecisionNote: note})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, notFound("They are not on this subteam.")
	}
	return connect.NewResponse(&queryv1.SubteamServiceRemoveMemberResponse{Removed: true}), nil
}
