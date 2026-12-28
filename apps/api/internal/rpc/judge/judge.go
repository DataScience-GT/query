// Package judge serves query.v1.JudgeService: the judge roster. A person applies to
// judge an edition, the organizers approve, add or remove judges and check them in
// at the registration desk, and the portal asks whether the caller is a judge.
// Judging itself (rooms, schedule, desk, results) is the judging services.
package judge

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/checkin"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/discord"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/volunteer"
)

// DB is what the service reads and writes through: a pool, or anything that
// begins a transaction.
type DB interface {
	dbq.DBTX
	Begin(context.Context) (pgx.Tx, error)
}

// Service is query.v1.JudgeService. Notices go out through sender and link to origin,
// the portal's own address.
type Service struct {
	db      DB
	desk    *checkin.Desk
	discord *discord.Discord
	audit   *audit.Recorder
	mail    mail.Sender
	origin  string
}

// New reads and writes through db. The registration desk checks judges in, and d
// keeps a linked Discord account's judge role in step with who is approved.
func New(db DB, desk *checkin.Desk, d *discord.Discord, sender mail.Sender, origin string) *Service {
	return &Service{db: db, desk: desk, discord: d, audit: audit.New(db), mail: sender, origin: origin}
}

// isJudgeTTL is how long the answer to IsJudge is kept for a person and edition.
const isJudgeTTL = time.Minute

// editable are the statuses of an edition that people can see and that is not over:
// judges are recruited from the announcement, before registration opens.
var editable = []string{"announced", "open", "closed", "in_progress"}

// msgBanned is what an organizer adding or approving a banned person is told.
const msgBanned = "That person is banned from hackathons."

// notApplied is what a change to an application the caller never made is answered with.
func notApplied() error { return rpc.NotFound("You have not applied to judge this hackathon.") }

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// forgetPortal drops the person's portal context, which the sidebar reads and keeps
// five minutes: without it a judge approved or removed waits out that long for the
// Judge tab to appear or go.
func forgetPortal(ctx context.Context, userID string) {
	rpc.CacheFrom(ctx).Delete(portalctx.Key(userID))
}

// record writes an audit row for a change that has committed. A person closing the
// tab must not lose it.
func (s *Service) record(ctx context.Context, e audit.Entry) {
	s.audit.Record(context.WithoutCancel(ctx), e)
}

// send mails a notice. It is best-effort: the change stands if the mail does not go
// out, and the log is the only record that it did not.
func (s *Service) send(ctx context.Context, what, hackathonID, to string, template func(mail.HackathonParams) mail.Email) {
	if err := s.deliver(ctx, dbq.New(s.db), hackathonID, to, template); err != nil {
		slog.Error("judge: notice not sent", "notice", what, "hackathon", hackathonID, "err", err)
	}
}

// deliver mails a notice about the edition and says whether it went out.
func (s *Service) deliver(ctx context.Context, q *dbq.Queries, hackathonID, to string, template func(mail.HackathonParams) mail.Email) error {
	name, err := q.HackathonNameOf(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		name, err = "the hackathon", nil
	}
	if err != nil {
		return err
	}
	return s.mail.Send(ctx, template(mail.HackathonParams{To: to, HackathonName: name, Host: s.origin}))
}

// mirrorApproval keeps the application's status in step with a judge approved or
// not, by hand or on a date.
func mirrorApproval(ctx context.Context, q *dbq.Queries, judgeID, hackathonID string, approved bool) error {
	status := "pending"
	if approved {
		status = "approved"
	}
	return q.JudgeMirrorApproval(ctx, dbq.JudgeMirrorApprovalParams{Status: status, JudgeID: judgeID, HackathonID: hackathonID})
}

// approvalMoved is what follows once that is committed: the portal and Discord
// catch up.
func (s *Service) approvalMoved(ctx context.Context, c *cache.Cache, userID string) {
	// The sidebar reads portal context, which lives 5 minutes: without this the
	// approved judge waits out that TTL before the Judge tab appears.
	c.Delete(portalctx.Key(userID))
	// Approval and removal of approval both move the Discord role.
	s.discord.SyncRoles(ctx, userID)
}

// isJudge is the answer IsJudge keeps.
type isJudge struct {
	judge    bool
	id, name *string
}

