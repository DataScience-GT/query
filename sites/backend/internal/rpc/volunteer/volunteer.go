// Package volunteer serves query.v1.VolunteerService: the volunteer application a
// person files, corrects and withdraws, and the organizers' roster, decisions and
// check-in at the registration desk. What an application asks and how it is held to
// it is internal/volunteer, and the desk is internal/checkin.
package volunteer

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	"github.com/DataScience-GT/query/sites/backend/internal/discord"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/mail"
	"github.com/DataScience-GT/query/sites/backend/internal/points"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	domain "github.com/DataScience-GT/query/sites/backend/internal/volunteer"
)

// DB is what the service reads and writes through: a pool, or anything that
// begins a transaction.
type DB interface {
	dbq.DBTX
	Begin(context.Context) (pgx.Tx, error)
}

// Service is query.v1.VolunteerService. A decision is mailed through sender and
// links to origin, the portal's own address.
type Service struct {
	db      DB
	desk    *checkin.Desk
	discord *discord.Discord
	audit   *audit.Recorder
	mail    mail.Sender
	origin  string
}

// New reads and writes through db. The registration desk checks people in, and d
// keeps a linked Discord account's volunteer role in step with the decisions.
func New(db DB, desk *checkin.Desk, d *discord.Discord, sender mail.Sender, origin string) *Service {
	return &Service{db: db, desk: desk, discord: d, audit: audit.New(db), mail: sender, origin: origin}
}

func now() time.Time { return jstime.Millis(time.Now()) }

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsOpt(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// refusal is err as the client reads it: an edition that does not take or allow
// what was asked is a refusal with words for the person, and anything else is as it was.
func refusal(err error) error {
	var r *domain.Refusal
	if !errors.As(err, &r) {
		return err
	}
	if r.Missing {
		return rpc.Refuse(connect.CodeNotFound, r.Message)
	}
	return rpc.Refuse(connect.CodeInvalidArgument, r.Message)
}

// refuseBugTester turns a bug tester away from what holds applicants' phones.
func refuseBugTester(ctx context.Context) error {
	if c := rpc.CallerFrom(ctx); c != nil && c.Admin != nil && auth.IsBugTester(c.Admin.Role) {
		return rpc.Refuse(connect.CodePermissionDenied, "Admin access required")
	}
	return nil
}

// answersOf is what the form sent, before the checks.
func answersOf(m *queryv1.VolunteerServiceAnswers) domain.Answers {
	return domain.Answers{
		Mode: m.GetMode(), Affiliation: m.GetAffiliation(), Acknowledged: m.GetAcknowledged(), Phone: m.GetPhone(),
		Availability: m.GetAvailability(), Roles: m.GetRoles(), Experience: m.GetExperience(), ShirtSize: m.GetShirtSize(),
		Dietary: m.GetDietary(), Topics: m.GetTopics(), TopicOther: m.GetTopicOther(),
		OnlineAvailability: m.GetOnlineAvailability(), MentorExperience: m.GetMentorExperience(),
	}
}

func answersMsg(a domain.Answers) *queryv1.VolunteerServiceAnswers {
	return &queryv1.VolunteerServiceAnswers{
		Mode: a.Mode, Affiliation: a.Affiliation, Acknowledged: a.Acknowledged, Phone: a.Phone,
		Availability: a.Availability, Roles: a.Roles, Experience: a.Experience, ShirtSize: a.ShirtSize,
		Dietary: a.Dietary, Topics: a.Topics, TopicOther: a.TopicOther,
		OnlineAvailability: a.OnlineAvailability, MentorExperience: a.MentorExperience,
	}
}

// checked is the answers as they are kept, or the violations the form shows.
func checked(m *queryv1.VolunteerServiceAnswers) (domain.Answers, error) {
	kept, violations := domain.Validate(answersOf(m))
	if len(violations) == 0 {
		return kept, nil
	}
	out := make([]rpc.Violation, len(violations))
	for i, v := range violations {
		out[i] = rpc.Violation{Field: v.Field, Message: v.Message}
	}
	return domain.Answers{}, rpc.Invalid(out...)
}

// MyApplication is the caller's application and what the edition still allows.
func (s *Service) MyApplication(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceMyApplicationRequest]) (*connect.Response[queryv1.VolunteerServiceMyApplicationResponse], error) {
	q := dbq.New(s.db)
	res := &queryv1.VolunteerServiceMyApplicationResponse{}
	row, err := q.VolunteerOwnApplication(ctx, dbq.VolunteerOwnApplicationParams{UserID: rpc.CallerFrom(ctx).ID, HackathonID: req.Msg.HackathonId})
	switch {
	case err == nil:
		answers, err := domain.ParseStored(row.Answers)
		if err != nil {
			return nil, err
		}
		res.Application = &queryv1.VolunteerServiceOwnApplication{
			Id: row.ID, Status: row.Status, Mode: row.Mode, Answers: answersMsg(answers), ReviewedAt: tsOpt(row.ReviewedAt),
			CheckedInAt: tsOpt(row.CheckedInAt), CreatedAt: ts(row.CreatedAt), UpdatedAt: ts(row.UpdatedAt),
		}
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	edition, err := domain.LoadEdition(ctx, q, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	at := now()
	res.Accepting = edition != nil && edition.TakesNewApplications(at)
	res.CanEdit = edition != nil && edition.AllowsEdits(at)
	return connect.NewResponse(res), nil
}

// Submit applies, or applies again after withdrawing. The unique (user, edition)
// index decides a double submit, and only a withdrawn application starts over, so a
// decision made a moment ago is never overwritten.
func (s *Service) Submit(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceSubmitRequest]) (*connect.Response[queryv1.VolunteerServiceSubmitResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	answers, err := checked(req.Msg.Answers)
	if err != nil {
		return nil, err
	}
	userID, hackathonID := rpc.CallerFrom(ctx).ID, req.Msg.HackathonId
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		at := now()
		if err := domain.AssertTakingApplications(ctx, q, hackathonID, at); err != nil {
			return err
		}
		_, err := q.VolunteerApply(ctx, dbq.VolunteerApplyParams{UserID: userID, HackathonID: hackathonID, Mode: answers.Mode, Answers: answers.JSON()})
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		_, err = q.VolunteerReopen(ctx, dbq.VolunteerReopenParams{Mode: answers.Mode, Answers: answers.JSON(), At: at, UserID: userID, HackathonID: hackathonID})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.Refuse(connect.CodeAlreadyExists, "You have already applied to volunteer at this hackathon.")
		}
		return err
	})
	if err != nil {
		return nil, refusal(err)
	}
	return connect.NewResponse(&queryv1.VolunteerServiceSubmitResponse{Status: "pending"}), nil
}

