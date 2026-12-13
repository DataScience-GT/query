// Package member serves query.v1.MemberService: a person's club membership, their
// profile and pass, and what staff can do to a membership without a payment.
package member

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/auth"
	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/db"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
	"github.com/DataScience-GT/query/sites/backend/internal/portalctx"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
)

// Service is query.v1.MemberService. Staff changes to a membership are recorded in
// the audit log through rec, after they commit.
type Service struct {
	db    initiative.DB
	audit *audit.Recorder
}

// New reads and writes through db, which is the pool.
func New(db initiative.DB, rec *audit.Recorder) *Service { return &Service{db: db, audit: rec} }

const dayMillis = 24 * 60 * 60 * 1000

var (
	// Letters from every script, plus the combining marks, white space (JavaScript's
	// \s, which Go's lacks) and the straight and typographic apostrophes and
	// hyphens that real names are written with.
	namePattern = regexp.MustCompile(`^[\p{L}\p{M}\t-\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}'’-]+$`)
	// E.164: an optional plus, then 2 to 15 digits, the first not 0.
	phonePattern = regexp.MustCompile(`^\+?[1-9][0-9]{1,14}$`)
	// What z.string().url() drops from a URL it keeps.
	tabsAndNewlines = strings.NewReplacer("\t", "", "\n", "", "\r", "")
)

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

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// jsLen is s.length in JavaScript: a character above U+FFFF counts twice.
func jsLen(s string) int { return len(utf16.Encode([]rune(s))) }

// column is a nullable column a request may name. Set says it does, and a nil
// Value then clears it.
type column struct {
	Value *string
	Set   bool
}

// clearable is the column a text field names: absent leaves it alone, and empty
// clears it.
func clearable(p *string) column {
	if p == nil {
		return column{}
	}
	if *p == "" {
		return column{Set: true}
	}
	return column{Value: p, Set: true}
}

// profile is the fields of a register or update request once they passed their
// checks.
type profile struct {
	firstName, lastName                               *string
	phone, school, major, linkedin, github, portfolio column
}

// checkProfile is what the schema cannot say of a register or update request: the
// name, phone and link rules, with the messages zod used. A name is nil when the
// request leaves it out, which only an update may do.
func checkProfile(firstName, lastName, phone, school, major, linkedin, github, portfolio *string) (profile, error) {
	var f initiative.Form
	checkName := func(field string, value *string) {
		if value == nil {
			return
		}
		switch n := jsLen(*value); {
		case n < 1:
			f.Violate(field, "Too small: expected string to have >=1 characters")
		case n > 100:
			f.Violate(field, "Too big: expected string to have <=100 characters")
		}
		if !namePattern.MatchString(*value) {
			f.Violate(field, "Invalid name format")
		}
	}
	checkName("first_name", firstName)
	checkName("last_name", lastName)
	p := profile{firstName: firstName, lastName: lastName, phone: clearable(phone), school: clearable(school), major: clearable(major)}
	if p.phone.Value != nil && !phonePattern.MatchString(*p.phone.Value) {
		f.Violate("phone_number", "Invalid phone number")
	}
	p.linkedin = link(&f, "linkedin_url", linkedin)
	p.github = link(&f, "github_url", github)
	p.portfolio = link(&f, "portfolio_url", portfolio)
	if err := f.Err(); err != nil {
		return profile{}, err
	}
	return p, nil
}

// link is a URL as z.string().url().max(500) read it: trimmed, without its tabs
// and newlines, and any scheme the URL parser accepts. Empty clears it.
func link(f *initiative.Form, field string, v *string) column {
	if v == nil || *v == "" {
		return clearable(v)
	}
	value := tabsAndNewlines.Replace(jstext.Trim(*v))
	if protocol, ok := jstext.URLProtocol(value); !ok || (protocol != "http:" && protocol != "https:") {
		f.Violate(field, "Invalid URL")
	}
	if jsLen(value) > 500 {
		f.Violate(field, "Too big: expected string to have <=500 characters")
	}
	return column{Value: &value, Set: true}
}

