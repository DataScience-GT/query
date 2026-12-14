// Package admin serves query.v1.AdminService: the staff roster, and the counts the
// admin analytics pages read.
package admin

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/discord"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/metrics"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Service is query.v1.AdminService. A volunteer's Discord role is kept in step
// through d whenever a volunteer row is granted, changed or removed.
type Service struct {
	db      dbq.DBTX
	discord *discord.Discord
	audit   *audit.Recorder
}

// New reads and writes through db.
func New(db dbq.DBTX, d *discord.Discord) *Service {
	return &Service{db: db, discord: d, audit: audit.New(db)}
}

// How long each answer is kept. The analytics pages poll every 15 seconds and stay
// open all weekend, so an entry caps the load at one round of aggregates per
// interval, and GetOrSet makes every tab that polled in the same tick share it.
const (
	isAdminTTL = time.Minute
	liveTTL    = 15 * time.Second
	growthTTL  = 5 * time.Minute
	listTTL    = time.Minute
)

// staffListKey is the cache key of List, which every change to a role forgets. The
// admin: namespace the writes sweep does not reach it.
const staffListKey = "admins:list"

func badRequest(message string) *connect.Error {
	return rpc.Refuse(connect.CodeInvalidArgument, message)
}

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsOpt(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// timePtr is an instant a request names, as a JavaScript Date held it.
func timePtr(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	m := jstime.Millis(t.AsTime())
	return &m
}

func now() time.Time { return jstime.Millis(time.Now()) }

// count is a head count as the contract carries it. A club has far fewer than 2^31
// of anything.
func count[N int | int64](n N) int32 { return int32(n) } //nolint:gosec // G115: see above.

// mayManage is nil when a caller holding role may make a change that sets the
// given roles, and names permissions or not. Roles are a super admin's to give,
// with one exception: anyone on the admin team may grant and revoke the volunteer
// tier, which scans badges and nothing else. A role left out is "".
func mayManage(role string, namesPermissions bool, roles ...string) error {
	if role == "super_admin" {
		return nil
	}
	if !namesPermissions && !slices.ContainsFunc(roles, func(r string) bool { return r != "" && r != "volunteer" }) {
		return nil
	}
	return rpc.Forbidden("Super admin access required")
}

// permissionsOf is the list a request names: empty when it names an empty one and
// nil when it names none, the difference between setting them to nothing and
// leaving them alone.
func permissionsOf(p *queryv1.AdminServicePermissions) []string {
	if p == nil {
		return nil
	}
	return append([]string{}, p.Items...)
}

// forget drops what is cached of one person's role: the gate's rows, the portal
// context the sidebar reads, and the staff list.
func forget(ctx context.Context, userID string) {
	c := rpc.CacheFrom(ctx)
	c.DeletePattern("admin:" + userID + "*")
	c.Delete(staffListKey)
	c.Delete(portalctx.Key(userID))
}

// settle is what follows a change to a person's row once it is written: the caches
// that held it are forgotten, a volunteer's Discord role follows the change, and
// the trail records who made it. affectsDiscord says the row was, or became, a
// volunteer's.
func (s *Service) settle(ctx context.Context, userID string, affectsDiscord bool, e audit.Entry) {
	forget(ctx, userID)
	if affectsDiscord {
		s.discord.SyncRoles(ctx, userID)
	}
	e.UserID, e.ResourceID, e.Severity = rpc.CallerFrom(ctx).ID, userID, dbq.SecuritySeverityWarn
	s.audit.Record(context.WithoutCancel(ctx), e)
}

// IsAdmin says whether the caller is full staff. A lapsed term has no role at all.
// The answer is kept a minute, the negative one too.
func (s *Service) IsAdmin(ctx context.Context, _ *connect.Request[queryv1.AdminServiceIsAdminRequest]) (*connect.Response[queryv1.AdminServiceIsAdminResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	res, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "admin:"+userID, isAdminTTL, func(ctx context.Context) (*queryv1.AdminServiceIsAdminResponse, error) {
		out := &queryv1.AdminServiceIsAdminResponse{}
		admin, err := dbq.New(s.db).ActiveAdmin(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if !auth.Expired(&admin, time.Now()) {
			out.Role = &admin.Role
			if out.IsAdmin = auth.IsStaff(admin.Role); out.IsAdmin {
				out.Permissions = admin.Permissions
			}
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// AnalyticsOverview is the headline counts. Today starts at midnight in Atlanta,
// not on the server: it runs in UTC, which rolled over at 8pm Eastern, midway
// through an evening event.
func (s *Service) AnalyticsOverview(ctx context.Context, _ *connect.Request[queryv1.AdminServiceAnalyticsOverviewRequest]) (*connect.Response[queryv1.AdminServiceAnalyticsOverviewResponse], error) {
	res, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "admin:analytics-overview", liveTTL, func(ctx context.Context) (*queryv1.AdminServiceAnalyticsOverviewResponse, error) {
		r, err := dbq.New(s.db).AdminAnalyticsOverview(ctx, jstime.StartOfEasternDay(time.Now()))
		if err != nil {
			return nil, err
		}
		return &queryv1.AdminServiceAnalyticsOverviewResponse{
			TotalParticipants: r.TotalParticipants, TotalEvents: r.TotalEvents, TotalHackathons: r.TotalHackathons,
			// Kept as the sum, so a caller that only knew the blended number still moves.
			CheckinsToday: r.BadgeScansToday + r.DoorCheckinsToday, BadgeScansToday: r.BadgeScansToday, DoorCheckinsToday: r.DoorCheckinsToday,
		}, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// HackathonLive is what the Prometheus gauges carry, for the analytics page: a
// scrape is optional, and this is what staff open during the weekend.
func (s *Service) HackathonLive(ctx context.Context, _ *connect.Request[queryv1.AdminServiceHackathonLiveRequest]) (*connect.Response[queryv1.AdminServiceHackathonLiveResponse], error) {
	res, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "admin:hackathon-live", liveTTL, func(ctx context.Context) (*queryv1.AdminServiceHackathonLiveResponse, error) {
		live, err := metrics.LiveHackathons(ctx, dbq.New(s.db), time.Now())
		if err != nil {
			return nil, err
		}
		out := &queryv1.AdminServiceHackathonLiveResponse{Items: make([]*queryv1.AdminServiceLiveHackathon, len(live))}
		for i, e := range live {
			participants := make(map[string]int32, len(e.Participants))
			for status, n := range e.Participants {
				participants[status] = count(n)
			}
			out.Items[i] = &queryv1.AdminServiceLiveHackathon{
				Edition: e.Edition, Phase: e.Phase, JudgingActive: e.JudgingActive, Projects: count(e.Projects),
				CheckinsToday: count(e.CheckinsToday), JudgingProjects: count(e.JudgingProjects), Votes: count(e.Votes),
				Participants: participants,
			}
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// Growth is membership growth for the Insights page, kept five minutes: nobody
// watches a membership curve move minute to minute, and every open tab would
// otherwise re-scan the member table.
func (s *Service) Growth(ctx context.Context, _ *connect.Request[queryv1.AdminServiceGrowthRequest]) (*connect.Response[queryv1.AdminServiceGrowthResponse], error) {
	res, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "admin:growth", growthTTL, func(ctx context.Context) (*queryv1.AdminServiceGrowthResponse, error) {
		rows, err := dbq.New(s.db).AdminGrowthMembers(ctx)
		if err != nil {
			return nil, err
		}
		return growth(rows, time.Now()), nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// growth is the twelve months up to now's, with a running total that starts from
// everyone who joined before them. UTC throughout: the bucket a member lands in
// must not depend on the time zone of the browser asking.
func growth(rows []dbq.AdminGrowthMembersRow, now time.Time) *queryv1.AdminServiceGrowthResponse {
	now = jstime.Millis(now)
	months := make([]*queryv1.AdminServiceGrowthMonth, 12)
	window := make(map[string]*queryv1.AdminServiceGrowthMonth, len(months))
	for i := range months {
		key := time.Date(now.Year(), now.Month()-time.Month(len(months)-1-i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		months[i] = &queryv1.AdminServiceGrowthMonth{Month: key}
		window[key] = months[i]
	}
	first := months[0].Month

	// Everyone who joined before the window still counts in the running totals;
	// they just have no bar of their own.
	var priorMembers, priorBootcamp int32
	termCounts := map[string]int32{}
	var terms []string
	totals := &queryv1.AdminServiceGrowthTotals{Members: count(len(rows)), CurrentTerm: membership.CurrentTerm(now)}
	for _, row := range rows {
		key := row.CreatedAt.UTC().Format("2006-01")
		if key < first {
			priorMembers++
			if row.BootcampMember {
				priorBootcamp++
			}
		} else if m := window[key]; m != nil {
			m.Joined++
			if row.BootcampMember {
				m.JoinedBootcamp++
			}
		}
		if row.BootcampTerm != nil && *row.BootcampTerm != "" {
			if termCounts[*row.BootcampTerm]++; termCounts[*row.BootcampTerm] == 1 {
				terms = append(terms, *row.BootcampTerm)
			}
		}
		if row.IsActive && row.MembershipEndDate != nil && row.MembershipEndDate.After(now) {
			totals.ActiveMembers++
		}
		if row.BootcampMember {
			totals.BootcampAllTime++
		}
	}
	totals.BootcampThisTerm = termCounts[totals.CurrentTerm]

	members, bootcamp := priorMembers, priorBootcamp
	for _, m := range months {
		members += m.Joined
		bootcamp += m.JoinedBootcamp
		m.Members, m.BootcampMembers = members, bootcamp
	}
	// Chronological: a locale compare puts 2026-fall before 2026-spring.
	slices.SortStableFunc(terms, membership.CompareTerms)
	enrolled := make([]*queryv1.AdminServiceTermEnrollment, len(terms))
	for i, term := range terms {
		enrolled[i] = &queryv1.AdminServiceTermEnrollment{Term: term, Enrolled: termCounts[term]}
	}
	return &queryv1.AdminServiceGrowthResponse{Months: months, Terms: enrolled, Totals: totals}
}

// List is the full staff roster, newest first, kept a minute. Every row is
// returned: a cap here hid older appointments from the only page that can
// revoke them. A bug tester is refused: they cannot manage roles and
// /admin/staff is hidden from them.
func (s *Service) List(ctx context.Context, _ *connect.Request[queryv1.AdminServiceListRequest]) (*connect.Response[queryv1.AdminServiceListResponse], error) {
	if auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role) {
		return nil, rpc.Forbidden("Admin access required")
	}
	res, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), staffListKey, listTTL, func(ctx context.Context) (*queryv1.AdminServiceListResponse, error) {
		rows, err := dbq.New(s.db).AdminList(ctx)
		if err != nil {
			return nil, err
		}
		out := &queryv1.AdminServiceListResponse{Items: make([]*queryv1.AdminServiceListedAdmin, len(rows))}
		for i, r := range rows {
			out.Items[i] = &queryv1.AdminServiceListedAdmin{
				Id: r.ID, UserId: r.UserID, Role: r.Role, Permissions: r.Permissions, IsActive: r.IsActive,
				ExpiresAt: tsOpt(r.ExpiresAt), CreatedAt: ts(r.CreatedAt), UpdatedAt: ts(r.UpdatedAt),
				User: &queryv1.AdminServiceUser{Id: r.UserID, Name: r.PersonName, Email: r.PersonEmail, Image: r.PersonImage},
			}
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// emailPattern is zod's email pattern, which is stricter than the HTML one.
var emailPattern = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// checkEmail is an address trimmed, as zod trimmed before it checked, and what was
// wrong with it.
func checkEmail(raw string) (string, []rpc.Violation) {
	email := jstext.Trim(raw)
	var bad []rpc.Violation
	if !emailPattern.MatchString(email) {
		bad = append(bad, rpc.Violation{Field: "email", Message: "Invalid email address"})
	}
	if utf16Len(email) > 255 {
		bad = append(bad, rpc.Violation{Field: "email", Message: "Too big: expected string to have <=255 characters"})
	}
	return email, bad
}

// FindUserByEmail finds the person a role is about to be granted to, by their exact
// sign-in address. Exact rather than a prefix search: a partial match list is how
// the wrong Alex ends up with scanner access, and it also means this cannot
// enumerate the user table. It confirms an address already known.
func (s *Service) FindUserByEmail(ctx context.Context, req *connect.Request[queryv1.AdminServiceFindUserByEmailRequest]) (*connect.Response[queryv1.AdminServiceFindUserByEmailResponse], error) {
	email, bad := checkEmail(req.Msg.Email)
	if len(bad) > 0 {
		return nil, rpc.Invalid(bad...)
	}
	// ACCESS_ADMIN lets a bug tester through for reads; this one confirms that an
	// address has an account, which they have no business doing.
	if auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role) {
		return nil, rpc.Forbidden("Admin access required")
	}

	q := dbq.New(s.db)
	// lower() on both sides: some older rows kept the casing they were typed in.
	user, err := q.AdminFindUserByEmail(ctx, strings.ToLower(email))
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.AdminServiceFindUserByEmailResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	found := &queryv1.AdminServiceFoundUser{Id: user.ID, Name: user.Name, Email: user.Email, Image: user.Image}
	existing, err := q.AdminRoleOfUser(ctx, user.ID)
	if err == nil {
		found.ExistingRole = &queryv1.AdminServiceExistingRole{Id: existing.ID, Role: existing.Role, IsActive: existing.IsActive, ExpiresAt: tsOpt(existing.ExpiresAt)}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	return connect.NewResponse(&queryv1.AdminServiceFindUserByEmailResponse{User: found}), nil
}

// Create grants a role. A volunteer who is already linked to Discord gets the role
// there at once.
func (s *Service) Create(ctx context.Context, req *connect.Request[queryv1.AdminServiceCreateRequest]) (*connect.Response[queryv1.AdminServiceCreateResponse], error) {
	m, caller := req.Msg, rpc.CallerFrom(ctx).Admin.Role
	if err := mayManage(caller, m.Permissions != nil, m.Role); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	checks, err := q.AdminCreateChecks(ctx, m.UserId)
	if err != nil {
		return nil, err
	}
	if !checks.UserExists {
		return nil, rpc.NotFound("User not found")
	}
	if checks.AlreadyAdmin {
		return nil, badRequest("User is already an admin")
	}
	// The column holds an empty array for a row that was given no permissions.
	permissions := permissionsOf(m.Permissions)
	if permissions == nil {
		permissions = []string{}
	}
	row, err := q.AdminInsert(ctx, dbq.AdminInsertParams{UserID: m.UserId, Role: m.Role, Permissions: permissions, ExpiresAt: timePtr(m.ExpiresAt)})
	if err != nil {
		return nil, err
	}
	s.settle(ctx, m.UserId, row.Role == "volunteer", audit.Entry{Action: "admin.create", Metadata: map[string]any{"role": m.Role, "grantedBy": caller}})
	return connect.NewResponse(&queryv1.AdminServiceCreateResponse{
		Id: row.ID, UserId: row.UserID, Role: row.Role, Permissions: row.Permissions, IsActive: row.IsActive,
		ExpiresAt: tsOpt(row.ExpiresAt), CreatedAt: ts(row.CreatedAt), UpdatedAt: ts(row.UpdatedAt),
	}), nil
}

// refusedWrite translates a guarded write that matched no row: either the row
// disappeared first, or a non-super-admin lost a race with a promotion past the
// volunteer tier.
func (s *Service) refusedWrite(ctx context.Context, adminID string, onlyVolunteer bool) error {
	if !onlyVolunteer {
		return rpc.NotFound("Admin not found")
	}
	if _, err := dbq.New(s.db).AdminByID(ctx, adminID); errors.Is(err, pgx.ErrNoRows) {
		return rpc.NotFound("Admin not found")
	} else if err != nil {
		return err
	}
	return rpc.Forbidden("Super admin access required")
}

// Update changes a row. Both ends of the change count: the role being set, and the
// role being held. Without that a plain admin could "grant volunteer" to a super
// admin and demote them.
func (s *Service) Update(ctx context.Context, req *connect.Request[queryv1.AdminServiceUpdateRequest]) (*connect.Response[queryv1.AdminServiceUpdateResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	// A role this caller may not set is refused before any lookup.
	if err := mayManage(c.Admin.Role, m.Permissions != nil, m.GetRole()); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	target, err := q.AdminByID(ctx, m.AdminId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Admin not found")
	}
	if err != nil {
		return nil, err
	}
	if err := mayManage(c.Admin.Role, false, target.Role); err != nil {
		return nil, err
	}
	own := target.UserID == c.ID
	if own && m.IsActive != nil && !*m.IsActive {
		return nil, badRequest("Cannot deactivate your own admin account")
	}
	if own && m.Role != nil && *m.Role != target.Role {
		return nil, badRequest("Cannot change your own role. Ask another super admin to do it.")
	}

	// Only a super admin can hand the role back out, so losing the last one locks
	// the org out of admin management with no in-app recovery. Demoting is one way;
	// deactivating or ending the term now are the others, and an expired super
	// admin is not a remaining one.
	at := time.Now()
	if target.Role == "super_admin" && ((m.Role != nil && *m.Role != "super_admin") ||
		(m.IsActive != nil && !*m.IsActive) ||
		(m.ExpiresAt != nil && !m.ExpiresAt.AsTime().After(at))) {
		superAdmins, err := q.AdminSuperAdmins(ctx)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(superAdmins, func(other dbq.Admin) bool { return other.ID != target.ID && !auth.Expired(&other, at) }) {
			return nil, badRequest("Cannot remove the last super admin")
		}
	}

	onlyVolunteer := c.Admin.Role != "super_admin"
	updated, err := q.AdminUpdate(ctx, dbq.AdminUpdateParams{
		ID: m.AdminId, OnlyVolunteer: onlyVolunteer, Role: m.Role, Permissions: permissionsOf(m.Permissions), IsActive: m.IsActive,
		ClearExpiresAt: m.ClearExpiresAt, ExpiresAt: timePtr(m.ExpiresAt), UpdatedAt: now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, s.refusedWrite(ctx, m.AdminId, onlyVolunteer)
	}
	if err != nil {
		return nil, err
	}
	// Becoming, ceasing to be, switching off or renewing a volunteer moves the
	// Discord volunteer role.
	s.settle(ctx, target.UserID, target.Role == "volunteer" || updated.Role == "volunteer", audit.Entry{
		Action: "admin.update", Metadata: map[string]any{"from": target.Role, "to": updated.Role, "isActive": updated.IsActive, "changedBy": c.Admin.Role},
	})
	return connect.NewResponse(&queryv1.AdminServiceUpdateResponse{
		Id: updated.ID, UserId: updated.UserID, Role: updated.Role, Permissions: updated.Permissions, IsActive: updated.IsActive,
		ExpiresAt: tsOpt(updated.ExpiresAt), CreatedAt: ts(updated.CreatedAt), UpdatedAt: ts(updated.UpdatedAt),
	}), nil
}

// Remove takes a role away for good.
func (s *Service) Remove(ctx context.Context, req *connect.Request[queryv1.AdminServiceRemoveRequest]) (*connect.Response[queryv1.AdminServiceRemoveResponse], error) {
	c := rpc.CallerFrom(ctx)
	q := dbq.New(s.db)
	target, err := q.AdminByID(ctx, req.Msg.AdminId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Admin not found")
	}
	if err != nil {
		return nil, err
	}
	if err := mayManage(c.Admin.Role, false, target.Role); err != nil {
		return nil, err
	}
	if target.UserID == c.ID {
		return nil, badRequest("Cannot remove your own admin account")
	}
	onlyVolunteer := c.Admin.Role != "super_admin"
	n, err := q.AdminDelete(ctx, dbq.AdminDeleteParams{ID: target.ID, OnlyVolunteer: onlyVolunteer})
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, s.refusedWrite(ctx, target.ID, onlyVolunteer)
	}
	s.settle(ctx, target.UserID, target.Role == "volunteer", audit.Entry{
		Action: "admin.remove", Metadata: map[string]any{"role": target.Role, "removedBy": c.Admin.Role},
	})
	return connect.NewResponse(&queryv1.AdminServiceRemoveResponse{Success: true}), nil
}