// notApplied is the refusal of a change to an application the caller never made.
func notApplied() error {
	return rpc.Refuse(connect.CodeNotFound, "You have not applied to volunteer at this hackathon.")
}

// Update corrects the answers of a pending application. Its status is deliberately
// left alone: only an organizer moves it, and once they have, the answers they read
// are the answers that stand.
func (s *Service) Update(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceUpdateRequest]) (*connect.Response[queryv1.VolunteerServiceUpdateResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	answers, err := checked(req.Msg.Answers)
	if err != nil {
		return nil, err
	}
	userID, hackathonID := rpc.CallerFrom(ctx).ID, req.Msg.HackathonId
	q := dbq.New(s.db)
	at := now()
	if err := domain.AssertEditionNotOver(ctx, q, hackathonID, at); err != nil {
		return nil, refusal(err)
	}
	_, err = q.VolunteerCorrect(ctx, dbq.VolunteerCorrectParams{Mode: answers.Mode, Answers: answers.JSON(), At: at, UserID: userID, HackathonID: hackathonID})
	if err == nil {
		return connect.NewResponse(&queryv1.VolunteerServiceUpdateResponse{Success: true}), nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if _, err := q.VolunteerStatusOf(ctx, dbq.VolunteerStatusOfParams{UserID: userID, HackathonID: hackathonID}); errors.Is(err, pgx.ErrNoRows) {
		return nil, notApplied()
	} else if err != nil {
		return nil, err
	}
	return nil, rpc.Refuse(connect.CodeInvalidArgument, "Only a pending application can be edited. Contact an organizer to change a decided one.")
}

// Withdraw steps back from a pending or approved application, and ends the shift's
// check-in with it. It is not behind the ban check: a way out stays open. An
// approved volunteer loses the Discord role by stepping back, so a linked account is
// owed a sync for as long as the withdrawal stands.
func (s *Service) Withdraw(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceWithdrawRequest]) (*connect.Response[queryv1.VolunteerServiceWithdrawResponse], error) {
	userID, hackathonID := rpc.CallerFrom(ctx).ID, req.Msg.HackathonId
	withdrawn := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		_, err := dbq.New(tx).VolunteerWithdraw(ctx, dbq.VolunteerWithdrawParams{At: now(), UserID: userID, HackathonID: hackathonID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		withdrawn = true
		return discord.MarkRolesPending(ctx, tx, []string{userID})
	})
	if err != nil {
		return nil, err
	}
	if withdrawn {
		s.discord.SyncRoles(ctx, userID)
		return connect.NewResponse(&queryv1.VolunteerServiceWithdrawResponse{Success: true}), nil
	}
	status, err := dbq.New(s.db).VolunteerStatusOf(ctx, dbq.VolunteerStatusOfParams{UserID: userID, HackathonID: hackathonID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notApplied()
	}
	if err != nil {
		return nil, err
	}
	return nil, rpc.Refuse(connect.CodeInvalidArgument, "This application is already "+status+".")
}

// entry is an application of the roster with its answers read.
type entry struct {
	row dbq.VolunteerRosterRow
	vr  domain.Row
}

// roster is every application for an edition, with the person. One read: an
// edition has tens of volunteers, so filtering and counting happen on the rows.
func (s *Service) roster(ctx context.Context, hackathonID string) ([]entry, error) {
	rows, err := dbq.New(s.db).VolunteerRoster(ctx, hackathonID)
	if err != nil {
		return nil, err
	}
	out := make([]entry, len(rows))
	for i, r := range rows {
		answers, err := domain.ParseStored(r.Answers)
		if err != nil {
			return nil, err
		}
		out[i] = entry{r, domain.Row{Status: r.Status, Mode: r.Mode, Answers: answers}}
	}
	return out, nil
}

func (e entry) msg() *queryv1.VolunteerServiceApplication {
	r := e.row
	return &queryv1.VolunteerServiceApplication{
		Id: r.ID, UserId: r.UserID, HackathonId: r.HackathonID, Status: r.Status, Mode: r.Mode, Answers: answersMsg(e.vr.Answers),
		ReviewedById: r.ReviewedByID, ReviewedAt: tsOpt(r.ReviewedAt), CheckedInAt: tsOpt(r.CheckedInAt), CheckedInById: r.CheckedInByID,
		CreatedAt: ts(r.CreatedAt), UpdatedAt: ts(r.UpdatedAt),
		User: &queryv1.VolunteerServiceUser{Id: r.UserID, Name: r.UserName, Email: r.UserEmail, Image: r.UserImage},
	}
}

func matching(entries []entry, f domain.Filter) []*queryv1.VolunteerServiceApplication {
	out := []*queryv1.VolunteerServiceApplication{}
	for _, e := range entries {
		if f.Matches(e.vr) {
			out = append(out, e.msg())
		}
	}
	return out
}

// count32 is a count of the applications of one edition, which has tens of them.
func count32(n int) int32 { return int32(n) } //nolint:gosec // G115: far below int32.

func counts(m map[string]*domain.Count) map[string]*queryv1.VolunteerServiceCount {
	out := make(map[string]*queryv1.VolunteerServiceCount, len(m))
	for id, c := range m {
		out[id] = &queryv1.VolunteerServiceCount{Approved: count32(c.Approved), Pending: count32(c.Pending)}
	}
	return out
}

// List is the roster, filtered, with coverage over everyone so the counts do not
// move as the filters do. Phones are in the answers, so a bug tester is turned away.
func (s *Service) List(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceListRequest]) (*connect.Response[queryv1.VolunteerServiceListResponse], error) {
	if err := refuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	entries, err := s.roster(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	rows := make([]domain.Row, len(entries))
	for i, e := range entries {
		rows[i] = e.vr
	}
	c := domain.CoverageOf(rows)
	return connect.NewResponse(&queryv1.VolunteerServiceListResponse{
		Applications: matching(entries, domain.Filter{Status: m.GetStatus(), Mode: m.GetMode(), Role: m.GetRole(), Block: m.GetBlock(), Topic: m.GetTopic(), OnlineBlock: m.GetOnlineBlock()}),
		Coverage: &queryv1.VolunteerServiceCoverage{
			Blocks: counts(c.Blocks), Roles: counts(c.Roles), OnlineBlocks: counts(c.OnlineBlocks), Topics: counts(c.Topics), ByMode: counts(c.ByMode),
			ByStatus: &queryv1.VolunteerServiceStatusCounts{
				Pending: count32(c.ByStatus["pending"]), Approved: count32(c.ByStatus["approved"]),
				Declined: count32(c.ByStatus["declined"]), Withdrawn: count32(c.ByStatus["withdrawn"]),
			},
		},
	}), nil
}

// ExportApplications is the filtered roster again for the CSV, as its own call so
// the one that hands over every volunteer's phone is explicit and audited, even when
// it finds nobody.
func (s *Service) ExportApplications(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceExportApplicationsRequest]) (*connect.Response[queryv1.VolunteerServiceExportApplicationsResponse], error) {
	if err := refuseBugTester(ctx); err != nil {
		return nil, err
	}
	m := req.Msg
	entries, err := s.roster(ctx, m.HackathonId)
	if err != nil {
		return nil, err
	}
	items := matching(entries, domain.Filter{Status: m.GetStatus(), Mode: m.GetMode(), Role: m.GetRole(), Block: m.GetBlock(), Topic: m.GetTopic(), OnlineBlock: m.GetOnlineBlock()})
	s.record(ctx, audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "volunteer.export", ResourceID: m.HackathonId, Severity: dbq.SecuritySeverityWarn,
		Metadata: map[string]any{
			"rowCount": len(items), "status": m.Status, "role": m.Role, "block": m.Block, "mode": m.Mode, "topic": m.Topic, "onlineBlock": m.OnlineBlock,
		},
	})
	return connect.NewResponse(&queryv1.VolunteerServiceExportApplicationsResponse{Items: items}), nil
}