// items is a list a request names, or nil when it leaves it out. A named list is
// never nil, so that an empty one is stored as empty and not as NULL.
func items(l *queryv1.MemberServiceTextList) []string {
	if l == nil {
		return nil
	}
	return append([]string{}, l.Items...)
}

func memberOf(m *dbq.Member) *queryv1.MemberServiceMember {
	if m == nil {
		return nil
	}
	return &queryv1.MemberServiceMember{
		Id: m.ID, UserId: m.UserID, MemberType: m.MemberType, PassCode: m.PassCode, FirstName: m.FirstName, LastName: m.LastName,
		PhoneNumber: m.PhoneNumber, School: m.School, Major: m.Major, GraduationYear: m.GraduationYear,
		IsActive: m.IsActive, BootcampMember: m.BootcampMember, BootcampTerm: m.BootcampTerm,
		JoinedAt: ts(m.JoinedAt), MembershipStartDate: ts(m.MembershipStartDate), MembershipEndDate: tsOpt(m.MembershipEndDate),
		RenewalCount: m.RenewalCount, Skills: m.Skills, Interests: m.Interests,
		LinkedinUrl: m.LinkedinUrl, GithubUrl: m.GithubUrl, PortfolioUrl: m.PortfolioUrl,
		CreatedAt: ts(m.CreatedAt), UpdatedAt: ts(m.UpdatedAt),
	}
}

func directoryEntry(r dbq.MemberDirectoryListRow) *queryv1.MemberServiceDirectoryEntry {
	return &queryv1.MemberServiceDirectoryEntry{
		Id: r.ID, FirstName: r.FirstName, LastName: r.LastName, School: r.School, Major: r.Major,
		Skills: r.Skills, Interests: r.Interests, JoinedAt: ts(r.JoinedAt), MemberType: r.MemberType,
		User: &queryv1.MemberServiceDirectoryUser{Id: r.UserID, Name: r.UserName, Image: r.UserImage},
	}
}

func historyOf(rows []dbq.MembershipHistory) []*queryv1.MemberServiceHistoryEntry {
	out := make([]*queryv1.MemberServiceHistoryEntry, len(rows))
	for i, r := range rows {
		out[i] = &queryv1.MemberServiceHistoryEntry{
			Id: r.ID, MemberId: r.MemberID, Action: r.Action, StartDate: ts(r.StartDate), EndDate: tsOpt(r.EndDate),
			Notes: r.Notes, CreatedAt: ts(r.CreatedAt),
		}
	}
	return out
}

