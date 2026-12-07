package clubevent

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/membership"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
)

// termStart is the first instant of the term CurrentTerm names, in Atlanta:
// spring opens Jan 1 and fall Jun 1, since summer sells fall. Jan 1 is always
// standard time and Jun 1 always daylight time, so each has one fixed offset.
func termStart(now time.Time) time.Time {
	year, season, _ := strings.Cut(membership.CurrentTerm(now), "-")
	y, _ := strconv.Atoi(year)
	if season == "spring" {
		return time.Date(y, time.January, 1, 0, 0, 0, 0, time.FixedZone("EST", -5*3600))
	}
	return time.Date(y, time.June, 1, 0, 0, 0, 0, time.FixedZone("EDT", -4*3600))
}

// metrics is what the three reads behind one range of attendanceMetrics hold.
type metrics struct {
	from   *time.Time
	held   []dbq.HeldClubEventsRow
	people []dbq.ClubAttendeesRow
	active int32
}

// AttendanceMetrics is club meeting attendance for /scan/club. Every number is
// aggregated in the database: one row per event and one per person, never a row
// per check-in. Club events only: bootcamp sessions have their own grid, and
// hackathon events live in their own tables and are not read here.
func (s *Service) AttendanceMetrics(ctx context.Context, req *connect.Request[queryv1.ClubEventServiceAttendanceMetricsRequest]) (*connect.Response[queryv1.ClubEventServiceAttendanceMetricsResponse], error) {
	rng := cmp.Or(req.Msg.GetRange(), "term")
	// Every check-in path clears event*, which this key falls under.
	m, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "events:attendance:"+rng, 60*time.Second, func(ctx context.Context) (metrics, error) {
		return s.measure(ctx, rng, time.Now())
	})
	if err != nil {
		return nil, err
	}

	out := &queryv1.ClubEventServiceAttendanceMetricsResponse{
		Events: make([]*queryv1.ClubEventServiceHeldEvent, len(m.held)),
		People: make([]*queryv1.ClubEventServicePerson, len(m.people)),
	}
	if m.from != nil {
		out.From = Timestamp(*m.from)
	}
	var checkIns, attended int32
	for i, e := range m.held {
		checkIns += e.CheckIns
		out.Events[i] = &queryv1.ClubEventServiceHeldEvent{
			Id: e.ID, Title: e.Title, Location: e.Location, EventDate: Timestamp(e.EventDate), MaxCheckIns: e.MaxCheckIns, CheckIns: e.CheckIns,
		}
	}
	for i, p := range m.people {
		if p.IsMember {
			attended++
		}
		// The member's name first, then the account's, then a placeholder.
		name := jstext.Trim(deref(p.FirstName) + " " + deref(p.LastName))
		out.People[i] = &queryv1.ClubEventServicePerson{
			UserId: p.UserID, Email: p.Email, IsMember: p.IsMember, EventsAttended: p.EventsAttended,
			LastAttended: Timestamp(p.LastAttended.Time), Name: cmp.Or(name, deref(p.UserName), "Unknown"),
		}
	}
	out.Summary = &queryv1.ClubEventServiceAttendanceSummary{
		EventsHeld: int32(len(m.held)), CheckIns: checkIns, UniqueAttendees: int32(len(m.people)), //nolint:gosec // A club has far fewer than 2^31 meetings and people.
		ActiveMembers: m.active, ActiveMembersAttended: attended,
	}
	if len(m.held) > 0 {
		out.Summary.AveragePerEvent = float64(checkIns) / float64(len(m.held))
	}
	return connect.NewResponse(out), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// measure runs the three aggregate reads side by side. Held means it has
// happened: a meeting on next week's calendar has no check-ins yet and would only
// drag the average down.
func (s *Service) measure(ctx context.Context, rng string, now time.Time) (metrics, error) {
	var m metrics
	switch rng {
	case "term":
		from := termStart(now)
		m.from = &from
	case "90d":
		from := now.Add(-90 * day)
		m.from = &from
	}
	var from pgtype.Timestamptz
	if m.from != nil {
		from = pgtype.Timestamptz{Time: *m.from, Valid: true}
	}
	var g errgroup.Group
	g.Go(func() (err error) {
		m.held, err = s.q.HeldClubEvents(ctx, dbq.HeldClubEventsParams{Now: now, From: from})
		return err
	})
	g.Go(func() (err error) {
		m.people, err = s.q.ClubAttendees(ctx, dbq.ClubAttendeesParams{Now: &now, From: from})
		return err
	})
	g.Go(func() (err error) {
		m.active, err = s.q.ActiveMemberCount(ctx, &now)
		return err
	})
	return m, g.Wait()
}