// IsJudge says whether the caller is an approved judge of the edition.
func (s *Service) IsJudge(ctx context.Context, req *connect.Request[queryv1.JudgeServiceIsJudgeRequest]) (*connect.Response[queryv1.JudgeServiceIsJudgeResponse], error) {
	q, userID, c := dbq.New(s.db), rpc.CallerFrom(ctx).ID, rpc.CacheFrom(ctx)
	// The platform's single definition of the current edition; ordering by start
	// date alone picks next year's draft.
	hackathonID, err := portalctx.ResolveHackathonID(ctx, c, q, req.Msg.GetHackathonId())
	if err != nil {
		return nil, err
	}
	if hackathonID == "" {
		return connect.NewResponse(&queryv1.JudgeServiceIsJudgeResponse{}), nil
	}
	got, err := cache.GetOrSet(ctx, c, "judge:"+userID+":"+hackathonID, isJudgeTTL, func(ctx context.Context) (isJudge, error) {
		row, err := q.JudgeApproved(ctx, dbq.JudgeApprovedParams{UserID: userID, HackathonID: hackathonID})
		if errors.Is(err, pgx.ErrNoRows) {
			return isJudge{}, nil
		}
		return isJudge{true, &row.ID, ptr.NilIfEmpty(row.Name)}, err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgeServiceIsJudgeResponse{IsJudge: got.judge, JudgeId: got.id, Name: got.name, HackathonId: &hackathonID}), nil
}

// MyApplications is every judging application the caller has made, so an applicant
// waiting on approval still has a status to look at.
func (s *Service) MyApplications(ctx context.Context, _ *connect.Request[queryv1.JudgeServiceMyApplicationsRequest]) (*connect.Response[queryv1.JudgeServiceMyApplicationsResponse], error) {
	q := dbq.New(s.db)
	mine, err := q.JudgesOfUser(ctx, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	items := []*queryv1.JudgeServiceApplicationStatus{}
	if len(mine) == 0 {
		return connect.NewResponse(&queryv1.JudgeServiceMyApplicationsResponse{Items: items}), nil
	}
	byID := make(map[string]dbq.JudgesOfUserRow, len(mine))
	ids := make([]string, len(mine))
	for i, j := range mine {
		byID[j.ID], ids[i] = j, j.ID
	}
	assignments, err := q.JudgeAssignmentsOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	applied := map[string]bool{}
	for _, a := range assignments {
		applied[a.JudgeID] = true
		j := byID[a.JudgeID]
		// The judges row is what every judging gate reads, so it, not the assignment's
		// own status column, decides this.
		items = append(items, &queryv1.JudgeServiceApplicationStatus{
			HackathonId: a.HackathonID, Track: a.Track, AppliedAt: rpc.TS(a.AssignedAt), Approved: j.IsActive, CanAttendInPerson: j.CanAttendInPerson,
			SpotAcceptedAt: rpc.TSPtr(j.SpotAcceptedAt),
		})
	}
	// An organizer who adds a judge directly writes the judges row and no
	// assignment. Without these the register page offered that judge the form again,
	// and submitting it overwrote their row.
	for _, j := range mine {
		if !applied[j.ID] {
			items = append(items, &queryv1.JudgeServiceApplicationStatus{
				HackathonId: j.HackathonID, AppliedAt: rpc.TS(j.CreatedAt), Approved: j.IsActive, CanAttendInPerson: j.CanAttendInPerson,
				SpotAcceptedAt: rpc.TSPtr(j.SpotAcceptedAt),
			})
		}
	}
	return connect.NewResponse(&queryv1.JudgeServiceMyApplicationsResponse{Items: items}), nil
}

// application is the form of a judge application, which Register and
// UpdateMyApplication share so that an edit is held to the rules the first
// submission was.
type application struct {
	hackathonID, name, email                           string
	phone, company, title, specialty, linkedin, github *string
	previousExperience, whyJudge                       string
	dietary                                            []string
	shirtSize, track                                   *string
	canAttend                                          bool
}

// check holds the form to what the schema cannot say: the two texts that zod trimmed
// before it measured them, and the two links. It leaves the texts trimmed.
func (a *application) check() error {
	var bad []rpc.Violation
	trimmed := func(field, value string) string {
		value = jstext.Trim(value)
		switch n := utf8.RuneCountInString(value); {
		case n < 1:
			bad = append(bad, rpc.Violation{Field: field, Message: "Too small: expected string to have >=1 characters"})
		case n > 2000:
			bad = append(bad, rpc.Violation{Field: field, Message: "Too big: expected string to have <=2000 characters"})
		}
		return value
	}
	link := func(field string, value *string) {
		if value == nil || *value == "" {
			return
		}
		if protocol, ok := jstext.URLProtocol(*value); !ok || (protocol != "http:" && protocol != "https:") {
			bad = append(bad, rpc.Violation{Field: field, Message: "Invalid URL"})
		}
		if utf8.RuneCountInString(*value) > 500 {
			bad = append(bad, rpc.Violation{Field: field, Message: "Too big: expected string to have <=500 characters"})
		}
	}
	a.previousExperience = trimmed("previous_experience", a.previousExperience)
	link("linkedin_url", a.linkedin)
	link("github_url", a.github)
	a.whyJudge = trimmed("why_judge", a.whyJudge)
	if len(bad) == 0 {
		return nil
	}
	return rpc.Invalid(bad...)
}

// checkTrack is the edition's own spelling of the track the judge would like, or nil
// for none. Organizers read it when seating judges, so a free-text value that matches
// none of the edition's labels would only be noise. "createX" is a label the submit
// form offers.
func checkTrack(e dbq.JudgeEditionRow, track *string) (*string, error) {
	if track == nil || *track == "" {
		return nil, nil
	}
	allowed := append(append(slices.Clone(e.Tracks), e.Challenges...), "createX")
	// Case-insensitive match, but the stored value is the edition's own spelling.
	if i := slices.IndexFunc(allowed, func(t string) bool { return strings.EqualFold(t, jstext.Trim(*track)) }); i >= 0 {
		return &allowed[i], nil
	}
	if len(allowed) == 1 {
		return nil, rpc.BadRequest("This hackathon has no tracks or challenges configured yet. Leave the track empty and an organizer will place you.")
	}
	return nil, rpc.BadRequest(`"` + *track + `" is not a track or challenge on this hackathon. Choose one of: ` + strings.Join(allowed, ", ") + ".")
}

func registerForm(m *queryv1.JudgeServiceRegisterRequest) *application {
	return &application{
		hackathonID: m.HackathonId, name: m.Name, email: m.Email, phone: m.Phone, company: m.Company, title: m.Title,
		specialty: m.Specialty, linkedin: m.LinkedinUrl, github: m.GithubUrl, previousExperience: m.PreviousExperience,
		dietary: m.DietaryRestrictions, shirtSize: m.ShirtSize, canAttend: m.GetCanAttendInPerson(), whyJudge: m.WhyJudge, track: m.PreferredTrack,
	}
}

func updateForm(m *queryv1.JudgeServiceUpdateMyApplicationRequest) *application {
	return &application{
		hackathonID: m.HackathonId, name: m.Name, email: m.Email, phone: m.Phone, company: m.Company, title: m.Title,
		specialty: m.Specialty, linkedin: m.LinkedinUrl, github: m.GithubUrl, previousExperience: m.PreviousExperience,
		dietary: m.DietaryRestrictions, shirtSize: m.ShirtSize, canAttend: m.GetCanAttendInPerson(), whyJudge: m.WhyJudge, track: m.PreferredTrack,
	}
}

// Register applies to judge an edition that people can see and that is not over.
func (s *Service) Register(ctx context.Context, req *connect.Request[queryv1.JudgeServiceRegisterRequest]) (*connect.Response[queryv1.JudgeServiceRegisterResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	a, userID := registerForm(req.Msg), rpc.CallerFrom(ctx).ID
	if err := a.check(); err != nil {
		return nil, err
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Any uuid used to pass, and one that did not exist hit the foreign key as a 500.
		edition, err := q.JudgeEdition(ctx, a.hackathonID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || !edition.IsPublic || !slices.Contains(editable, edition.Status) {
			return rpc.NotFound("That hackathon is not taking judge applications.")
		}
		if participant, err := q.JudgeIsParticipant(ctx, dbq.JudgeIsParticipantParams{HackathonID: a.hackathonID, UserID: userID}); err != nil {
			return err
		} else if participant {
			return rpc.BadRequest("You cannot apply to be a judge because you are registered as a participant for this hackathon.")
		}

		judgeID, err := q.JudgeIDOfUser(ctx, dbq.JudgeIDOfUserParams{UserID: userID, HackathonID: a.hackathonID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// Only newcomers: someone on the roster already is answered as before.
			if edition.JudgeApplicationsClosed {
				return rpc.BadRequest("Judge applications are closed. We already have the maximum number of judges.")
			}
			// Approved by an admin, and not before.
			judgeID, err = q.JudgeApply(ctx, dbq.JudgeApplyParams{
				UserID: userID, HackathonID: a.hackathonID, Name: &a.name, Email: &a.email, Phone: a.phone, Company: a.company,
				Title: a.title, Specialty: a.specialty, LinkedinUrl: ptr.NilIfEmpty(a.linkedin), GithubUrl: ptr.NilIfEmpty(a.github),
				PreviousExperience: &a.previousExperience, DietaryRestrictions: nonNil(a.dietary), ShirtSize: a.shirtSize,
				CanAttendInPerson: &a.canAttend, WhyJudge: &a.whyJudge,
			})
		case err == nil:
			// A field the form left out stays as it was.
			err = q.JudgeReapply(ctx, dbq.JudgeReapplyParams{
				Name: &a.name, Email: &a.email, Phone: a.phone, Company: a.company, Title: a.title, Specialty: a.specialty,
				LinkedinUrl: a.linkedin, GithubUrl: a.github, PreviousExperience: &a.previousExperience,
				DietaryRestrictions: nonNil(a.dietary), ShirtSize: a.shirtSize, CanAttendInPerson: &a.canAttend, WhyJudge: &a.whyJudge, ID: judgeID,
			})
		}
		if err != nil {
			return err
		}

		// The application itself: one per judge per edition, carrying the preferred track.
		if _, err := q.JudgeAssignmentOf(ctx, dbq.JudgeAssignmentOfParams{JudgeID: judgeID, HackathonID: a.hackathonID}); err == nil {
			return rpc.Refuse(connect.CodeAlreadyExists, "You have already applied to judge this hackathon.")
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		track, err := checkTrack(edition, a.track)
		if err != nil {
			return err
		}
		return q.JudgeAssignmentInsert(ctx, dbq.JudgeAssignmentInsertParams{JudgeID: judgeID, HackathonID: a.hackathonID, Track: track})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgeServiceRegisterResponse{Success: true}), nil
}

// MyApplication is the caller's saved application, to prefill the edit form.
func (s *Service) MyApplication(ctx context.Context, req *connect.Request[queryv1.JudgeServiceMyApplicationRequest]) (*connect.Response[queryv1.JudgeServiceMyApplicationResponse], error) {
	q := dbq.New(s.db)
	j, err := q.JudgeOfUser(ctx, dbq.JudgeOfUserParams{UserID: rpc.CallerFrom(ctx).ID, HackathonID: req.Msg.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.JudgeServiceMyApplicationResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	track, err := q.JudgeAssignmentTrack(ctx, dbq.JudgeAssignmentTrackParams{JudgeID: j.ID, HackathonID: req.Msg.HackathonId})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgeServiceMyApplicationResponse{Value: &queryv1.JudgeServiceApplication{
		Name: j.Name, Email: j.Email, Phone: j.Phone, Company: j.Company, Title: j.Title, Specialty: j.Specialty,
		LinkedinUrl: j.LinkedinUrl, GithubUrl: j.GithubUrl, PreviousExperience: j.PreviousExperience,
		DietaryRestrictions: j.DietaryRestrictions, WhyJudge: j.WhyJudge, CanAttendInPerson: j.CanAttendInPerson, PreferredTrack: track,
	}}), nil
}

// openEdition is the edition while an application can still be corrected, which is
// until the edition is over.
func openEdition(ctx context.Context, q *dbq.Queries, hackathonID string) (dbq.JudgeEditionRow, error) {
	e, err := q.JudgeEdition(ctx, hackathonID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return e, err
	}
	if err != nil || !(volunteer.Edition{Status: e.Status, EndDate: e.EndDate}).AllowsEdits(rpc.Now()) {
		return e, rpc.BadRequest("This hackathon is over, so applications can't be edited.")
	}
	return e, nil
}

// UpdateMyApplication edits the caller's own application. Approval (is_active and
// the application's status) is deliberately not touched: only an organizer moves it.
func (s *Service) UpdateMyApplication(ctx context.Context, req *connect.Request[queryv1.JudgeServiceUpdateMyApplicationRequest]) (*connect.Response[queryv1.JudgeServiceUpdateMyApplicationResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	a, userID := updateForm(req.Msg), rpc.CallerFrom(ctx).ID
	if err := a.check(); err != nil {
		return nil, err
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		edition, err := openEdition(ctx, q, a.hackathonID)
		if err != nil {
			return err
		}
		judgeID, err := q.JudgeIDOfUser(ctx, dbq.JudgeIDOfUserParams{UserID: userID, HackathonID: a.hackathonID})
		if errors.Is(err, pgx.ErrNoRows) {
			return notApplied()
		}
		if err != nil {
			return err
		}
		track, err := checkTrack(edition, a.track)
		if err != nil {
			return err
		}
		// The form resubmits every field, so a blank optional one clears it.
		if err := q.JudgeEdit(ctx, dbq.JudgeEditParams{
			Name: &a.name, Email: &a.email, Phone: ptr.NilIfEmpty(a.phone), Company: ptr.NilIfEmpty(a.company), Title: ptr.NilIfEmpty(a.title),
			Specialty: ptr.NilIfEmpty(a.specialty), LinkedinUrl: ptr.NilIfEmpty(a.linkedin), GithubUrl: ptr.NilIfEmpty(a.github),
			PreviousExperience: &a.previousExperience, DietaryRestrictions: nonNil(a.dietary), CanAttendInPerson: &a.canAttend,
			WhyJudge: &a.whyJudge, ID: judgeID,
		}); err != nil {
			return err
		}
		return q.JudgeAssignmentSetTrack(ctx, dbq.JudgeAssignmentSetTrackParams{JudgeID: judgeID, HackathonID: a.hackathonID, Track: track})
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgeServiceUpdateMyApplicationResponse{Success: true}), nil
}

// SetMyAttendance is just the in-person answer. From an approved judge it is also
// how they accept their spot.
func (s *Service) SetMyAttendance(ctx context.Context, req *connect.Request[queryv1.JudgeServiceSetMyAttendanceRequest]) (*connect.Response[queryv1.JudgeServiceSetMyAttendanceResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	if _, err := openEdition(ctx, q, req.Msg.HackathonId); err != nil {
		return nil, err
	}
	_, err := q.JudgeSetOwnAttendance(ctx, dbq.JudgeSetOwnAttendanceParams{UserID: rpc.CallerFrom(ctx).ID, HackathonID: req.Msg.HackathonId, CanAttendInPerson: req.Msg.CanAttendInPerson, Now: rpc.Now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notApplied()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgeServiceSetMyAttendanceResponse{Success: true}), nil
}

// List is the judges, newest first, optionally of one edition. A judges row belongs
// to exactly one edition. Rows carry phones and dietary answers, so a bug tester is turned away.
func (s *Service) List(ctx context.Context, req *connect.Request[queryv1.JudgeServiceListRequest]) (*connect.Response[queryv1.JudgeServiceListResponse], error) {
	if c := rpc.CallerFrom(ctx); c != nil && c.Admin != nil && auth.IsBugTester(c.Admin.Role) {
		return nil, rpc.Refuse(connect.CodePermissionDenied, "Admin access required")
	}
	q := dbq.New(s.db)
	rows, err := q.JudgeRoster(ctx, req.Msg.HackathonId)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.JudgeServiceListedJudge, len(rows))
	ids := make([]string, len(rows))
	byID := make(map[string]*queryv1.JudgeServiceListedJudge, len(rows))
	for i, r := range rows {
		var approveOn *string
		if r.ApproveOn.Valid {
			approveOn = new(r.ApproveOn.Time.Format(time.DateOnly))
		}
		items[i] = &queryv1.JudgeServiceListedJudge{
			Id: r.ID, UserId: r.UserID, HackathonId: r.HackathonID, Name: r.Name, Email: r.Email, Phone: r.Phone, Company: r.Company,
			Title: r.Title, Specialty: r.Specialty, LinkedinUrl: r.LinkedinUrl, GithubUrl: r.GithubUrl, PreviousExperience: r.PreviousExperience,
			DietaryRestrictions: r.DietaryRestrictions, ShirtSize: r.ShirtSize, CanAttendInPerson: r.CanAttendInPerson, WhyJudge: r.WhyJudge,
			IsActive: r.IsActive, ApproveOn: approveOn, SpotAcceptedAt: rpc.TSPtr(r.SpotAcceptedAt), CheckedInAt: rpc.TSPtr(r.CheckedInAt), CheckedInById: r.CheckedInByID, CreatedAt: rpc.TS(r.CreatedAt), UpdatedAt: rpc.TS(r.UpdatedAt),
			User: &queryv1.JudgeServiceUser{Id: r.UserID, Name: r.UserName, Email: r.UserEmail, Image: r.UserImage},
		}
		ids[i], byID[r.ID] = r.ID, items[i]
	}
	assignments, err := q.JudgeRosterAssignments(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, a := range assignments {
		j := byID[a.JudgeID]
		j.Assignments = append(j.Assignments, &queryv1.JudgeServiceAssignment{
			Id: a.ID, JudgeId: a.JudgeID, HackathonId: a.HackathonID, AssignedAt: rpc.TS(a.AssignedAt), Status: a.Status, IsLead: a.IsLead,
			Track: a.Track, Hackathon: &queryv1.JudgeServiceHackathon{Id: a.HackathonID, Name: a.HackathonName},
		})
	}
	return connect.NewResponse(&queryv1.JudgeServiceListResponse{Items: items}), nil
}

// account is the person a judge is added as.
type account struct {
	id, email string
	name      *string
}

// accountOf is the user an id names, or else the one with the email.
func accountOf(ctx context.Context, q *dbq.Queries, userID, email string) (account, error) {
	if userID != "" {
		u, err := q.JudgeAccountByID(ctx, userID)
		return account{u.ID, u.Email, u.Name}, err
	}
	u, err := q.JudgeAccountByEmail(ctx, email)
	return account{u.ID, u.Email, u.Name}, err
}

// Create adds a judge directly, a sponsor or a walk-in, rather than waiting for them
// to apply. By email, because that is what an organizer has; the person needs an
// account, which signing in once creates.
func (s *Service) Create(ctx context.Context, req *connect.Request[queryv1.JudgeServiceCreateRequest]) (*connect.Response[queryv1.JudgeServiceCreateResponse], error) {
	m := req.Msg
	email := jstext.Trim(m.GetEmail())
	if m.Email != nil {
		var bad []rpc.Violation
		if !rpc.EmailPattern.MatchString(email) {
			bad = append(bad, rpc.Violation{Field: "email", Message: "Invalid email address"})
		}
		if utf8.RuneCountInString(email) > 255 {
			bad = append(bad, rpc.Violation{Field: "email", Message: "Too big: expected string to have <=255 characters"})
		}
		if len(bad) > 0 {
			return nil, rpc.Invalid(bad...)
		}
	}
	if m.GetUserId() == "" && email == "" {
		return nil, rpc.Invalid(rpc.Violation{Field: "email", Message: "Give the judge's email address."})
	}

	q := dbq.New(s.db)
	user, err := accountOf(ctx, q, m.GetUserId(), email)
	if errors.Is(err, pgx.ErrNoRows) {
		if m.GetUserId() != "" {
			return nil, rpc.NotFound("User not found")
		}
		return nil, rpc.NotFound("No account uses that email. Ask them to sign in to the portal once, then add them.")
	}
	if err != nil {
		return nil, err
	}
	if exists, err := q.JudgeExists(ctx, dbq.JudgeExistsParams{UserID: user.id, HackathonID: m.HackathonId}); err != nil {
		return nil, err
	} else if exists {
		return nil, rpc.BadRequest("User is already a judge for this hackathon")
	}
	if banned, err := q.IsHackathonBanned(ctx, strings.ToLower(jstext.Trim(user.email))); err != nil {
		return nil, err
	} else if banned {
		return nil, rpc.BadRequest(msgBanned)
	}
	// Register refuses this too: nobody judges the edition they compete in.
	if participant, err := q.JudgeIsParticipant(ctx, dbq.JudgeIsParticipantParams{HackathonID: m.HackathonId, UserID: user.id}); err != nil {
		return nil, err
	} else if participant {
		return nil, rpc.BadRequest("That person is registered as a participant for this hackathon.")
	}

	// A manually created judge is active by default.
	name := user.name
	if m.GetName() != "" {
		name = m.Name
	}
	approvedAt := rpc.Now()
	row, err := q.JudgeAdd(ctx, dbq.JudgeAddParams{UserID: user.id, HackathonID: m.HackathonId, Name: name, Email: &user.email, ApprovedAt: &approvedAt})
	if err != nil {
		return nil, err
	}
	// Same as approval: the sidebar caches, so the new judge would otherwise wait out
	// the TTL for the Judge tab.
	forgetPortal(ctx, user.id)
	// Someone already linked to Discord gets the judge role without linking again.
	s.discord.SyncRoles(ctx, user.id)
	// There was no application, so nothing else tells them they are a judge. Its own
	// copy rather than the approval's.
	if user.email != "" {
		s.send(ctx, "added", m.HackathonId, user.email, mail.JudgeAdded)
	}
	return connect.NewResponse(&queryv1.JudgeServiceCreateResponse{
		Id: row.ID, UserId: row.UserID, HackathonId: row.HackathonID, Name: row.Name, Email: row.Email, Phone: row.Phone, Company: row.Company,
		Title: row.Title, Specialty: row.Specialty, LinkedinUrl: row.LinkedinUrl, GithubUrl: row.GithubUrl, PreviousExperience: row.PreviousExperience,
		DietaryRestrictions: row.DietaryRestrictions, ShirtSize: row.ShirtSize, CanAttendInPerson: row.CanAttendInPerson, WhyJudge: row.WhyJudge,
		IsActive: row.IsActive, CheckedInAt: rpc.TSPtr(row.CheckedInAt), CheckedInById: row.CheckedInByID, CreatedAt: rpc.TS(row.CreatedAt), UpdatedAt: rpc.TS(row.UpdatedAt),
	}), nil
}

// SetActive approves a judge or takes the approval away. The update hands back the
// row as it was too, from the same locked statement, because the approval email
// has to know whether this click was the transition.
func (s *Service) SetActive(ctx context.Context, req *connect.Request[queryv1.JudgeServiceSetActiveRequest]) (*connect.Response[queryv1.JudgeServiceSetActiveResponse], error) {
	m := req.Msg
	var updated dbq.JudgeSetActiveRow
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var err error
		if updated, err = q.JudgeSetActive(ctx, dbq.JudgeSetActiveParams{Active: m.IsActive, ID: m.JudgeId, Now: rpc.Now()}); err != nil || !m.IsActive {
			return err
		}
		// Asked once the row is locked: a ban that had it first is seen here, and
		// one that comes later waits and takes the approval away.
		banned, err := q.JudgeIsBanned(ctx, m.JudgeId)
		if err == nil && banned {
			return rpc.BadRequest(msgBanned)
		}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Judge not found")
	}
	if err != nil {
		return nil, err
	}

	if !m.IsActive {
		// A judge who is no longer approved has no business showing as in a room.
		if err := checkin.CloseJudgeSeats(ctx, s.db, updated.HackathonID, updated.UserID, rpc.Now()); err != nil {
			return nil, err
		}
		if updated.WasCheckedInAt != nil {
			s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: "judge.undoCheckIn", ResourceID: m.JudgeId, Metadata: map[string]any{
				"hackathonId": updated.HackathonID, "reason": "deactivated", "previousCheckedInById": updated.WasCheckedInByID,
				"previousCheckedInAt": updated.WasCheckedInAt.UTC().Format("2006-01-02T15:04:05.000Z"),
			}})
		}
	}

	if err := mirrorApproval(ctx, dbq.New(s.db), m.JudgeId, updated.HackathonID, m.IsActive); err != nil {
		return nil, err
	}
	s.approvalMoved(ctx, rpc.CacheFrom(ctx), updated.UserID)

	// Tells the judge they were approved, which the register success screen promises.
	// Only on the transition.
	if m.IsActive && !updated.WasActive && updated.Email != nil && *updated.Email != "" {
		s.send(ctx, "approved", updated.HackathonID, *updated.Email, mail.JudgeApproved)
	}
	return connect.NewResponse(&queryv1.JudgeServiceSetActiveResponse{Success: true, IsActive: m.IsActive}), nil
}

// SetCheckedIn is the registration desk by hand, for a judge with no phone: the same
// check-in as scanning their pass, audited as a manual one since no pass was read.
// Both directions write the audit row: the stamp does not keep who vouched once it is
// undone, the log does.
func (s *Service) SetCheckedIn(ctx context.Context, req *connect.Request[queryv1.JudgeServiceSetCheckedInRequest]) (*connect.Response[queryv1.JudgeServiceSetCheckedInResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	actor := checkin.Actor{ID: c.ID, Role: c.Admin.Role}
	var name string
	var err error
	if m.CheckedIn {
		name, err = s.desk.CheckInJudge(ctx, m.HackathonId, m.JudgeId, actor, points.MethodManual)
	} else {
		name, err = s.desk.UndoJudgeCheckIn(ctx, m.HackathonId, m.JudgeId, actor)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgeServiceSetCheckedInResponse{Success: true, Name: name, CheckedIn: m.CheckedIn}), nil
}

// SetCanAttendInPerson sets the in-person answer for a judge who replied by email.
// Leaving it out puts it back to not asked.
func (s *Service) SetCanAttendInPerson(ctx context.Context, req *connect.Request[queryv1.JudgeServiceSetCanAttendInPersonRequest]) (*connect.Response[queryv1.JudgeServiceSetCanAttendInPersonResponse], error) {
	m := req.Msg
	_, err := dbq.New(s.db).JudgeSetCanAttend(ctx, dbq.JudgeSetCanAttendParams{ID: m.JudgeId, CanAttendInPerson: m.CanAttendInPerson, Now: rpc.Now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Judge not found")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.JudgeServiceSetCanAttendInPersonResponse{Success: true, CanAttendInPerson: m.CanAttendInPerson}), nil
}

// Remove deletes a judge. judge_vote.judge_id cascades on delete, so removing a
// judge who scored in a past edition would erase those scores.
func (s *Service) Remove(ctx context.Context, req *connect.Request[queryv1.JudgeServiceRemoveRequest]) (*connect.Response[queryv1.JudgeServiceRemoveResponse], error) {
	q := dbq.New(s.db)
	if voted, err := q.JudgeHasVotes(ctx, req.Msg.JudgeId); err != nil {
		return nil, err
	} else if voted {
		return nil, rpc.BadRequest("This judge has already submitted votes and cannot be removed without discarding them.")
	}
	userID, err := q.JudgeRemove(ctx, req.Msg.JudgeId)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	// Or the removed judge keeps a Judge tab that every procedure behind it refuses.
	if err == nil {
		forgetPortal(ctx, userID)
		s.discord.SyncRoles(ctx, userID)
	}
	return connect.NewResponse(&queryv1.JudgeServiceRemoveResponse{Success: true}), nil
}

// InterestList is the public "I might judge" leads from the Hacklytics site, newest
// first. Nobody there has an account: this is the list to invite to the full judge
// application from. `total` is the real count, `rows` is capped.
func (s *Service) InterestList(ctx context.Context, _ *connect.Request[queryv1.JudgeServiceInterestListRequest]) (*connect.Response[queryv1.JudgeServiceInterestListResponse], error) {
	if c := rpc.CallerFrom(ctx); c != nil && c.Admin != nil && auth.IsBugTester(c.Admin.Role) {
		return nil, rpc.Refuse(connect.CodePermissionDenied, "Admin access required")
	}
	q := dbq.New(s.db)
	rows, err := q.JudgeInterestRows(ctx)
	if err != nil {
		return nil, err
	}
	total, err := q.JudgeInterestTotal(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*queryv1.JudgeServiceInterest, len(rows))
	for i, r := range rows {
		out[i] = &queryv1.JudgeServiceInterest{
			Id: r.ID, Edition: r.Edition, Name: r.Name, Email: r.Email, Company: r.Company, Title: r.Title, Expertise: r.Expertise,
			LinkedinUrl: r.LinkedinUrl, Message: r.Message, CreatedAt: rpc.TS(r.CreatedAt), UpdatedAt: rpc.TS(r.UpdatedAt),
		}
	}
	return connect.NewResponse(&queryv1.JudgeServiceInterestListResponse{Total: total, Rows: out}), nil
}
