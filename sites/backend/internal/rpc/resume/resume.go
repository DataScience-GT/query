// Package resume serves query.v1.ResumeService: the metadata of uploaded
// resumes. The bytes move over /api/resume, never through here.
package resume

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	"github.com/DataScience-GT/query/sites/backend/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
	"github.com/DataScience-GT/query/sites/backend/internal/jstime"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/initiative"
)

// Service is query.v1.ResumeService.
type Service struct{ q *dbq.Queries }

// New reads through db.
func New(db dbq.DBTX) *Service { return &Service{q: dbq.New(db)} }

func ts(t time.Time) *timestamppb.Timestamp { return timestamppb.New(jstime.Millis(t)) }

func tsOpt(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return ts(*t)
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// Me is the caller's resume, kept for a minute. "No resume yet" is the common
// answer, so it is kept too.
func (s *Service) Me(ctx context.Context, _ *connect.Request[queryv1.ResumeServiceMeRequest]) (*connect.Response[queryv1.ResumeServiceMeResponse], error) {
	id := rpc.CallerFrom(ctx).ID
	row, err := cache.GetOrSet(ctx, rpc.CacheFrom(ctx), "resume:me:"+id, time.Minute, func(ctx context.Context) (*dbq.ResumeMineRow, error) {
		r, err := s.q.ResumeMine(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return &r, err
	})
	if err != nil {
		return nil, err
	}
	res := &queryv1.ResumeServiceMeResponse{}
	if row != nil {
		res.File = &queryv1.ResumeServiceFile{FileName: row.FileName, SizeBytes: row.SizeBytes, UploadedAt: ts(row.UploadedAt)}
	}
	return connect.NewResponse(res), nil
}

// AdminList is one page of the resume book, with how many the filters match: the
// table shows a page, and the ZIP takes everything.
func (s *Service) AdminList(ctx context.Context, req *connect.Request[queryv1.ResumeServiceAdminListRequest]) (*connect.Response[queryv1.ResumeServiceAdminListResponse], error) {
	m := req.Msg
	var f initiative.Form
	search := f.Optional("search", m.Search, 200)
	if err := f.Err(); err != nil {
		return nil, err
	}
	// A pasted % or _ is not a wildcard, and is not a search for those characters
	// either: it is dropped, and runs of white space become one space.
	var pattern *string
	if needle := strings.Join(jstext.Fields(strings.NewReplacer("%", "", "_", "", `\`, "").Replace(deref(search))), " "); needle != "" {
		like := "%" + needle + "%"
		pattern = &like
	}
	at := jstime.Millis(time.Now())
	rows, err := s.q.ResumeAdminList(ctx, dbq.ResumeAdminListParams{
		MembersOnly: cmp.Or(deref(m.Scope), "members") == "members", Now: at, GradYear: m.GradYear, Pattern: pattern,
		RowLimit: cmp.Or(deref(m.Limit), 100), RowOffset: deref(m.Offset),
	})
	if err != nil {
		return nil, err
	}
	total, err := s.q.ResumeAdminCount(ctx, dbq.ResumeAdminCountParams{
		MembersOnly: cmp.Or(deref(m.Scope), "members") == "members", Now: at, GradYear: m.GradYear, Pattern: pattern,
	})
	if err != nil {
		return nil, err
	}
	out := make([]*queryv1.ResumeServiceRow, len(rows))
	for i, r := range rows {
		out[i] = &queryv1.ResumeServiceRow{
			UserId: r.UserID, Name: r.Name, Email: r.Email, FirstName: r.FirstName, LastName: r.LastName,
			School: r.School, Major: r.Major, GraduationYear: r.GraduationYear,
			IsMemberActive: r.IsMemberActive, MembershipEndDate: tsOpt(r.MembershipEndDate),
			StorageKey: r.StorageKey, FileName: r.FileName, SizeBytes: r.SizeBytes, UploadedAt: ts(r.UploadedAt),
			// Paid and unexpired, the same rule as member.checkStatus.
			IsCurrentMember: deref(r.IsMemberActive) && r.MembershipEndDate != nil && jstime.Millis(*r.MembershipEndDate).After(at),
			DisplayName:     displayName(r),
		}
	}
	return connect.NewResponse(&queryv1.ResumeServiceAdminListResponse{Rows: out, Total: total}), nil
}

// displayName is the member's first and last name when the row has both, else the
// account's name, else its email.
func displayName(r dbq.ResumeAdminListRow) string {
	if deref(r.FirstName) != "" && deref(r.LastName) != "" {
		return *r.FirstName + " " + *r.LastName
	}
	if r.Name != nil {
		return *r.Name
	}
	return r.Email
}