// record writes an audit row for a change that has committed. A person closing the
// tab must not lose it.
func (s *Service) record(ctx context.Context, e audit.Entry) {
	s.audit.Record(context.WithoutCancel(ctx), e)
}

// Decide approves or declines. Either can follow the other, so a mistaken click is
// undone; a withdrawn application is the person's own choice and is left alone. The
// email and the audit row go out on the transition only, so a second click on the
// same button neither mails nor writes another.
func (s *Service) Decide(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceDecideRequest]) (*connect.Response[queryv1.VolunteerServiceDecideResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	q := dbq.New(s.db)
	before, err := q.VolunteerForDecision(ctx, m.ApplicationId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Application not found")
	}
	if err != nil {
		return nil, err
	}
	switch before.Status {
	case "withdrawn":
		return nil, rpc.Refuse(connect.CodeInvalidArgument, "The applicant withdrew, so there is nothing to decide.")
	case m.Decision:
		return connect.NewResponse(&queryv1.VolunteerServiceDecideResponse{Success: true, Status: m.Decision}), nil
	}

	// Conditional on the status read above: two organizers deciding at once cannot
	// both win, and neither can overwrite a withdrawal that landed in between.
	updated := true
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		_, err := dbq.New(tx).VolunteerDecide(ctx, dbq.VolunteerDecideParams{Status: m.Decision, ReviewerID: &c.ID, At: now(), ID: m.ApplicationId, Before: before.Status})
		if errors.Is(err, pgx.ErrNoRows) {
			updated = false
			return nil
		}
		if err != nil {
			return err
		}
		// The volunteer role follows the decision, so a linked Discord account is owed
		// a sync for as long as the decision stands.
		return discord.MarkRolesPending(ctx, tx, []string{before.UserID})
	})
	if err != nil {
		return nil, err
	}
	if !updated {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, "This application changed while you were looking at it. Reload and try again.")
	}

	approved := m.Decision == "approved"
	trail := audit.Entry{UserID: c.ID, Action: "volunteer.decline", ResourceID: m.ApplicationId, Metadata: map[string]any{
		"hackathonId": before.HackathonID, "applicantId": before.UserID, "from": before.Status,
	}}
	if approved {
		trail.Action = "volunteer.approve"
	} else if before.CheckedInAt != nil {
		// The decline clears the check-in stamp; the log keeps whose it was.
		trail.Metadata["previousCheckedInById"] = before.CheckedInByID
		trail.Metadata["previousCheckedInAt"] = before.CheckedInAt.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	s.record(ctx, trail)

	// Approving grants the volunteer role to a linked Discord account and declining
	// takes it back, with no new link needed.
	s.discord.SyncRoles(ctx, before.UserID)
	s.notify(ctx, before, approved)
	return connect.NewResponse(&queryv1.VolunteerServiceDecideResponse{Success: true, Status: m.Decision, Changed: true}), nil
}

