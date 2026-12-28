package hackathon

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/discord"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

const (
	msgAlreadyRegistered = "You are already registered for this hackathon"
	msgNotRegistered     = "You are not registered for this hackathon."
	msgNotOpen           = "Registration is not open for this hackathon"
	msgBusy              = "Your registration changed just now. Refresh the page and try again."
)

// registrationsTTL is short because the page refetches right after joining a team
// or withdrawing, and a write only clears the instance that served it.
const registrationsTTL = 2 * time.Second

// registrationsKey is a person's own list of registrations.
func registrationsKey(userID string) string { return "hackathon:registrations:" + userID }

// open reports whether an edition takes registrations right now: it is open and
// its deadline, if it has one, has not passed.
func open(h dbq.Hackathon, now time.Time) bool {
	return h.Status == "open" && (h.RegistrationDeadline == nil || !now.After(*h.RegistrationDeadline))
}

// hasResume refuses an application with neither a link to a resume nor an
// uploaded one on file. It reads the database, not a cached list, so an upload
// made a moment ago on another instance still counts.
func (s *Service) hasResume(ctx context.Context, userID string, link *string) error {
	if link != nil && jstext.Trim(*link) != "" {
		return nil
	}
	onFile, err := s.q.HasResume(ctx, userID)
	if err != nil {
		return err
	}
	if !onFile {
		return rpc.BadRequest("Upload your resume or paste a link to it.")
	}
	return nil
}

