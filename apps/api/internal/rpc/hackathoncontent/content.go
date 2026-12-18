// Package hackathoncontent serves query.v1.HackathonContentService: the project
// gallery and its repairs, the published results, a participant's own record and
// the announcements an edition sends.
package hackathoncontent

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/mail"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Service is query.v1.HackathonContentService.
type Service struct {
	pool  *pgxpool.Pool
	q     *dbq.Queries
	audit *audit.Recorder
	mail  mail.Sender
	now   func() time.Time
}

// New reads and writes through pool and sends announcements through sender.
func New(pool *pgxpool.Pool, sender mail.Sender) *Service {
	return &Service{pool: pool, q: dbq.New(pool), audit: audit.New(pool), mail: sender, now: time.Now}
}

// publicStatuses are the project statuses the public gallery shows. A project
// becomes public once its team has submitted it: drafts stay hidden.
var publicStatuses = []string{"submitted", "judging", "winner"}

// The cache keys and lifetimes of the reads that are served to everyone.
const (
	resultsTTL        = 60 * time.Second
	projectsTTL       = 120 * time.Second
	publicProjectsTTL = 60 * time.Second
	publicProjectsMax = 2000
)

func projectsKey(hackathonID string) string { return "hackathon:" + hackathonID + ":projects" }
func resultsKey(hackathonID string) string  { return "hackathon:" + hackathonID + ":results" }

// evictProjects drops what an edition's project reads cached.
func evictProjects(c *cache.Cache, hackathonID string) {
	c.Delete(projectsKey(hackathonID))
	c.DeletePattern("hackathon:" + hackathonID + ":public-projects*")
}

// RequireVisible refuses to serve anything that belongs to an edition the caller
// cannot see. A draft is one nobody outside the team is meant to know exists, so
// it is NotFound and not PermissionDenied: saying a hidden edition exists is most
// of the leak. Cancelled stays visible, because people who registered need to see
// it is off.
func RequireVisible(ctx context.Context, q *dbq.Queries, hackathonID string) error {
	status, err := q.ContentHackathonStatus(ctx, hackathonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return rpc.Refuse(connect.CodeNotFound, "Hackathon not found")
	}
	if err != nil || status != "draft" {
		return err
	}
	staff, err := rpc.IsStaff(ctx)
	if err != nil {
		return err
	}
	if !staff {
		return rpc.Refuse(connect.CodeNotFound, "Hackathon not found")
	}
	return nil
}

// AdminUpdateProject fixes a submitted project on a team's behalf. It is narrow on
// purpose: links and copy, not tracks, since tracks decide which judges a project
// reaches. SubmitProject refuses every edit once the window closes, so a dead
// demo link found during judging had no other remedy.
func (s *Service) AdminUpdateProject(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceAdminUpdateProjectRequest]) (*connect.Response[queryv1.HackathonContentServiceAdminUpdateProjectResponse], error) {
	m := req.Msg
	var bad []rpc.Violation
	for _, l := range []struct {
		field string
		url   *string
	}{{"github_url", m.GithubUrl}, {"demo_url", m.DemoUrl}, {"video_url", m.VideoUrl}} {
		if l.url != nil && *l.url != "" {
			if !jstext.IsWebURL(*l.url) {
				bad = append(bad, rpc.Violation{Field: l.field, Message: "Invalid URL"})
			}
		}
	}
	if len(bad) > 0 {
		return nil, rpc.Invalid(bad...)
	}
	existing, err := s.q.ContentProjectForAdmin(ctx, m.ProjectId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Project not found")
	}
	if err != nil {
		return nil, err
	}
	set := func(link *string) (bool, *string) {
		if link == nil || *link == "" {
			return link != nil, nil
		}
		return true, link
	}
	args := dbq.ContentUpdateProjectParams{ID: m.ProjectId, Name: m.Name, Description: m.Description, Now: jstime.Millis(s.now())}
	args.SetGithubUrl, args.GithubUrl = set(m.GithubUrl)
	args.SetDemoUrl, args.DemoUrl = set(m.DemoUrl)
	args.SetVideoUrl, args.VideoUrl = set(m.VideoUrl)
	row, err := s.q.ContentUpdateProject(ctx, args)
	if err != nil {
		return nil, err
	}
	evictProjects(rpc.CacheFrom(ctx), existing.HackathonID)
	return connect.NewResponse(&queryv1.HackathonContentServiceAdminUpdateProjectResponse{Project: project(row)}), nil
}

