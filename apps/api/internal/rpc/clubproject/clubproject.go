// Package clubproject serves query.v1.ClubProjectService: the project roster the
// website lists, and the switch that opens a semester's projects.
package clubproject

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Season is the semester projects are being prepared for at now, and whether an
// admin has opened it. The portal asks before it offers anything to join.
func Season(ctx context.Context, q *dbq.Queries, now time.Time) (term string, open bool, err error) {
	term = membership.ProjectsTerm(now)
	open, err = q.ClubProjectSeasonOpen(ctx, term)
	return term, open, err
}

// Listed reports whether the website lists a published card with this semester
// label while season is the one being prepared and opened are the semesters that
// are open. A card naming none is always listed. One naming a semester waits for
// that semester to be opened, so the clock moving on publishes nothing, and it
// waits too while the semester is later than season.
func Listed(label *string, season string, opened []string) bool {
	term, ok := membership.ParseTermLabel(ptr.Deref(label))
	return !ok || (membership.CompareTerms(term, season) <= 0 && slices.Contains(opened, term))
}

// Service is query.v1.ClubProjectService.
type Service struct {
	q     *dbq.Queries
	audit *audit.Recorder
	// Now is the clock. A test sets it; New leaves time.Now.
	Now func() time.Time
}

// New reads and writes through db, and records each change with recorder.
func New(db dbq.DBTX, recorder *audit.Recorder) *Service {
	return &Service{q: dbq.New(db), audit: recorder, Now: time.Now}
}

// List is every project and the semester being prepared.
func (s *Service) List(ctx context.Context, _ *connect.Request[queryv1.ClubProjectServiceListRequest]) (*connect.Response[queryv1.ClubProjectServiceListResponse], error) {
	term := membership.ProjectsTerm(s.Now())
	opened, err := s.q.ClubProjectOpenedTerms(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ClubProjectList(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.ClubProjectServiceProject, len(rows))
	for i, r := range rows {
		items[i] = &queryv1.ClubProjectServiceProject{
			Id: r.ID, Name: r.Name, Status: r.Status, LeadName: r.LeadName, Summary: r.Summary, Tech: r.Tech,
			RepoUrl: r.RepoUrl, JoinUrl: r.JoinUrl, CapacityNote: r.CapacityNote, Term: r.Term,
			SortOrder: r.SortOrder, IsPublished: r.IsPublished,
			Listed: r.IsPublished && Listed(r.Term, term, opened),
		}
	}
	return connect.NewResponse(&queryv1.ClubProjectServiceListResponse{Term: term, Open: slices.Contains(opened, term), Items: items}), nil
}

// SetOpen opens or closes the semester being prepared, and no other, so a page
// left open across the change of semester cannot act on the wrong one.
func (s *Service) SetOpen(ctx context.Context, req *connect.Request[queryv1.ClubProjectServiceSetOpenRequest]) (*connect.Response[queryv1.ClubProjectServiceSetOpenResponse], error) {
	m, c := req.Msg, rpc.CallerFrom(ctx)
	if m.Term != membership.ProjectsTerm(s.Now()) {
		return nil, rpc.PreconditionFailed("That semester is no longer the one being prepared. Reload the page.")
	}
	var err error
	if m.Open {
		err = s.q.ClubProjectSeasonOpenInsert(ctx, dbq.ClubProjectSeasonOpenInsertParams{Term: m.Term, OpenedByID: &c.ID})
	} else {
		err = s.q.ClubProjectSeasonClose(ctx, m.Term)
	}
	if err != nil {
		return nil, err
	}
	s.audit.Record(context.WithoutCancel(ctx), audit.Entry{
		UserID: c.ID, Action: "clubProject.setOpen", ResourceID: m.Term,
		Metadata: map[string]any{"open": m.Open},
	})
	return connect.NewResponse(&queryv1.ClubProjectServiceSetOpenResponse{Term: m.Term, Open: m.Open}), nil
}

// Save creates a project, or replaces the fields of one.
func (s *Service) Save(ctx context.Context, req *connect.Request[queryv1.ClubProjectServiceSaveRequest]) (*connect.Response[queryv1.ClubProjectServiceSaveResponse], error) {
	in, err := checkProject(req.Msg)
	if err != nil {
		return nil, err
	}
	// The schema refuses an empty id, so "" is only an id left out.
	id := req.Msg.GetId()
	created := id == ""
	if created {
		id, err = s.q.ClubProjectInsert(ctx, in)
		if db.IsUniqueViolation(err) {
			return nil, rpc.Conflict("A project with that name exists.")
		}
		if err != nil {
			return nil, err
		}
	} else {
		n, err := s.q.ClubProjectUpdate(ctx, dbq.ClubProjectUpdateParams{
			ID: id, Name: in.Name, Status: in.Status, LeadName: in.LeadName, Summary: in.Summary, Tech: in.Tech,
			RepoUrl: in.RepoUrl, JoinUrl: in.JoinUrl, CapacityNote: in.CapacityNote, Term: in.Term,
			SortOrder: in.SortOrder, IsPublished: in.IsPublished, UpdatedAt: rpc.Now(),
		})
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, rpc.NotFound("Project not found")
		}
	}
	s.audit.Record(context.WithoutCancel(ctx), audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "clubProject.save", ResourceID: id,
		Metadata: map[string]any{
			"name": in.Name, "created": created, "is_published": in.IsPublished, "term": in.Term,
			"status": in.Status, "repo_url": in.RepoUrl, "join_url": in.JoinUrl,
		},
	})
	return connect.NewResponse(&queryv1.ClubProjectServiceSaveResponse{Id: id}), nil
}