// notify mails the applicant of the decision. It is best-effort: the decision stands
// if the mail does not go out, and the log is the only record that it did not.
func (s *Service) notify(ctx context.Context, a dbq.VolunteerForDecisionRow, approved bool) {
	if a.Email == "" {
		return
	}
	name, err := dbq.New(s.db).HackathonNameOf(ctx, a.HackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		name, err = "the hackathon", nil
	}
	if err == nil {
		e := mail.VolunteerDeclined(a.Email, name)
		if approved {
			e = mail.VolunteerApproved(mail.VolunteerApprovedParams{
				To: a.Email, HackathonName: name, Mode: a.Mode, VolunteerURL: s.volunteerURL(name, a.HackathonID),
			})
		}
		err = s.mail.Send(ctx, e)
	}
	if err != nil {
		slog.Error("volunteer: decision notice not sent", "applicant", a.UserID, "approved", approved, "err", err)
	}
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// volunteerURL is the edition's volunteer page in the portal, named by the slug of the
// edition's name as the web app reads it.
func (s *Service) volunteerURL(hackathonName, hackathonID string) string {
	slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(hackathonName), "-"), "-")
	if slug == "" {
		slug = hackathonID
	}
	return s.origin + "/hackathons/" + slug + "/volunteer"
}