// AdminWithdrawProject pulls a submission out of the event. The participant path
// refuses once judging holds the project, but a plagiarised entry is exactly the
// case that arises after judging starts.
func (s *Service) AdminWithdrawProject(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceAdminWithdrawProjectRequest]) (*connect.Response[queryv1.HackathonContentServiceAdminWithdrawProjectResponse], error) {
	m := req.Msg
	existing, err := s.q.ContentProjectForAdmin(ctx, m.ProjectId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.Refuse(connect.CodeNotFound, "Project not found")
	}
	if err != nil {
		return nil, err
	}
	// In judging either by status or because it was promoted into a judging entry
	// that is still live.
	live, err := s.q.ContentHasLiveEntry(ctx, m.ProjectId)
	if err != nil {
		return nil, err
	}
	inJudging := existing.Status == "judging" || live
	if inJudging && !m.Force {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, "This project is in judging. Withdrawing it removes it from judging and the results \u2014 confirm to continue.")
	}

	caller := rpc.CallerFrom(ctx)
	now := jstime.Millis(s.now())
	// The judging entry goes with it, or judges keep seeing the project and it can
	// still be published as a placing.
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := q.ContentWithdrawProject(ctx, dbq.ContentWithdrawProjectParams{ID: m.ProjectId, Now: now}); err != nil {
			return err
		}
		return q.ContentRemoveEntries(ctx, dbq.ContentRemoveEntriesParams{ProjectID: m.ProjectId, Actor: &caller.ID, Now: now})
	})
	if err != nil {
		return nil, err
	}
	severity := dbq.SecuritySeverityWarn
	if inJudging {
		// Pulling a project that is in judging changes the results.
		severity = dbq.SecuritySeverityCritical
	}
	s.audit.Record(ctx, audit.Entry{
		UserID: caller.ID, Action: "hackathon.adminWithdrawProject", ResourceID: m.ProjectId, Severity: severity,
		Metadata: map[string]any{"hackathonId": existing.HackathonID, "previousStatus": existing.Status, "forced": m.Force},
	})

	c := rpc.CacheFrom(ctx)
	evictProjects(c, existing.HackathonID)
	c.Delete(resultsKey(existing.HackathonID))
	return connect.NewResponse(&queryv1.HackathonContentServiceAdminWithdrawProjectResponse{Success: true}), nil
}

// newCollator is the order String.prototype.localeCompare gives under the root
// locale. A Collator keeps scratch buffers and is not safe for concurrent use,
// so each sort makes its own: one shared across requests raced.
func newCollator() *collate.Collator { return collate.New(language.Und) }

// GetResults is the published placings, for everyone: frozen rows from the retired
// pool-dispatch judging (past editions) and placements from room judging. Only
// published rows are read, so a computed but unreviewed draft stays invisible
// until an organiser releases it, and unpublishing takes it back down. Overall
// first, then each scope by label, then by placing.
func (s *Service) GetResults(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceGetResultsRequest]) (*connect.Response[queryv1.HackathonContentServiceGetResultsResponse], error) {
	id := req.Msg.HackathonId
	if err := RequireVisible(ctx, s.q, id); err != nil {
		return nil, err
	}
	items, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), resultsKey(id), resultsTTL, func(ctx context.Context) ([]*queryv1.HackathonContentServiceResult, error) {
		return s.results(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceGetResultsResponse{Items: items}), nil
}