var slugRuns = regexp.MustCompile(`[^a-z0-9]+`)

// checkProject is the request as the row it asks for, trimmed, with a blank
// optional field as NULL, or every rule it breaks. initiative.Form does the same
// for that package, which imports this one. The slug is only used on create.
func checkProject(m *queryv1.ClubProjectServiceSaveRequest) (dbq.ClubProjectInsertParams, error) {
	var bad []rpc.Violation
	violate := func(field, message string) {
		bad = append(bad, rpc.Violation{Field: field, Message: message})
	}
	text := func(field, value string, min, max int) string {
		value = jstext.Trim(value)
		switch n := jstext.UTF16Len(value); {
		case n < min:
			violate(field, fmt.Sprintf("value length must be at least %d characters", min))
		case n > max:
			violate(field, fmt.Sprintf("value length must be at most %d characters", max))
		}
		return value
	}
	optional := func(field string, value *string, max int) *string {
		if value == nil || jstext.Trim(*value) == "" {
			return nil
		}
		trimmed := text(field, *value, 0, max)
		return &trimmed
	}
	// The website renders these as links, so nothing but https goes in.
	link := func(field string, value *string) *string {
		address := optional(field, value, 500)
		if address == nil {
			return nil
		}
		if u, err := url.Parse(*address); err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			violate(field, "Use an https:// link.")
		}
		return address
	}

	out := dbq.ClubProjectInsertParams{
		Name:         text("name", m.Name, 1, 120),
		Status:       m.Status,
		LeadName:     optional("lead_name", m.LeadName, 120),
		Summary:      text("summary", m.Summary, 1, 600),
		Tech:         make([]string, 0, len(m.Tech)), // the column is NOT NULL
		RepoUrl:      link("repo_url", m.RepoUrl),
		JoinUrl:      link("join_url", m.JoinUrl),
		CapacityNote: optional("capacity_note", m.CapacityNote, 120),
		Term:         optional("term", m.Term, 20),
		SortOrder:    m.SortOrder,
		IsPublished:  m.IsPublished,
	}
	for _, t := range m.Tech {
		out.Tech = append(out.Tech, text("tech", t, 1, 40))
	}
	// A term the listing cannot read would show whatever the semester's state.
	if out.Term != nil {
		if _, ok := membership.ParseTermLabel(*out.Term); !ok {
			violate("term", "Write the semester like Spring 2027.")
		}
	}
	out.Slug = strings.Trim(slugRuns.ReplaceAllString(strings.ToLower(out.Name), "-"), "-")
	if m.Id == nil && out.Slug == "" && out.Name != "" {
		violate("name", "Use at least one letter or number.")
	}
	if len(bad) > 0 {
		return dbq.ClubProjectInsertParams{}, rpc.Invalid(bad...)
	}
	return out, nil
}
