// Package bootcamp serves query.v1.BootcampService, and the ZIP files of the
// workshops under /files/bootcamp (see Files). Sessions are club events and
// attendance is their check-ins; a workshop row holds only the material officers
// publish beside them.
package bootcamp

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/jstime"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/portalctx"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/clubevent"
)

// Service is query.v1.BootcampService.
type Service struct {
	db membership.DB
	q  *dbq.Queries
	// Now is the clock. A test sets it; New leaves time.Now.
	Now func() time.Time
}

// New reads and writes through db, which is the pool.
func New(db membership.DB) *Service { return &Service{db: db, q: dbq.New(db), Now: time.Now} }

func workshopMessage(w dbq.BootcampWorkshop) *queryv1.BootcampServiceWorkshop {
	return &queryv1.BootcampServiceWorkshop{
		Id: w.ID, Term: w.Term, Week: w.Week, Title: w.Title,
		MaterialsKey: w.MaterialsKey, MaterialsFileName: w.MaterialsFileName, MaterialsSizeBytes: w.MaterialsSizeBytes,
		SolutionKey: w.SolutionKey, SolutionFileName: w.SolutionFileName, SolutionSizeBytes: w.SolutionSizeBytes,
		RecordingUrl: w.RecordingUrl, IsPublished: w.IsPublished,
		CreatedAt: rpc.TS(w.CreatedAt), UpdatedAt: rpc.TS(w.UpdatedAt),
	}
}

func workshopMessages(rows []dbq.WorkshopsForTermRow) []*queryv1.BootcampServiceWorkshop {
	items := make([]*queryv1.BootcampServiceWorkshop, len(rows))
	for i, r := range rows {
		items[i] = workshopMessage(r.BootcampWorkshop)
		items[i].Location = r.SessionLocation
		if r.SessionDate != nil {
			items[i].EventDate = rpc.TS(*r.SessionDate)
		}
	}
	return items
}

// springWeek is a fall workshop as a spring cohort gets it. It never carries the
// fall session's date and room, and until it opens it carries nothing but which
// week it is and what it is called.
func springWeek(spring string, w dbq.BootcampWorkshop, now time.Time) *queryv1.BootcampServiceWorkshop {
	opens := membership.WeekOpens(spring, w.Week)
	item := &queryv1.BootcampServiceWorkshop{Id: w.ID, Term: w.Term, Week: w.Week, Title: w.Title}
	if !now.Before(opens) {
		item = workshopMessage(w)
	}
	item.OpensAt = rpc.TS(opens)
	return item
}