func (s *Service) results(ctx context.Context, hackathonID string) ([]*queryv1.HackathonContentServiceResult, error) {
	var (
		legacy     []dbq.ContentLegacyResultsRow
		placements []dbq.ContentPlacementsRow
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { legacy, err = s.q.ContentLegacyResults(gctx, hackathonID); return })
	g.Go(func() (err error) { placements, err = s.q.ContentPlacements(gctx, hackathonID); return })
	if err := g.Wait(); err != nil {
		return nil, err
	}
	results := make([]*queryv1.HackathonContentServiceResult, 0, len(legacy)+len(placements))
	for _, r := range legacy {
		label := r.Track
		if r.Track == "overall" {
			label = "Overall"
		}
		name := r.ProjectName
		if r.SourceName != nil {
			name = *r.SourceName
		}
		results = append(results, &queryv1.HackathonContentServiceResult{
			Id: r.ID, Scope: r.Track, ScopeLabel: label, Placement: r.Placement,
			ProjectName: name, TeamName: cmp.Or(r.TeamName, r.ProjectTeamMembers),
			GithubUrl: r.GithubUrl, DemoUrl: r.DemoUrl, Score: r.WeightedScore,
		})
	}
	for _, r := range placements {
		// A portal entry's demo links also hold its repository and slides, so only
		// its own demo URL is a demo. A Devpost entry has nothing else to go on but
		// its "Try it out" links.
		demo := r.DemoUrl
		if r.SourceID == nil && len(r.DemoLinks) > 0 {
			demo = &r.DemoLinks[0]
		}
		results = append(results, &queryv1.HackathonContentServiceResult{
			Id: r.ID, Scope: r.Scope, ScopeLabel: r.ScopeLabel, Placement: r.Placement,
			ProjectName: r.Title, EntryId: &r.EntryID, TeamName: r.TeamName,
			GithubUrl: r.GithubUrl, DemoUrl: demo, SubmissionUrl: r.SubmissionUrl, Score: r.Score,
		})
	}
	collator := newCollator()
	slices.SortStableFunc(results, func(a, b *queryv1.HackathonContentServiceResult) int {
		return cmp.Or(
			cmp.Compare(btoi(b.Scope == "overall"), btoi(a.Scope == "overall")),
			collator.CompareString(a.ScopeLabel, b.ScopeLabel),
			cmp.Compare(a.Placement, b.Placement),
			collator.CompareString(a.ProjectName, b.ProjectName),
		)
	})
	return results, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Projects is every project of an edition. The rows are cached whole and
// filtered on the way out, so one entry serves staff and the public: staff keep
// the full list, which the admin projects page shows drafts in, and everyone else
// sees only submitted work.
func (s *Service) Projects(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceProjectsRequest]) (*connect.Response[queryv1.HackathonContentServiceProjectsResponse], error) {
	id := req.Msg.HackathonId
	if err := RequireVisible(ctx, s.q, id); err != nil {
		return nil, err
	}
	projects, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), projectsKey(id), projectsTTL, func(ctx context.Context) ([]*queryv1.HackathonContentServiceProject, error) {
		return s.projects(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	staff, err := rpc.IsStaff(ctx)
	if err != nil {
		return nil, err
	}
	if !staff {
		projects = slices.DeleteFunc(slices.Clone(projects), func(p *queryv1.HackathonContentServiceProject) bool {
			return !slices.Contains(publicStatuses, p.Status)
		})
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceProjectsResponse{Items: projects}), nil
}

// projects reads an edition's projects with their teams and rosters. The
// participant id of whoever filed a solo project is the whole content of that
// person's event pass QR, so it is not copied into the message; the rosters carry
// neither it nor the registration status, because anonymous callers read them.
func (s *Service) projects(ctx context.Context, hackathonID string) ([]*queryv1.HackathonContentServiceProject, error) {
	var (
		rows   []dbq.ContentProjectsRow
		roster []dbq.ContentRosterRow
	)
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { rows, err = s.q.ContentProjects(gctx, hackathonID); return })
	g.Go(func() (err error) { roster, err = s.q.ContentRoster(gctx, hackathonID); return })
	if err := g.Wait(); err != nil {
		return nil, err
	}
	members := map[string][]*queryv1.HackathonContentServiceProjectMember{}
	for _, r := range roster {
		members[*r.TeamID] = append(members[*r.TeamID], &queryv1.HackathonContentServiceProjectMember{
			HackathonId: r.HackathonID, UserId: r.UserID, TeamId: r.TeamID, Name: r.UserName, Image: r.UserImage,
		})
	}
	projects := make([]*queryv1.HackathonContentServiceProject, len(rows))
	for i, r := range rows {
		projects[i] = project(r.HackathonProject)
		if r.TeamRefID != nil {
			projects[i].Team = &queryv1.HackathonContentServiceProjectTeam{
				Id: *r.TeamRefID, Name: *r.TeamRefName, HackathonId: r.TeamHackathonID, Description: r.TeamDescription,
				MaxMembers: r.TeamMaxMembers, CaptainId: r.TeamCaptainID, IsOpen: r.TeamIsOpen,
				CreatedAt: tsp(r.TeamCreatedAt), UpdatedAt: tsp(r.TeamUpdatedAt), Participants: members[*r.TeamRefID],
			}
		}
	}
	return projects, nil
}

