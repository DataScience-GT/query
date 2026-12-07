package hackathonadmin

import (
	"context"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
)

// Analytics is the registration numbers of an edition. The database counts them: a
// version that loaded every participant row, essays included, to produce a handful
// of integers backed both the stat tiles and the analytics page.
func (s *Service) Analytics(ctx context.Context, req *connect.Request[queryv1.HackathonAdminServiceAnalyticsRequest]) (*connect.Response[queryv1.HackathonAdminServiceAnalyticsResponse], error) {
	q := dbq.New(s.pool)
	id := req.Msg.HackathonId
	byStatus, err := q.AnalyticsByStatus(ctx, id)
	if err != nil {
		return nil, err
	}
	bySize, err := q.AnalyticsByShirtSize(ctx, id)
	if err != nil {
		return nil, err
	}
	byDiet, err := q.AnalyticsDietary(ctx, id)
	if err != nil {
		return nil, err
	}

	res := &queryv1.HackathonAdminServiceAnalyticsResponse{
		StatusBreakdown:     &queryv1.HackathonAdminServiceStatusBreakdown{},
		ShirtSizes:          map[string]int32{},
		DietaryRestrictions: map[string]int32{},
	}
	breakdown := res.StatusBreakdown
	for _, r := range byStatus {
		res.TotalRegistrations += r.Count
		switch r.Status {
		case "approved":
			breakdown.Approved = r.Count
		case "pending":
			breakdown.Pending = r.Count
		case "rejected":
			breakdown.Rejected = r.Count
		case "waitlisted":
			breakdown.Waitlisted = r.Count
		case "checked_in":
			breakdown.CheckedIn = r.Count
		}
	}
	for _, r := range bySize {
		if r.Size != nil && *r.Size != "" {
			res.ShirtSizes[*r.Size] = r.Count
		}
	}
	for _, r := range byDiet {
		if r.Restriction != "" {
			res.DietaryRestrictions[r.Restriction] = r.Count
		}
	}
	return connect.NewResponse(res), nil
}