// Me is the caller's member row. "No member row" is kept too, so an unregistered
// user does not query again on every portal page.
func (s *Service) Me(ctx context.Context, _ *connect.Request[queryv1.MemberServiceMeRequest]) (*connect.Response[queryv1.MemberServiceMeResponse], error) {
	id := rpc.CallerFrom(ctx).ID
	m, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "member:me:"+id, time.Minute, func(ctx context.Context) (*dbq.Member, error) {
		m, err := dbq.New(s.db).MemberProfileGet(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return &m, err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.MemberServiceMeResponse{Member: memberOf(m)}), nil
}

// Register writes a profile, not a membership: it has no term and is not active.
// A profile that grants a term would hand any signed-in caller a paid membership
// for nothing, so only createOrUpdateMembership, driven by a completed payment, or
// staff may set one.
func (s *Service) Register(ctx context.Context, req *connect.Request[queryv1.MemberServiceRegisterRequest]) (*connect.Response[queryv1.MemberServiceRegisterResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	p, err := checkProfile(&m.FirstName, &m.LastName, m.PhoneNumber, m.School, m.Major, m.LinkedinUrl, m.GithubUrl, m.PortfolioUrl)
	if err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	if _, err := q.MemberIDByUser(ctx, c.ID); err == nil {
		return nil, badRequest("You already have a member profile")
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	row, err := q.MemberProfileInsert(ctx, dbq.MemberProfileInsertParams{
		UserID: c.ID, FirstName: *p.firstName, LastName: *p.lastName, PhoneNumber: p.phone.Value,
		School: p.school.Value, Major: p.major.Value, GraduationYear: m.GraduationYear,
		Skills: append([]string{}, m.Skills...), Interests: append([]string{}, m.Interests...),
		LinkedinUrl: p.linkedin.Value, GithubUrl: p.github.Value, PortfolioUrl: p.portfolio.Value, MembershipStartDate: now(),
	})
	// The read above only rules out a row committed before it; the unique index
	// settles a double submit.
	if db.IsUniqueViolation(err) {
		return nil, badRequest("You already have a member profile")
	}
	if err != nil {
		return nil, err
	}
	rpc.CacheFrom(ctx).Delete(portalctx.Key(c.ID))
	return connect.NewResponse(&queryv1.MemberServiceRegisterResponse{Member: memberOf(&row)}), nil
}

// Update writes the fields the request names, and clears the ones it empties.
// Without that, a member who emptied their LinkedIn sent nothing, the column was
// skipped and the old value came back: a save that reported success and changed
// nothing.
func (s *Service) Update(ctx context.Context, req *connect.Request[queryv1.MemberServiceUpdateRequest]) (*connect.Response[queryv1.MemberServiceUpdateResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	p, err := checkProfile(m.FirstName, m.LastName, m.PhoneNumber, m.School, m.Major, m.LinkedinUrl, m.GithubUrl, m.PortfolioUrl)
	if err != nil {
		return nil, err
	}
	row, err := dbq.New(s.db).MemberProfileUpdate(ctx, dbq.MemberProfileUpdateParams{
		FirstName: p.firstName, LastName: p.lastName,
		SetPhoneNumber: p.phone.Set, PhoneNumber: p.phone.Value,
		SetSchool: p.school.Set, School: p.school.Value,
		SetMajor: p.major.Set, Major: p.major.Value,
		SetGraduationYear: m.GraduationYear != nil || m.ClearGraduationYear, GraduationYear: m.GraduationYear,
		Skills: items(m.Skills), Interests: items(m.Interests),
		SetLinkedinUrl: p.linkedin.Set, LinkedinUrl: p.linkedin.Value,
		SetGithubUrl: p.github.Set, GithubUrl: p.github.Value,
		SetPortfolioUrl: p.portfolio.Set, PortfolioUrl: p.portfolio.Value,
		Now: now(), UserID: c.ID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Member not found")
	}
	if err != nil {
		return nil, err
	}
	// `me` is kept for a minute; without this the form saves and reads the old
	// values, which looks like the save having failed.
	portalctx.ClearMembershipCaches(rpc.CacheFrom(ctx), c.ID)
	return connect.NewResponse(&queryv1.MemberServiceUpdateResponse{Member: memberOf(&row)}), nil
}

// List is the staff directory of active members, kept for a minute.
func (s *Service) List(ctx context.Context, req *connect.Request[queryv1.MemberServiceListRequest]) (*connect.Response[queryv1.MemberServiceListResponse], error) {
	m := req.Msg
	limit, offset := cmp.Or(deref(m.Limit), 50), deref(m.Offset)
	key := fmt.Sprintf("members:list:%s:%d:%d", cmp.Or(deref(m.MemberType), "all"), limit, offset)
	entries, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), key, time.Minute, func(ctx context.Context) ([]*queryv1.MemberServiceDirectoryEntry, error) {
		rows, err := dbq.New(s.db).MemberDirectoryList(ctx, dbq.MemberDirectoryListParams{MemberType: m.MemberType, RowLimit: limit, RowOffset: offset})
		if err != nil {
			return nil, err
		}
		out := make([]*queryv1.MemberServiceDirectoryEntry, len(rows))
		for i, r := range rows {
			out[i] = directoryEntry(r)
		}
		return out, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.MemberServiceListResponse{Items: entries}), nil
}

// GetById is one member's directory entry, active or not.
func (s *Service) GetById(ctx context.Context, req *connect.Request[queryv1.MemberServiceGetByIdRequest]) (*connect.Response[queryv1.MemberServiceGetByIdResponse], error) {
	r, err := dbq.New(s.db).MemberDirectoryGet(ctx, req.Msg.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("Member not found")
	}
	if err != nil {
		return nil, err
	}
	// The two queries select the same columns.
	return connect.NewResponse(&queryv1.MemberServiceGetByIdResponse{Member: directoryEntry(dbq.MemberDirectoryListRow(r))}), nil
}

// ownHistory is what History keeps for a user: found is false for somebody with no
// member row, which is not the same as a member with nothing in their history.
type ownHistory struct {
	found bool
	items []*queryv1.MemberServiceHistoryEntry
}

// History is the caller's last 50 membership changes. The rows only move when a
// membership does, and every writer evicts through member:*.
func (s *Service) History(ctx context.Context, _ *connect.Request[queryv1.MemberServiceHistoryRequest]) (*connect.Response[queryv1.MemberServiceHistoryResponse], error) {
	id := rpc.CallerFrom(ctx).ID
	h, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "member:history:"+id, time.Minute, func(ctx context.Context) (ownHistory, error) {
		q := dbq.New(s.db)
		memberID, err := q.MemberIDByUser(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ownHistory{}, nil
		}
		if err != nil {
			return ownHistory{}, err
		}
		rows, err := q.MemberHistoryList(ctx, dbq.MemberHistoryListParams{MemberID: memberID, Limit: 50})
		return ownHistory{found: true, items: historyOf(rows)}, err
	})
	if err != nil {
		return nil, err
	}
	if !h.found {
		return nil, notFound("Member not found")
	}
	return connect.NewResponse(&queryv1.MemberServiceHistoryResponse{Items: h.items}), nil
}

// MyPass is the caller's pass, for the QR an officer scans at the door.
func (s *Service) MyPass(ctx context.Context, _ *connect.Request[queryv1.MemberServiceMyPassRequest]) (*connect.Response[queryv1.MemberServiceMyPassResponse], error) {
	r, err := dbq.New(s.db).MemberPass(ctx, rpc.CallerFrom(ctx).ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.MemberServiceMyPassResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.MemberServiceMyPassResponse{Pass: &queryv1.MemberServicePass{
		PassCode: r.PassCode, FirstName: r.FirstName, LastName: r.LastName,
	}}), nil
}

// RotatePass kills a pass that has been photographed or shared. The new one is
// random, and nothing scans the old one: passes are looked up by value.
func (s *Service) RotatePass(ctx context.Context, _ *connect.Request[queryv1.MemberServiceRotatePassRequest]) (*connect.Response[queryv1.MemberServiceRotatePassResponse], error) {
	pass, err := dbq.New(s.db).MemberPassRotate(ctx, dbq.MemberPassRotateParams{UserID: rpc.CallerFrom(ctx).ID, UpdatedAt: now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("You do not have a member profile yet.")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.MemberServiceRotatePassResponse{PassCode: pass}), nil
}

// CheckStatus is whether the caller's membership is paid and unexpired, kept for
// 30 seconds. A profile with no payment and a row whose year ran out both answer
// false, the same rule the portal context uses.
func (s *Service) CheckStatus(ctx context.Context, _ *connect.Request[queryv1.MemberServiceCheckStatusRequest]) (*connect.Response[queryv1.MemberServiceCheckStatusResponse], error) {
	id := rpc.CallerFrom(ctx).ID
	status, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "member:status:"+id, 30*time.Second, func(ctx context.Context) (*queryv1.MemberServiceCheckStatusResponse, error) {
		m, err := dbq.New(s.db).MemberProfileGet(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return &queryv1.MemberServiceCheckStatusResponse{}, nil
		}
		if err != nil {
			return nil, err
		}
		at := now()
		r := &queryv1.MemberServiceCheckStatusResponse{MemberType: &m.MemberType, RenewalCount: m.RenewalCount}
		if m.MembershipEndDate != nil {
			expires := jstime.Millis(*m.MembershipEndDate)
			days := int32(math.Ceil(float64(expires.UnixMilli()-at.UnixMilli()) / dayMillis))
			r.ExpiresAt, r.DaysRemaining = ts(expires), &days
			r.IsActive = m.IsActive && expires.After(at)
			// Ran out, not revoked: a row switched off with its term still running is a
			// staff action.
			r.HasLapsed = !r.IsActive && !expires.After(at)
		}
		r.IsMember = r.IsActive
		return r, nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(status), nil
}

// AdminSearch finds people by what staff typed, matched literally: a pasted % or _
// is not a wildcard.
func (s *Service) AdminSearch(ctx context.Context, req *connect.Request[queryv1.MemberServiceAdminSearchRequest]) (*connect.Response[queryv1.MemberServiceAdminSearchResponse], error) {
	var f initiative.Form
	query := f.Text("query", req.Msg.Query, 1, 200, "")
	if err := f.Err(); err != nil {
		return nil, err
	}
	// Searching by address confirms that an account exists, which a read-only QA
	// account has no need to do.
	if auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role) {
		return nil, rpc.Refuse(connect.CodePermissionDenied, "Admin access required")
	}
	pattern := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query) + "%"
	rows, err := dbq.New(s.db).MemberAdminSearch(ctx, dbq.MemberAdminSearchParams{Pattern: pattern, RowLimit: cmp.Or(deref(req.Msg.Limit), 20)})
	if err != nil {
		return nil, err
	}
	at := now()
	results := make([]*queryv1.MemberServiceSearchResult, len(rows))
	for i, r := range rows {
		results[i] = &queryv1.MemberServiceSearchResult{
			UserId: r.UserID, Name: r.Name, Email: r.Email, MemberId: r.MemberID, FirstName: r.FirstName, LastName: r.LastName,
			IsActive: r.IsActive, MembershipEndDate: tsOpt(r.MembershipEndDate), MemberType: r.MemberType,
			RenewalCount: r.RenewalCount, BootcampMember: r.BootcampMember,
			// Paid and unexpired, as CheckStatus and the portal context read it.
			IsCurrentMember: deref(r.IsActive) && r.MembershipEndDate != nil && jstime.Millis(*r.MembershipEndDate).After(at),
		}
	}
	return connect.NewResponse(&queryv1.MemberServiceAdminSearchResponse{Items: results}), nil
}

// AdminHistory is one person's last 100 membership changes, newest first. A person
// with no member row has none.
func (s *Service) AdminHistory(ctx context.Context, req *connect.Request[queryv1.MemberServiceAdminHistoryRequest]) (*connect.Response[queryv1.MemberServiceAdminHistoryResponse], error) {
	q := dbq.New(s.db)
	memberID, err := q.MemberIDByUser(ctx, req.Msg.UserId)
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewResponse(&queryv1.MemberServiceAdminHistoryResponse{}), nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := q.MemberHistoryList(ctx, dbq.MemberHistoryListParams{MemberID: memberID, Limit: 100})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.MemberServiceAdminHistoryResponse{Items: historyOf(rows)}), nil
}

// AdminGrant adds months to a membership, from the end of the term that is left,
// or takes them off. The term and its history row are one transaction behind a
// lock on the member row: separate writes left a changed term with no record of
// why, and two staff extending one person both measured from the same end date and
// lost a grant.
func (s *Service) AdminGrant(ctx context.Context, req *connect.Request[queryv1.MemberServiceAdminGrantRequest]) (*connect.Response[queryv1.MemberServiceAdminGrantResponse], error) {
	m, actor := req.Msg, rpc.CallerFrom(ctx).ID
	var f initiative.Form
	note := f.Text("note", m.Note, 1, 500, "")
	if err := f.Err(); err != nil {
		return nil, err
	}
	user, err := dbq.New(s.db).UserEmailName(ctx, m.UserId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("User not found")
	}
	if err != nil {
		return nil, err
	}
	notes := "Admin: " + note

	var termEnd time.Time
	var active bool
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		locked, err := q.MemberForUpdate(ctx, m.UserId)
		missing := errors.Is(err, pgx.ErrNoRows)
		if err != nil && !missing {
			return err
		}
		at := now()
		// Extending measures from the end of the current term, so a comp added
		// mid-year is a year on top rather than a year from today.
		base := at
		if !missing && locked.MembershipEndDate != nil && jstime.Millis(*locked.MembershipEndDate).After(at) {
			base = jstime.Millis(*locked.MembershipEndDate)
		}
		// Months roll over a short month forward, as Date.setMonth does.
		termEnd = base.AddDate(0, int(m.Months), 0)

		if !missing {
			// Removing months can leave the term in the past; the row then reads as
			// lapsed rather than pretending to be active.
			active = termEnd.After(at)
			action := "cancelled"
			if m.Months > 0 {
				action = "renewed"
			}
			err := q.MemberAdminTermSet(ctx, dbq.MemberAdminTermSetParams{ID: locked.ID, IsActive: active, MembershipEndDate: termEnd, UpdatedAt: at})
			if err != nil {
				return err
			}
			// A term cut short to nothing takes the bootcamp add-on with it.
			if !active {
				if err := q.MemberClearBootcamp(ctx, dbq.MemberClearBootcampParams{ID: locked.ID, UpdatedAt: at}); err != nil {
					return err
				}
			}
			return q.MemberAdminHistoryInsert(ctx, dbq.MemberAdminHistoryInsertParams{MemberID: locked.ID, Action: action, StartDate: base, EndDate: &termEnd, Notes: &notes})
		}

		if m.Months < 0 {
			return badRequest("That person has no membership to shorten.")
		}
		first, last := membership.SplitName(deref(user.Name))
		id, err := q.InsertMember(ctx, dbq.InsertMemberParams{
			UserID: m.UserId, FirstName: first, LastName: last, MembershipStartDate: at, MembershipEndDate: &termEnd,
		})
		if err != nil {
			return err
		}
		active = true
		return q.MemberAdminHistoryInsert(ctx, dbq.MemberAdminHistoryInsertParams{MemberID: id, Action: "joined", StartDate: at, EndDate: &termEnd, Notes: &notes})
	})
	if err != nil {
		return nil, err
	}
	portalctx.ClearMembershipCaches(rpc.CacheFrom(ctx), m.UserId)
	// After the writes, never inside the transaction: a failed audit insert would
	// abort it and turn COMMIT into a silent ROLLBACK. Handing out a paid
	// membership for nothing is exactly what somebody may later need to account for.
	s.audit.Record(context.WithoutCancel(ctx), audit.Entry{
		UserID: actor, Action: "member.adminGrant", ResourceID: m.UserId, Severity: dbq.SecuritySeverityCritical,
		Metadata: map[string]any{"months": m.Months, "note": note},
	})
	return connect.NewResponse(&queryv1.MemberServiceAdminGrantResponse{MembershipEndDate: ts(termEnd), IsActive: active}), nil
}