// MyParticipantRecord is the caller's own registration row with its team.
func (s *Service) MyParticipantRecord(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceMyParticipantRecordRequest]) (*connect.Response[queryv1.HackathonContentServiceMyParticipantRecordResponse], error) {
	p, err := s.q.ContentMyParticipant(ctx, dbq.ContentMyParticipantParams{HackathonID: req.Msg.HackathonId, UserID: rpc.CallerFrom(ctx).ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.HackathonContentServiceMyParticipantRecordResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	out := participant(p.HackathonParticipant)
	if p.TeamRefID != nil {
		out.Team = &queryv1.HackathonContentServiceTeam{
			Id: *p.TeamRefID, HackathonId: *p.TeamHackathonID, Name: *p.TeamName, Description: p.TeamDescription, MaxMembers: *p.TeamMaxMembers,
			CaptainId: *p.TeamCaptainID, IsOpen: *p.TeamIsOpen, CreatedAt: ts(*p.TeamCreatedAt), UpdatedAt: ts(*p.TeamUpdatedAt),
		}
	}
	return connect.NewResponse(&queryv1.HackathonContentServiceMyParticipantRecordResponse{Value: out}), nil
}

// GetPublicProjects is the public gallery. It is anonymous, and read by most of
// the venue at once when demos open, so it is bounded and cached. Uncached it was
// a full table read with a team join per request, at the busiest moment.
func (s *Service) GetPublicProjects(ctx context.Context, req *connect.Request[queryv1.HackathonContentServiceGetPublicProjectsRequest]) (*connect.Response[queryv1.HackathonContentServiceGetPublicProjectsResponse], error) {
	m := req.Msg
	if err := RequireVisible(ctx, s.q, m.HackathonId); err != nil {
		return nil, err
	}
	limit, offset := int(cmp.Or(m.GetLimit(), 100)), int(m.GetOffset())
	// One cache entry per edition, paged here: a key per caller-chosen page let an anonymous
	// caller fill the cache. shortcut: past publicProjectsMax projects are not served, split the cache by page then.
	key := fmt.Sprintf("hackathon:%s:public-projects", m.HackathonId)
	all, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), key, publicProjectsTTL, func(ctx context.Context) ([]*queryv1.HackathonContentServiceProject, error) {
		rows, err := s.q.ContentPublicProjects(ctx, dbq.ContentPublicProjectsParams{HackathonID: m.HackathonId, Statuses: publicStatuses, Lim: publicProjectsMax, Off: 0})
		if err != nil {
			return nil, err
		}
		items := make([]*queryv1.HackathonContentServiceProject, len(rows))
		for i, r := range rows {
			items[i] = project(r.HackathonProject)
			if r.TeamRefID != nil {
				items[i].Team = &queryv1.HackathonContentServiceProjectTeam{Id: *r.TeamRefID, Name: *r.TeamRefName}
			}
		}
		return items, nil
	})
	if err != nil {
		return nil, err
	}
	items := all[min(offset, len(all)):]
	items = items[:min(limit, len(items))]
	return connect.NewResponse(&queryv1.HackathonContentServiceGetPublicProjectsResponse{Items: items}), nil
}