// Register files the application, pending. No seat is claimed: capacity counts
// accepted people, not applications, so applying is never refused for being full.
// The seat is taken when an organiser accepts. The draft goes in the same
// transaction, so there is no moment where someone is registered and still
// reminded.
func (s *Service) Register(ctx context.Context, req *connect.Request[queryv1.HackathonServiceRegisterRequest]) (*connect.Response[queryv1.HackathonServiceRegisterResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	in, userID, now := req.Msg, rpc.CallerFrom(ctx).ID, s.now()
	a, err := application(in, now.Year())
	if err != nil {
		return nil, err
	}
	if err := s.hasResume(ctx, userID, in.ResumeUrl); err != nil {
		return nil, err
	}

	var created dbq.InsertParticipantRow
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		h, err := q.GetHackathon(ctx, in.HackathonId)
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("Hackathon not found")
		}
		if err != nil {
			return err
		}
		if h.Status != "open" {
			return rpc.BadRequest(msgNotOpen)
		}
		if h.RegistrationDeadline != nil && now.After(*h.RegistrationDeadline) {
			return rpc.BadRequest("Registration deadline has passed")
		}
		if _, err := q.ParticipantOf(ctx, dbq.ParticipantOfParams{HackathonID: in.HackathonId, UserID: userID}); err == nil {
			return rpc.BadRequest(msgAlreadyRegistered)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// The mirror of a judge being refused when they registered: an approved
		// judge who also competed could grade their own team.
		if _, err := q.JudgeIDOf(ctx, dbq.JudgeIDOfParams{HackathonID: in.HackathonId, UserID: userID}); err == nil {
			return rpc.Forbidden("You are a judge for this hackathon, so you can't register as a hacker.")
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// A membership is annual and edition-independent, so it is keyed on the
		// person alone.
		var memberID *string
		switch id, err := q.MemberIDOf(ctx, userID); {
		case err == nil:
			memberID = &id
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		created, err = q.InsertParticipant(ctx, insertOf(in.HackathonId, userID, memberID, in, a))
		if db.IsUniqueViolation(err) {
			return rpc.BadRequest(msgAlreadyRegistered)
		}
		if err != nil {
			return err
		}
		return q.DeleteDraft(ctx, dbq.DeleteDraftParams{UserID: userID, HackathonID: in.HackathonId})
	})
	if err != nil {
		return nil, err
	}

	// What this registration changed, once committed: the edition's seat count and
	// roster, and this person's own list. Anything broader takes every other
	// person's cached data down with it.
	c := rpc.CacheFrom(ctx)
	c.Delete("hackathon:" + in.HackathonId)
	c.Delete("hackathon:" + in.HackathonId + ":participants")
	c.Delete(registrationsKey(userID))
	return connect.NewResponse(&queryv1.HackathonServiceRegisterResponse{
		Id: created.ID, HackathonId: created.HackathonID, RegistrationStatus: created.RegistrationStatus,
		RegisteredAt: rpc.TS(created.RegisteredAt),
	}), nil
}

// insertOf is the answers as the row of a new registration.
func insertOf(hackathonID, userID string, memberID *string, in *queryv1.HackathonServiceRegisterRequest, a dbq.UpdateMyRegistrationParams) dbq.InsertParticipantParams {
	return dbq.InsertParticipantParams{
		HackathonID: hackathonID, UserID: userID, MemberID: memberID,
		FirstName: a.FirstName, LastName: a.LastName, Phone: a.Phone, Age: a.Age, Gender: a.Gender,
		Pronouns: a.Pronouns, Race: a.Race, Underrepresented: a.Underrepresented,
		School: a.School, Major: a.Major, GraduationYear: a.GraduationYear, LevelOfStudy: a.LevelOfStudy,
		Country: a.Country, FirstGeneration: a.FirstGeneration, HackathonsAttended: a.HackathonsAttended,
		ResumeUrl: a.ResumeUrl, LinkedinUrl: a.LinkedinUrl, GithubUrl: a.GithubUrl, WhyAttend: a.WhyAttend,
		ShirtSize: a.ShirtSize, DietaryRestrictions: a.DietaryRestrictions,
		EmergencyContact: a.EmergencyContact, EmergencyPhone: a.EmergencyPhone, NeedsHardware: a.NeedsHardware,
		IsGtStudent: a.IsGtStudent, IsDsgtMember: a.IsDsgtMember, AttendedHacklyticsBefore: a.AttendedHacklyticsBefore,
		UsCitizen: a.UsCitizen, TravelReimbursement: a.TravelReimbursement, TravelFromCity: a.TravelFromCity,
		TravelFromState: a.TravelFromState, TravelFromCountry: a.TravelFromCountry,
		TravelDistance: a.TravelDistance, TravelMethod: a.TravelMethod, TechJourney: a.TechJourney,
		HelpfulFeedback: a.HelpfulFeedback, TrackInterest: a.TrackInterest, DreamBuild: a.DreamBuild,
		ReferralSource: a.ReferralSource, RamadanFasting: a.RamadanFasting, AnythingElse: a.AnythingElse,
		FavoriteFlower: a.FavoriteFlower, FavoriteSnack: a.FavoriteSnack, Excitement: a.Excitement,
		AgreeToCodeOfConduct: &in.AgreeToCodeOfConduct, MlhCodeOfConduct: &in.MlhCodeOfConduct,
		MlhDataSharing: &in.MlhDataSharing, MlhInformationalEmails: a.MlhInformationalEmails,
	}
}

// UpdateMyRegistration fixes an application nobody has reviewed yet. Once an
// organiser decides, the answers are what they decided on, so the edit closes
// with the decision, and with registration itself. The consents are not asked
// again: they were needed to submit and stay as given.
func (s *Service) UpdateMyRegistration(ctx context.Context, req *connect.Request[queryv1.HackathonServiceUpdateMyRegistrationRequest]) (*connect.Response[queryv1.HackathonServiceUpdateMyRegistrationResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	// The same form without the consents, under the same field numbers.
	in := &queryv1.HackathonServiceRegisterRequest{}
	if err := into(in, req.Msg); err != nil {
		return nil, err
	}
	userID, now := rpc.CallerFrom(ctx).ID, s.now()
	a, err := application(in, now.Year())
	if err != nil {
		return nil, err
	}
	if err := s.hasResume(ctx, userID, in.ResumeUrl); err != nil {
		return nil, err
	}

	h, err := s.q.GetHackathon(ctx, in.HackathonId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Hackathon not found")
	}
	if err != nil {
		return nil, err
	}
	if !open(h, now) {
		return nil, rpc.BadRequest("Registration has closed, so applications can't be edited.")
	}
	p, err := s.q.ParticipantOf(ctx, dbq.ParticipantOfParams{HackathonID: in.HackathonId, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(msgNotRegistered)
	}
	if err != nil {
		return nil, err
	}
	if p.RegistrationStatus != "pending" {
		return nil, rpc.Forbidden("Your application has been reviewed, so it can't be edited.")
	}

	a.ID, a.UpdatedAt = p.ID, now
	n, err := s.q.UpdateMyRegistration(ctx, a)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, rpc.Conflict("Your application was reviewed just now, so it can't be edited. Refresh the page.")
	}
	// Only this person's own list carries these answers; the public roster and the
	// seat count are untouched.
	rpc.CacheFrom(ctx).Delete(registrationsKey(userID))
	return connect.NewResponse(&queryv1.HackathonServiceUpdateMyRegistrationResponse{Success: true}), nil
}

// WithdrawRegistration takes back the caller's own registration. Refused once
// they are part of the event, on a team, checked in, or with a project, since
// undoing any of those affects other people and is an organiser's call.
func (s *Service) WithdrawRegistration(ctx context.Context, req *connect.Request[queryv1.HackathonServiceWithdrawRegistrationRequest]) (*connect.Response[queryv1.HackathonServiceWithdrawRegistrationResponse], error) {
	hackathonID, userID := req.Msg.HackathonId, rpc.CallerFrom(ctx).ID
	p, err := s.q.ParticipantOf(ctx, dbq.ParticipantOfParams{HackathonID: hackathonID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(msgNotRegistered)
	}
	if err != nil {
		return nil, err
	}

	// A finished event's registrations are its record of who took part.
	h, err := s.q.GetHackathon(ctx, hackathonID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if discord.IsOverEdition(h.Status) {
		return nil, rpc.Forbidden("This hackathon is over, so registrations can't be withdrawn.")
	}
	switch {
	case p.RegistrationStatus == "checked_in":
		return nil, rpc.Forbidden("You have already checked in. Ask an organizer if you need to leave the event.")
	case p.RegistrationStatus == "rejected" || p.RegistrationStatus == "waitlisted":
		// Withdrawing deletes the row, and registering again makes a fresh pending
		// one that a wave would take. That is a way round a rejection or a
		// waitlist, so those stay on record until staff act.
		return nil, rpc.Forbidden("Your application has been decided, so it can't be withdrawn. Email hello@hacklytics.io if you need help.")
	case p.TeamID != nil:
		return nil, rpc.Forbidden("Leave your team first, then withdraw.")
	}
	_, err = s.q.ProjectOfSubmitter(ctx, dbq.ProjectOfSubmitterParams{HackathonID: hackathonID, SubmittedByID: &p.ID})
	if err == nil {
		return nil, rpc.Forbidden("Withdraw your project first, then your registration.")
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// The checks above are a read; a badge scan or a team join can land before
	// this. Repeating them in the delete removes nothing in that case. A linked
	// Discord account is owed a sync, even if this request's own attempt below
	// does not reach Discord.
	var removed int64
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) (err error) {
		if removed, err = dbq.New(tx).DeleteWithdrawnParticipant(ctx, p.ID); err != nil || removed == 0 {
			return err
		}
		return discord.MarkRolesPending(ctx, tx, []string{userID})
	})
	if err != nil {
		return nil, err
	}
	if removed == 0 {
		return nil, rpc.Conflict(msgBusy)
	}

	c := rpc.CacheFrom(ctx)
	c.Delete("hackathon:" + hackathonID)
	c.Delete("hackathon:" + hackathonID + ":participants")
	c.Delete("hackathon:" + hackathonID + ":analytics")
	c.Delete(registrationsKey(userID))
	s.d.SyncRoles(ctx, userID)
	return connect.NewResponse(&queryv1.HackathonServiceWithdrawRegistrationResponse{Success: true}), nil
}

// ConfirmAttendance is an accepted hacker saying they are coming. A seat is held
// on the strength of an acceptance email, so organisers need to see who has not
// answered and free those seats for the waitlist. Repeating it keeps the first
// answer. It is taking part, not a way out, so a ban refuses it like registering.
func (s *Service) ConfirmAttendance(ctx context.Context, req *connect.Request[queryv1.HackathonServiceConfirmAttendanceRequest]) (*connect.Response[queryv1.HackathonServiceConfirmAttendanceResponse], error) {
	if err := rpc.RequireNotBanned(ctx); err != nil {
		return nil, err
	}
	userID := rpc.CallerFrom(ctx).ID
	p, err := s.q.ParticipantOf(ctx, dbq.ParticipantOfParams{HackathonID: req.Msg.HackathonId, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(msgNotRegistered)
	}
	if err != nil {
		return nil, err
	}
	// checked_in is accepted too: a door scan landing before a stale tab's click
	// should not read as an error.
	if !discord.IsAcceptedHacker(p.RegistrationStatus) {
		return nil, rpc.Forbidden("Only accepted hackers can confirm they are coming.")
	}
	h, err := s.q.GetHackathon(ctx, req.Msg.HackathonId)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if discord.IsOverEdition(h.Status) {
		return nil, rpc.Forbidden("This hackathon is over, so there is nothing to confirm.")
	}
	if p.AttendanceConfirmedAt != nil {
		return connect.NewResponse(&queryv1.HackathonServiceConfirmAttendanceResponse{ConfirmedAt: rpc.TS(*p.AttendanceConfirmedAt)}), nil
	}
	confirmed := s.now()
	n, err := s.q.ConfirmAttendance(ctx, dbq.ConfirmAttendanceParams{ID: p.ID, AttendanceConfirmedAt: &confirmed})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, rpc.Conflict(msgBusy)
	}
	// The stamp shows on this person's own registration list and on the organisers'
	// roster, which is not cached. The seat count, the public roster and the
	// analytics did not move.
	rpc.CacheFrom(ctx).Delete(registrationsKey(userID))
	return connect.NewResponse(&queryv1.HackathonServiceConfirmAttendanceResponse{ConfirmedAt: rpc.TS(confirmed)}), nil
}

// MyRegistrations is the caller's registrations with their edition and team.
// The portal layout and the page both prefetch it, so callers that miss together
// share one read.
func (s *Service) MyRegistrations(ctx context.Context, _ *connect.Request[queryv1.HackathonServiceMyRegistrationsRequest]) (*connect.Response[queryv1.HackathonServiceMyRegistrationsResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	items, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), registrationsKey(userID), registrationsTTL, func(ctx context.Context) ([]*queryv1.HackathonServiceRegistration, error) {
		rows, err := s.q.MyRegistrations(ctx, userID)
		if err != nil {
			return nil, err
		}
		items := make([]*queryv1.HackathonServiceRegistration, len(rows))
		for i, r := range rows {
			item := &queryv1.HackathonServiceRegistration{
				Id: r.ID, HackathonId: r.HackathonID, RegistrationStatus: r.RegistrationStatus, TeamId: r.TeamID,
				AttendanceConfirmedAt: rpc.TSPtr(r.AttendanceConfirmedAt), HasSubmittedProject: r.HasSubmittedProject,
				Hackathon: &queryv1.HackathonServiceRegistrationHackathon{
					Id: r.HackathonID, Name: r.HackathonName, Description: r.HackathonDescription, Theme: r.HackathonTheme,
					Status: r.HackathonStatus, StartDate: rpc.TS(r.StartDate), EndDate: rpc.TS(r.EndDate),
					RegistrationDeadline: rpc.TSPtr(r.RegistrationDeadline),
				},
			}
			if r.TeamID != nil {
				item.Team = &queryv1.HackathonServiceRegistrationTeam{
					Id: *r.TeamID, Name: *r.TeamName, CaptainId: *r.TeamCaptainID,
					MaxMembers: *r.TeamMaxMembers, CurrentMembers: r.TeamMembers,
				}
			}
			items[i] = item
		}
		return items, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonServiceMyRegistrationsResponse{Items: items}), nil
}