// AdminRevoke ends a membership now. The row and its history stay: deleting the
// member would take the record of every year they were one, and this is usually a
// correction rather than a denial that the person existed.
func (s *Service) AdminRevoke(ctx context.Context, req *connect.Request[queryv1.MemberServiceAdminRevokeRequest]) (*connect.Response[queryv1.MemberServiceAdminRevokeResponse], error) {
	m, actor := req.Msg, rpc.CallerFrom(ctx).ID
	var f initiative.Form
	note := f.Text("note", m.Note, 1, 500, "")
	if err := f.Err(); err != nil {
		return nil, err
	}
	notes := "Admin: " + note
	// The end and its history row are one transaction, so a membership cannot be
	// ended with no record of why.
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		locked, err := q.MemberForUpdate(ctx, m.UserId)
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("That person has no membership.")
		}
		if err != nil {
			return err
		}
		at := now()
		if err := q.MemberAdminEnd(ctx, dbq.MemberAdminEndParams{ID: locked.ID, At: at}); err != nil {
			return err
		}
		return q.MemberAdminHistoryInsert(ctx, dbq.MemberAdminHistoryInsertParams{
			MemberID: locked.ID, Action: "cancelled", StartDate: locked.MembershipStartDate, EndDate: &at, Notes: &notes,
		})
	})
	if err != nil {
		return nil, err
	}
	portalctx.ClearMembershipCaches(rpc.CacheFrom(ctx), m.UserId)
	s.audit.Record(context.WithoutCancel(ctx), audit.Entry{
		UserID: actor, Action: "member.adminRevoke", ResourceID: m.UserId, Severity: dbq.SecuritySeverityCritical,
		Metadata: map[string]any{"note": note},
	})
	return connect.NewResponse(&queryv1.MemberServiceAdminRevokeResponse{Success: true}), nil
}
