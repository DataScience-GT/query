// Package points serves query.v1.PointsService: the hackathon points ledger, the
// store and a hacker's own points. The rules live in internal/points.
package points

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/audit"
	"github.com/DataScience-GT/query/sites/backend/internal/checkin"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	domain "github.com/DataScience-GT/query/sites/backend/internal/points"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
)

// Service is query.v1.PointsService. Every method of the store that scanners may
// call asks desk first, so a volunteer an organizer has not checked in is held
// out. Staff actions are recorded through rec once they have committed.
type Service struct {
	db   initiative.DB
	desk *checkin.Desk
	rec  *audit.Recorder
}

// New reads and writes through db.
func New(db initiative.DB, desk *checkin.Desk, rec *audit.Recorder) *Service {
	return &Service{db: db, desk: desk, rec: rec}
}

func refuse(code connect.Code, message string) *connect.Error { return rpc.Refuse(code, message) }

func notFound(message string) *connect.Error { return refuse(connect.CodeNotFound, message) }

func conflict(message string) *connect.Error { return refuse(connect.CodeAlreadyExists, message) }

func preconditionFailed(message string) *connect.Error {
	return refuse(connect.CodeFailedPrecondition, message)
}

func forbidden(message string) *connect.Error { return refuse(connect.CodePermissionDenied, message) }

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsOpt(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// now is the instant a write stamps, as a JavaScript Date held it.
func now() time.Time { return jstime.Millis(time.Now()) }

// record writes an audit row for a change that has committed. A person closing
// the tab must not lose it.
func (s *Service) record(ctx context.Context, e audit.Entry) {
	s.rec.Record(context.WithoutCancel(ctx), e)
}

// count is a length or a rank as the wire's int32, which an edition's people are
// far below.
func count(n int) int32 { return int32(n) } //nolint:gosec // G115: see above.

// blankIsNil is what `value || null` made of an optional string.
func blankIsNil(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

func balanceOf(b domain.Balance) *queryv1.PointsServiceBalance {
	return &queryv1.PointsServiceBalance{Earned: b.Earned, Spent: b.Spent, Available: b.Available}
}

// fullName is the whole name staff screens show, or the email when there is none.
func fullName(first, last, account *string, email string) string {
	return domain.FullName(domain.PersonName(first, last, account), email)
}

// hackathonKey is the cached row of a hackathon, which getById serves from cache.
func hackathonKey(hackathonID string) string { return "hackathon:" + hackathonID }

// eventsKey is the cached public schedule of a hackathon.
func eventsKey(hackathonID string) string { return hackathonKey(hackathonID) + ":events" }

// readLedger is domain.ReadLedger with its three reads in flight together, as the
// TypeScript ran them: one round trip on the page a hacker polls, not three.
func (s *Service) readLedger(ctx context.Context, participantID string) (*domain.Ledger, error) {
	q := dbq.New(s.db)
	var l domain.Ledger
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { l.Attendance, err = q.LedgerAttendance(gctx, participantID); return })
	g.Go(func() (err error) { l.Adjustments, err = q.LedgerAdjustments(gctx, participantID); return })
	g.Go(func() (err error) { l.Purchases, err = q.LedgerPurchases(gctx, &participantID); return })
	if err := g.Wait(); err != nil {
		return nil, err
	}
	var t domain.Totals
	for _, r := range l.Attendance {
		// A null award predates points and is 0.
		if r.PointsAwarded != nil {
			t.Awarded += *r.PointsAwarded
		}
	}
	for _, r := range l.Adjustments {
		t.Adjusted += r.Delta
	}
	for _, r := range l.Purchases {
		if r.VoidedAt == nil {
			t.Spent += r.Total
		}
	}
	l.Balance = domain.BalanceOf(t)
	return &l, nil
}
