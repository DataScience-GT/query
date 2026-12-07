// Package status serves query.v1.StatusService.
package status

import (
	"context"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	domain "github.com/DataScience-GT/query/sites/backend/internal/status"
)

// Service is query.v1.StatusService.
type Service struct{ r *domain.Reader }

// New reads through db.
func New(db dbq.DBTX) *Service { return &Service{r: domain.NewReader(db)} }

// Summary is the live database check and the uptime history. The database being
// down is an answer, not an error.
func (s *Service) Summary(ctx context.Context, _ *connect.Request[queryv1.StatusServiceSummaryRequest]) (*connect.Response[queryv1.StatusServiceSummaryResponse], error) {
	sum := s.r.Summary(ctx)
	res := &queryv1.StatusServiceSummaryResponse{
		GeneratedAt: timestamppb.New(jstime.Millis(sum.GeneratedAt)),
		Live: &queryv1.StatusServiceLive{
			DbOk:      sum.Live.DBOK,
			DbMs:      sum.Live.DBMs,
			CheckedAt: timestamppb.New(jstime.Millis(sum.Live.CheckedAt)),
		},
		HistoryOk: sum.HistoryOK,
		Hours:     make([]*queryv1.StatusServiceBucket, len(sum.Hours)),
		Days:      make([]*queryv1.StatusServiceDay, len(sum.Days)),
	}
	for i, b := range sum.Hours {
		res.Hours[i] = &queryv1.StatusServiceBucket{
			Start:    timestamppb.New(b.Start),
			Requests: b.Requests,
			Errors:   b.Errors,
			P95Ms:    b.P95Ms,
			P99Ms:    b.P99Ms,
			DbOk:     b.DBOK,
			DbMs:     b.DBMs,
		}
	}
	for i, d := range sum.Days {
		res.Days[i] = &queryv1.StatusServiceDay{
			Day:             d.Day,
			Requests:        d.Requests,
			Errors:          d.Errors,
			WorstP95Ms:      d.WorstP95Ms,
			WorstP99Ms:      d.WorstP99Ms,
			MinutesWithData: d.MinutesWithData,
			MinutesDbDown:   d.MinutesDBDown,
			MinutesUp:       d.MinutesUp,
		}
	}
	return connect.NewResponse(res), nil
}