// memberTerm is the bootcamp term the user added, or nil when they added none.
func (s *Service) memberTerm(ctx context.Context, userID string) (*string, error) {
	term, err := s.q.MemberBootcampTerm(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return term, err
}

// MyProgress is the caller's own weeks. Not being enrolled reports enrolled =
// false rather than failing: it is the state the page offers the bootcamp from.
func (s *Service) MyProgress(ctx context.Context, _ *connect.Request[queryv1.BootcampServiceMyProgressRequest]) (*connect.Response[queryv1.BootcampServiceMyProgressResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	now := s.Now()
	term := membership.CurrentTerm(now)
	added, err := s.memberTerm(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := &queryv1.BootcampServiceMyProgressResponse{Term: term}
	if added == nil || *added != term {
		return connect.NewResponse(out), nil
	}
	out.Enrolled = true

	sessions, err := s.q.BootcampSessions(ctx, &term)
	if err != nil {
		return nil, err
	}
	attended := map[string]bool{}
	if len(sessions) > 0 {
		ids := make([]string, len(sessions))
		for i, session := range sessions {
			ids[i] = session.ID
		}
		mine, err := s.q.UserCheckInsAmong(ctx, dbq.UserCheckInsAmongParams{UserID: userID, EventIds: ids})
		if err != nil {
			return nil, err
		}
		for _, id := range mine {
			attended[id] = true
		}
	}
	for _, session := range sessions {
		// Missed and not-yet-taught look identical in the data; only the clock
		// separates them.
		past := !session.EventDate.After(now)
		out.Sessions = append(out.Sessions, &queryv1.BootcampServiceProgressSession{
			Id: session.ID, Week: session.Week, Title: session.Title, Description: session.Description,
			Location: session.Location, EventDate: rpc.TS(session.EventDate), CheckInEnabled: session.CheckInEnabled,
			Attended: attended[session.ID], Past: past,
		})
		if past {
			out.Held++
		}
	}
	out.Attended = int32(len(attended)) //nolint:gosec // A bootcamp has a few dozen sessions.
	return connect.NewResponse(out), nil
}

// SetEnrolled adds this semester's bootcamp to the caller's membership, or takes
// it off.
func (s *Service) SetEnrolled(ctx context.Context, req *connect.Request[queryv1.BootcampServiceSetEnrolledRequest]) (*connect.Response[queryv1.BootcampServiceSetEnrolledResponse], error) {
	userID := rpc.CallerFrom(ctx).ID
	term, err := membership.SetBootcamp(ctx, s.db, userID, req.Msg.Enrolled, s.Now())
	if errors.Is(err, membership.ErrNotActive) {
		return nil, rpc.Forbidden("Join the club first. It is free.")
	}
	if errors.Is(err, membership.ErrHasEveryWeek) {
		return nil, rpc.PreconditionFailed(fmt.Sprintf("You already have every %s week.", membership.TermLabel(membership.MaterialTerm(term))))
	}
	if err != nil {
		return nil, err
	}
	portalctx.ClearMembershipCaches(rpc.CacheFrom(ctx), userID)
	return connect.NewResponse(&queryv1.BootcampServiceSetEnrolledResponse{Enrolled: req.Msg.Enrolled, Term: term}), nil
}

// Workshops is the published material of the caller's own cohort, not the
// current one: whoever added the fall bootcamp keeps its material in January.
// A spring cohort also gets the weeks of the fall before, one more opening each
// week. Not being enrolled is ordinary page state, not an authorization error.
func (s *Service) Workshops(ctx context.Context, _ *connect.Request[queryv1.BootcampServiceWorkshopsRequest]) (*connect.Response[queryv1.BootcampServiceWorkshopsResponse], error) {
	term, err := s.memberTerm(ctx, rpc.CallerFrom(ctx).ID)
	if err != nil {
		return nil, err
	}
	out := &queryv1.BootcampServiceWorkshopsResponse{}
	if term == nil || *term == "" {
		return connect.NewResponse(out), nil
	}
	rows, err := s.q.WorkshopsForTerm(ctx, dbq.WorkshopsForTermParams{Term: *term, PublishedOnly: true})
	if err != nil {
		return nil, err
	}
	out.Items = workshopMessages(rows)
	if fall := membership.MaterialTerm(*term); fall != *term {
		weeks, err := s.q.WorkshopsForTerm(ctx, dbq.WorkshopsForTermParams{Term: fall, PublishedOnly: true})
		if err != nil {
			return nil, err
		}
		now := s.Now()
		for _, w := range weeks {
			out.Items = append(out.Items, springWeek(*term, w.BootcampWorkshop, now))
		}
	}
	return connect.NewResponse(out), nil
}

// termOf is the term a staff read names, trimmed, or the current one. Staff can
// inspect drafts and past terms while preparing or correcting a cohort, so unlike
// a member read this does not force the current term.
func (s *Service) termOf(requested string) (string, error) {
	term := jstext.Trim(requested)
	if jstext.UTF16Len(term) > 20 {
		return "", rpc.Invalid(rpc.Violation{Field: "term", Message: "value length must be at most 20 characters"})
	}
	return cmp.Or(term, membership.CurrentTerm(s.Now())), nil
}

// AdminWorkshops is every workshop of a term, drafts included.
func (s *Service) AdminWorkshops(ctx context.Context, req *connect.Request[queryv1.BootcampServiceAdminWorkshopsRequest]) (*connect.Response[queryv1.BootcampServiceAdminWorkshopsResponse], error) {
	term, err := s.termOf(req.Msg.GetTerm())
	if err != nil {
		return nil, err
	}
	rows, err := s.q.WorkshopsForTerm(ctx, dbq.WorkshopsForTermParams{Term: term})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.BootcampServiceAdminWorkshopsResponse{Items: workshopMessages(rows)}), nil
}

// termPattern is the shape CurrentTerm emits. Anything else is a typo rather
// than a semester, worth rejecting before it reaches a unique index.
var termPattern = regexp.MustCompile(`^\d{4}-(spring|fall)$`)

// checkTitle is z.string().trim().min(1).max(200).
func checkTitle(raw string) (string, []rpc.Violation) {
	title := jstext.Trim(raw)
	switch n := jstext.UTF16Len(title); {
	case n < 1:
		return title, []rpc.Violation{{Field: "title", Message: "value length must be at least 1 characters"}}
	case n > 200:
		return title, []rpc.Violation{{Field: "title", Message: "value length must be at most 200 characters"}}
	}
	return title, nil
}

// checkRecordingURL is the trimmed URL, and what is wrong with it. `new URL()`
// accepts executable and local schemes, so a recording takes a positive web
// allowlist instead of treating a URL parse as sufficient. A URL that does not
// parse draws both messages, as zod ran the scheme check regardless.
func checkRecordingURL(raw string) (string, []rpc.Violation) {
	url := jstext.Trim(raw)
	var bad []rpc.Violation
	add := func(message string) { bad = append(bad, rpc.Violation{Field: "recording_url", Message: message}) }
	if jstext.UTF16Len(url) > 2048 {
		add("value length must be at most 2048 characters")
	}
	protocol, ok := jstext.URLProtocol(url)
	if !ok {
		add("Invalid URL")
	}
	if !ok || (protocol != "http:" && protocol != "https:") {
		add("Recording URL must use http or https")
	}
	return url, bad
}

// CreateWorkshop files a workshop under a term. The screen can be filtered to
// another cohort, and stamping the live term regardless files the row under a
// bootcamp the officer is not looking at, where it vanishes on refresh and can
// collide with that term's existing week.
func (s *Service) CreateWorkshop(ctx context.Context, req *connect.Request[queryv1.BootcampServiceCreateWorkshopRequest]) (*connect.Response[queryv1.BootcampServiceCreateWorkshopResponse], error) {
	m := req.Msg
	title, bad := checkTitle(m.Title)
	p := dbq.CreateWorkshopParams{Week: m.Week, Title: title}
	if m.RecordingUrl != nil {
		url, more := checkRecordingURL(*m.RecordingUrl)
		p.RecordingUrl, bad = &url, append(bad, more...)
	}
	current := membership.CurrentTerm(s.Now())
	p.Term = current
	if m.Term != nil {
		p.Term = jstext.Trim(*m.Term)
		if !termPattern.MatchString(p.Term) {
			bad = append(bad, rpc.Violation{Field: "term", Message: "Term must look like 2026-fall"})
		}
	}
	if bad != nil {
		return nil, rpc.Invalid(bad...)
	}

	// Nothing is filed under a spring that is running or being prepared: it shows
	// the fall before, and a row of its own would skip the weekly opening.
	ahead := p.Term == current || p.Term == membership.NextTerm(current)
	if fall := membership.MaterialTerm(p.Term); ahead && fall != p.Term {
		return nil, rpc.PreconditionFailed(fmt.Sprintf("Spring uses the recordings of %s. Add the week there.", membership.TermLabel(fall)))
	}

	// Beside the running semester, the next, which staff prepare ahead, and the
	// fall a spring replays, a term is only writable if the bootcamp already ran
	// in it. Without this an admin-supplied string files material under a semester
	// nobody is enrolled in, which no screen would ever list again.
	if !ahead && p.Term != membership.MaterialTerm(current) {
		ran, err := s.q.BootcampRan(ctx, p.Term)
		if err != nil {
			return nil, err
		}
		if !ran {
			return nil, rpc.Refuse(connect.CodeInvalidArgument, fmt.Sprintf("No bootcamp ran in %s.", p.Term))
		}
	}
	created, err := s.q.CreateWorkshop(ctx, p)
	if db.IsUniqueViolation(err) {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, fmt.Sprintf("Week %d of this bootcamp already has workshop material. Edit that row instead.", m.Week))
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.BootcampServiceCreateWorkshopResponse{Workshop: workshopMessage(created)}), nil
}

// UpdateWorkshop changes a workshop's title or recording. A new title also
// renames the week's session, which pages and check-in read. Not its week: the
// session joins on (term, week), so moving a row would leave its session behind.
// Delete and recreate to renumber.
func (s *Service) UpdateWorkshop(ctx context.Context, req *connect.Request[queryv1.BootcampServiceUpdateWorkshopRequest]) (*connect.Response[queryv1.BootcampServiceUpdateWorkshopResponse], error) {
	m := req.Msg
	p := dbq.UpdateWorkshopParams{ID: m.WorkshopId, Now: rpc.Now()}
	var bad []rpc.Violation
	if m.Title != nil {
		var title string
		title, bad = checkTitle(*m.Title)
		p.Title = &title
	}
	if m.RecordingUrl != nil {
		p.SetRecordingUrl = true
		// An empty URL is no URL, and clears it.
		if *m.RecordingUrl != "" {
			url, more := checkRecordingURL(*m.RecordingUrl)
			p.RecordingUrl, bad = &url, append(bad, more...)
		}
	}
	if bad != nil {
		return nil, rpc.Invalid(bad...)
	}
	var updated dbq.BootcampWorkshop
	var renamed bool
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		old, err := q.WorkshopByID(ctx, m.WorkshopId)
		if err != nil {
			return err
		}
		if updated, err = q.UpdateWorkshop(ctx, p); err != nil {
			return err
		}
		if renamed = updated.Title != old.Title; !renamed {
			return nil
		}
		return q.RenameBootcampSession(ctx, dbq.RenameBootcampSessionParams{Title: updated.Title, UpdatedAt: p.Now, BootcampTerm: &updated.Term, BootcampWeek: &updated.Week})
	})
	if db.IsUniqueViolation(err) {
		return nil, rpc.Refuse(connect.CodeAlreadyExists, "Another workshop row already uses that week.")
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Workshop not found")
	}
	if err != nil {
		return nil, err
	}
	// The method only evicts bootcamp:*, and the event lists carry the title.
	if renamed {
		rpc.CacheFrom(ctx).DeletePattern("event*")
	}
	return connect.NewResponse(&queryv1.BootcampServiceUpdateWorkshopResponse{Workshop: workshopMessage(updated)}), nil
}