// ts is t as a JavaScript Date held it: in whole milliseconds.
func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// project leaves submitted_by_id out: it is a participant id, and so the entire
// content of that participant's event pass QR.
func project(p dbq.HackathonProject) *queryv1.HackathonContentServiceProject {
	return &queryv1.HackathonContentServiceProject{
		Id: p.ID, HackathonId: p.HackathonID, TeamId: p.TeamID, Name: p.Name, Description: p.Description,
		Technologies: p.Technologies, Tracks: p.Tracks, Challenges: p.Challenges, IsCreateX: p.IsCreateX,
		TeamMembers: p.TeamMembers, GithubUrl: p.GithubUrl, DemoUrl: p.DemoUrl, VideoUrl: p.VideoUrl, Slides: p.Slides,
		Status: p.Status, Score: p.Score, Ranking: p.Ranking, SubmittedAt: tsp(p.SubmittedAt),
		WithdrawnByAdminAt: tsp(p.WithdrawnByAdminAt), CreatedAt: ts(p.CreatedAt), UpdatedAt: ts(p.UpdatedAt),
	}
}

func participant(p dbq.HackathonParticipant) *queryv1.HackathonContentServiceParticipant {
	return &queryv1.HackathonContentServiceParticipant{
		Id:                       p.ID,
		HackathonId:              p.HackathonID,
		UserId:                   p.UserID,
		MemberId:                 p.MemberID,
		RegistrationStatus:       p.RegistrationStatus,
		TeamId:                   p.TeamID,
		FirstName:                p.FirstName,
		LastName:                 p.LastName,
		Phone:                    p.Phone,
		Age:                      p.Age,
		Gender:                   p.Gender,
		Pronouns:                 p.Pronouns,
		Race:                     p.Race,
		Underrepresented:         p.Underrepresented,
		School:                   p.School,
		Major:                    p.Major,
		FirstGeneration:          p.FirstGeneration,
		GraduationYear:           p.GraduationYear,
		LevelOfStudy:             p.LevelOfStudy,
		Country:                  p.Country,
		HackathonsAttended:       p.HackathonsAttended,
		ResumeUrl:                p.ResumeUrl,
		LinkedinUrl:              p.LinkedinUrl,
		GithubUrl:                p.GithubUrl,
		WhyAttend:                p.WhyAttend,
		ShirtSize:                p.ShirtSize,
		DietaryRestrictions:      p.DietaryRestrictions,
		EmergencyContact:         p.EmergencyContact,
		EmergencyPhone:           p.EmergencyPhone,
		NeedsHardware:            p.NeedsHardware,
		IsGtStudent:              p.IsGtStudent,
		IsDsgtMember:             p.IsDsgtMember,
		AttendedHacklyticsBefore: p.AttendedHacklyticsBefore,
		UsCitizen:                p.UsCitizen,
		TravelReimbursement:      p.TravelReimbursement,
		TravelFromCity:           p.TravelFromCity,
		TravelFromState:          p.TravelFromState,
		TravelFromCountry:        p.TravelFromCountry,
		TravelDistance:           p.TravelDistance,
		TravelMethod:             p.TravelMethod,
		TechJourney:              p.TechJourney,
		HelpfulFeedback:          p.HelpfulFeedback,
		TrackInterest:            p.TrackInterest,
		DreamBuild:               p.DreamBuild,
		ReferralSource:           p.ReferralSource,
		RamadanFasting:           p.RamadanFasting,
		AnythingElse:             p.AnythingElse,
		FavoriteFlower:           p.FavoriteFlower,
		FavoriteSnack:            p.FavoriteSnack,
		Excitement:               p.Excitement,
		AgreeToCodeOfConduct:     p.AgreeToCodeOfConduct,
		MlhCodeOfConduct:         p.MlhCodeOfConduct,
		MlhDataSharing:           p.MlhDataSharing,
		MlhInformationalEmails:   p.MlhInformationalEmails,
		CheckedInAt:              tsp(p.CheckedInAt),
		AttendanceConfirmedAt:    tsp(p.AttendanceConfirmedAt),
		HasSubmittedProject:      p.HasSubmittedProject,
		AcceptanceEmailSentAt:    tsp(p.AcceptanceEmailSentAt),
		AcceptanceWave:           p.AcceptanceWave,
		DiscordUserId:            p.DiscordUserID,
		DiscordUsername:          p.DiscordUsername,
		DiscordLinkedAt:          tsp(p.DiscordLinkedAt),
		BloomRole:                p.FoodGroup,
		RamadanRoleOptIn:         p.RamadanRoleOptIn,
		RegisteredAt:             ts(p.RegisteredAt),
		UpdatedAt:                ts(p.UpdatedAt),
	}
}