// SetCheckedIn is the registration desk by hand, for a volunteer with no phone: the
// same check-in as scanning their pass, audited as a manual one. Undo takes it back
// and logs whose it was. Only an approved volunteer can be checked in.
func (s *Service) SetCheckedIn(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceSetCheckedInRequest]) (*connect.Response[queryv1.VolunteerServiceSetCheckedInResponse], error) {
	m, actor := req.Msg, rpc.CallerFrom(ctx).ID
	var name string
	var err error
	if m.CheckedIn {
		name, err = s.desk.CheckInVolunteer(ctx, m.HackathonId, m.ApplicationId, actor, points.MethodManual)
	} else {
		name, err = s.desk.UndoVolunteerCheckIn(ctx, m.HackathonId, m.ApplicationId, actor)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.VolunteerServiceSetCheckedInResponse{Success: true, Name: name, CheckedIn: m.CheckedIn}), nil
}

// CheckInByUser is for a person who holds the volunteer role but has no approved
// application for this edition, since the role is granted by hand on the Staff page.
// Without one the gate holds them out for good. It approves theirs, or makes it, and
// checks them in, in one transaction.
func (s *Service) CheckInByUser(ctx context.Context, req *connect.Request[queryv1.VolunteerServiceCheckInByUserRequest]) (*connect.Response[queryv1.VolunteerServiceCheckInByUserResponse], error) {
	name, _, err := s.desk.CheckInVolunteerByUser(ctx, req.Msg.HackathonId, req.Msg.UserId, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.VolunteerServiceCheckInByUserResponse{Success: true, Name: name}), nil
}