// UpsertSession saves the date and room of a workshop's session. It is called
// only when the officer changed the date or room, so saving a TBA workshop never
// touches an event. Term and week come from the row, not the clock, so editing a
// past cohort cannot reach the current one.
func (s *Service) UpsertSession(ctx context.Context, req *connect.Request[queryv1.BootcampServiceUpsertSessionRequest]) (*connect.Response[queryv1.BootcampServiceUpsertSessionResponse], error) {
	m := req.Msg
	var location *string
	if m.Location != nil {
		trimmed := jstext.Trim(*m.Location)
		if jstext.UTF16Len(trimmed) > 200 {
			return nil, rpc.Invalid(rpc.Violation{Field: "location", Message: "value length must be at most 200 characters"})
		}
		// An empty room is no room.
		if trimmed != "" {
			location = &trimmed
		}
	}
	workshop, err := s.q.WorkshopByID(ctx, m.WorkshopId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Workshop not found")
	}
	if err != nil {
		return nil, err
	}
	now := rpc.Now()

	if m.SessionDate == nil {
		// Clearing keeps the event, QR code, and check-ins; only its week is
		// removed so the workshop honestly returns to TBA. The term stays, or the
		// row would turn into a club event and appear on /events.
		detached, err := s.q.DetachBootcampSession(ctx, dbq.DetachBootcampSessionParams{BootcampWeek: &workshop.Week, BootcampTerm: &workshop.Term, UpdatedAt: now})
		if errors.Is(err, pgx.ErrNoRows) {
			return connect.NewResponse(&queryv1.BootcampServiceUpsertSessionResponse{}), nil
		}
		if err != nil {
			return nil, err
		}
		return connect.NewResponse(&queryv1.BootcampServiceUpsertSessionResponse{Session: clubevent.EventMessage(detached)}), nil
	}

	session, err := s.q.UpsertBootcampSession(ctx, dbq.UpsertBootcampSessionParams{
		Title: workshop.Title, Location: location, EventDate: jstime.Millis(m.SessionDate.AsTime()), CreatedByID: rpc.CallerFrom(ctx).ID,
		Week: &workshop.Week, Term: &workshop.Term, SetLocation: m.Location != nil, Now: now,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.BootcampServiceUpsertSessionResponse{Session: clubevent.EventMessage(session)}), nil
}

// SetPublished shows or hides a workshop's material. It stays apart from editing
// so uploads can finish before a row becomes visible, and an upload failure
// cannot accidentally expose it.
func (s *Service) SetPublished(ctx context.Context, req *connect.Request[queryv1.BootcampServiceSetPublishedRequest]) (*connect.Response[queryv1.BootcampServiceSetPublishedResponse], error) {
	updated, err := s.q.SetPublished(ctx, dbq.SetPublishedParams{ID: req.Msg.WorkshopId, IsPublished: req.Msg.IsPublished, UpdatedAt: rpc.Now()})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("Workshop not found")
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.BootcampServiceSetPublishedResponse{Workshop: workshopMessage(updated)}), nil
}

