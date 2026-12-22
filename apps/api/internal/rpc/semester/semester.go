// Package semester serves query.v1.SemesterService: what staff need to get the
// next semester ready. The semester itself changes on its own dates, see
// membership.CurrentTerm.
package semester

import (
	"context"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
)

// Service is query.v1.SemesterService.
type Service struct {
	q     *dbq.Queries
	audit *audit.Recorder
	// Now is the clock. A test sets it; New leaves time.Now.
	Now func() time.Time
}

// New reads and writes through db, and records each copy with recorder.
func New(db dbq.DBTX, recorder *audit.Recorder) *Service {
	return &Service{q: dbq.New(db), audit: recorder, Now: time.Now}
}

// Get is the semester running, the one after it, and what is ready for each.
func (s *Service) Get(ctx context.Context, _ *connect.Request[queryv1.SemesterServiceGetRequest]) (*connect.Response[queryv1.SemesterServiceGetResponse], error) {
	terms, err := s.q.WorkshopTerms(ctx)
	if err != nil {
		return nil, err
	}
	current := membership.CurrentTerm(s.Now())
	out := &queryv1.SemesterServiceGetResponse{}
	if out.Current, err = s.semester(ctx, current, terms); err != nil {
		return nil, err
	}
	if out.Next, err = s.semester(ctx, membership.NextTerm(current), terms); err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}

// semester is what term has so far: for a spring, what the fall it replays has.
// terms are those with workshops.
func (s *Service) semester(ctx context.Context, term string, terms []string) (*queryv1.SemesterServiceSemester, error) {
	material := membership.MaterialTerm(term)
	n, err := s.q.SemesterCounts(ctx, material)
	if err != nil {
		return nil, err
	}
	out := &queryv1.SemesterServiceSemester{
		Term: term, StartsAt: rpc.TS(membership.TermStart(term)), MaterialTerm: material,
		Workshops: n.Workshops, WorkshopsPublished: n.WorkshopsPublished, SessionsDated: n.SessionsDated, Recordings: n.Recordings,
	}
	// Spring copies nothing.
	if from := copySource(terms, term); material == term && from != "" {
		out.CopyFrom = &from
	}
	return out, nil
}

// copySource is the newest of terms before term, or "" when there is none.
func copySource(terms []string, term string) string {
	var from string
	for _, t := range terms {
		if membership.CompareTerms(t, term) < 0 && (from == "" || membership.CompareTerms(t, from) > 0) {
			from = t
		}
	}
	return from
}

// CopyBootcamp gives the running or the next fall the weeks and titles of the
// newest earlier semester, as drafts.
func (s *Service) CopyBootcamp(ctx context.Context, req *connect.Request[queryv1.SemesterServiceCopyBootcampRequest]) (*connect.Response[queryv1.SemesterServiceCopyBootcampResponse], error) {
	term := req.Msg.Term
	current := membership.CurrentTerm(s.Now())
	if term != current && term != membership.NextTerm(current) {
		return nil, rpc.BadRequest("Only the running or the next semester can be copied into.")
	}
	if fall := membership.MaterialTerm(term); fall != term {
		return nil, rpc.PreconditionFailed("Spring uses the recordings of " + membership.TermLabel(fall) + ". Add the week there.")
	}
	terms, err := s.q.WorkshopTerms(ctx)
	if err != nil {
		return nil, err
	}
	from := copySource(terms, term)
	if from == "" {
		return nil, rpc.PreconditionFailed("No earlier bootcamp to copy.")
	}
	copied, err := s.q.CopyWorkshops(ctx, dbq.CopyWorkshopsParams{ToTerm: term, FromTerm: from})
	if err != nil {
		return nil, err
	}
	s.audit.Record(context.WithoutCancel(ctx), audit.Entry{
		UserID: rpc.CallerFrom(ctx).ID, Action: "semester.copyBootcamp", ResourceID: term,
		Metadata: map[string]any{"from": from, "copied": copied},
	})
	return connect.NewResponse(&queryv1.SemesterServiceCopyBootcampResponse{Copied: rpc.N32(copied), FromTerm: from}), nil
}