// Attendance is everybody enrolled in a term against every session. One method
// rather than roster, grid and stats: they read the same three tables. Counts come
// from the attendance rows, so corrections show.
func (s *Service) Attendance(ctx context.Context, req *connect.Request[queryv1.BootcampServiceAttendanceRequest]) (*connect.Response[queryv1.BootcampServiceAttendanceResponse], error) {
	term, err := s.termOf(req.Msg.GetTerm())
	if err != nil {
		return nil, err
	}
	// Attendance outlives its semester, so past terms stay reachable.
	var (
		sessions      []dbq.AdminBootcampSessionsRow
		roster        []dbq.BootcampRosterRow
		eventTerms    []*string
		workshopTerms []string
	)
	var g errgroup.Group
	g.Go(func() (err error) { sessions, err = s.q.AdminBootcampSessions(ctx, &term); return err })
	g.Go(func() (err error) { roster, err = s.q.BootcampRoster(ctx, &term); return err })
	g.Go(func() (err error) { eventTerms, err = s.q.EventBootcampTerms(ctx); return err })
	g.Go(func() (err error) { workshopTerms, err = s.q.WorkshopTerms(ctx); return err })
	if err := g.Wait(); err != nil {
		return nil, err
	}

	byUser := map[string]map[string]bool{}
	perSession := map[string]int32{}
	if len(sessions) > 0 {
		ids := make([]string, len(sessions))
		for i, session := range sessions {
			ids[i] = session.ID
		}
		checkIns, err := s.q.SessionCheckIns(ctx, ids)
		if err != nil {
			return nil, err
		}
		for _, c := range checkIns {
			if byUser[c.UserID] == nil {
				byUser[c.UserID] = map[string]bool{}
			}
			byUser[c.UserID][c.EventID] = true
			perSession[c.EventID]++
		}
	}

	now := s.Now()
	noQR := rpc.CallerFrom(ctx).Admin != nil && auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role)
	out := &queryv1.BootcampServiceAttendanceResponse{Term: term}
	var held, totalAttendances int32
	for _, session := range sessions {
		past := !session.EventDate.After(now)
		if past {
			held++
			totalAttendances += perSession[session.ID]
		}
		item := &queryv1.BootcampServiceAttendanceSession{
			Id: session.ID, Week: session.Week, Title: session.Title, Description: session.Description, Location: session.Location,
			EventDate: rpc.TS(session.EventDate), CheckInEnabled: session.CheckInEnabled, QrCode: session.QrCode,
			MaxCheckIns: session.MaxCheckIns, CurrentCheckIns: session.CurrentCheckIns, Attendance: perSession[session.ID], Past: past,
		}
		// The door QR checks anyone in from anywhere; a bug tester does not get it.
		if noQR {
			item.QrCode = ""
		}
		out.Sessions = append(out.Sessions, item)
	}
	for _, row := range roster {
		attended := &queryv1.BootcampServiceAttendanceMember{
			UserId: row.UserID, FirstName: row.FirstName, LastName: row.LastName, Email: row.Email, School: row.School,
			Name: jstext.Trim(row.FirstName + " " + row.LastName),
		}
		// noQR is a bug tester, who gets the grid without the addresses.
		if noQR {
			attended.Email = ""
		}
		for _, session := range sessions {
			if byUser[row.UserID][session.ID] {
				attended.AttendedEventIds = append(attended.AttendedEventIds, session.ID)
			}
		}
		attended.AttendedCount = int32(len(attended.AttendedEventIds)) //nolint:gosec // A bootcamp has a few dozen sessions.
		out.Members = append(out.Members, attended)
	}

	// A term with files but no event rows must still be selectable, and so must the
	// running and the next semester, and the fall a spring replays, before they
	// have either.
	current := membership.CurrentTerm(now)
	seen := map[string]bool{current: true, membership.NextTerm(current): true, membership.MaterialTerm(current): true}
	for _, t := range eventTerms {
		if t != nil {
			seen[*t] = true
		}
	}
	for _, t := range workshopTerms {
		seen[t] = true
	}
	out.Terms = slices.SortedFunc(maps.Keys(seen), func(a, b string) int { return cmp.Or(membership.CompareTerms(b, a), cmp.Compare(b, a)) })

	out.Stats = &queryv1.BootcampServiceAttendanceStats{
		Enrolled: int32(len(roster)), SessionsPlanned: int32(len(sessions)), SessionsHeld: held, //nolint:gosec // A bootcamp has hundreds of members at most.
	}
	if held > 0 {
		// Held only, or the average drops every time one is scheduled.
		out.Stats.AverageAttendance = math.Round(float64(totalAttendances)/float64(held)*10) / 10
	}
	return connect.NewResponse(out), nil
}
