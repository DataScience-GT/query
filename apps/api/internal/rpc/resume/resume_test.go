// ports: packages/api/src/routers/resume.ts (me, adminList); no TS test
package resume_test

import (
	"context"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/cache"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/resume"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

const day = 24 * time.Hour

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

type rig struct {
	pool  *pgxpool.Pool
	url   string
	cache *cache.Cache
}

func newRig(t *testing.T, withCache bool) *rig {
	t.Helper()
	pool, _ := testdb.New(t)
	var c *cache.Cache
	if withCache {
		c = cache.New(cache.Options{})
		t.Cleanup(c.Close)
	}
	m := rpc.NewMux(rpc.Config{
		Store: auth.NewStore(pool),
		Cache: c,
		Authenticate: func(_ context.Context, h http.Header) (*auth.User, error) {
			if id := h.Get("x-test-caller"); id != "" {
				return &auth.User{ID: id, Email: id + "@gatech.edu"}, nil
			}
			return nil, nil
		},
	})
	if err := m.Register(func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewResumeServiceHandler(resume.New(pool), opts...)
	}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return &rig{pool: pool, url: srv.URL + rpc.Prefix, cache: c}
}

func (r *rig) as(id string) queryv1connect.ResumeServiceClient {
	var opts []connect.ClientOption
	if id != "" {
		opts = append(opts, rpctest.As(id))
	}
	return queryv1connect.NewResumeServiceClient(http.DefaultClient, r.url, opts...)
}

func (r *rig) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) staff(t *testing.T, id, role string) {
	t.Helper()
	rpctest.User(t, r.pool, id)
	rpctest.Admin(t, r.pool, id, role)
}

// user makes an account named name, with a resume of that size.
func (r *rig) user(t *testing.T, id, name string, size int) {
	t.Helper()
	rpctest.User(t, r.pool, id)
	r.exec(t, `UPDATE "user" SET name = $2 WHERE id = $1`, id, nilIfEmpty(name))
	r.exec(t, `INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes) VALUES ($1, 'resumes/' || $1, $1 || '.pdf', $2)`, id, size)
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// profile gives the user a club profile, paid through end.
func (r *rig) profile(t *testing.T, id, first, last string, year *int32, active bool, end *time.Time) {
	t.Helper()
	r.exec(t, `INSERT INTO member (user_id, first_name, last_name, school, major, graduation_year, is_active, membership_start_date, membership_end_date)
		VALUES ($1, $2, $3, 'Georgia Tech', 'Computer Science', $4, $5, now() - interval '1 year', $6)`, id, first, last, year, active, end)
}

func in(d time.Duration) *time.Time {
	t := time.Now().Add(d).UTC().Truncate(time.Millisecond)
	return &t
}

//go:fix inline
func year(y int32) *int32 { return new(y) }

//go:fix inline
func str(s string) *string { return new(s) }

func (r *rig) list(t *testing.T, req *queryv1.ResumeServiceAdminListRequest) *queryv1.ResumeServiceAdminListResponse {
	t.Helper()
	res, err := r.as("staff").AdminList(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg
}

func userIDs(rows []*queryv1.ResumeServiceRow) []string {
	var out []string
	for _, row := range rows {
		out = append(out, row.UserId)
	}
	return out
}

func equal(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

// access.golden lists each method with its access level, so a change to one is a
// diff someone reads.
func TestAccessGolden(t *testing.T) {
	var lines []string
	methods := queryv1.File_query_v1_resume_proto.Services().Get(0).Methods()
	for i := range methods.Len() {
		md := methods.Get(i)
		opts := md.Options().(*descriptorpb.MethodOptions)
		access, _ := proto.GetExtension(opts, queryv1.E_Access).(queryv1.Access)
		evicts, _ := proto.GetExtension(opts, queryv1.E_Evicts).([]string)
		mode := "write"
		if opts.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS {
			mode = "read"
		}
		lines = append(lines, strings.Join([]string{string(md.FullName()), access.String(), mode, "evicts=" + strings.Join(evicts, ",")}, " "))
	}
	got := strings.Join(lines, "\n") + "\n"
	if *update {
		if err := os.WriteFile("testdata/access.golden", []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/access.golden")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("access changed; rerun with -update if it is meant to.\ngot:\n%swant:\n%s", got, want)
	}
}

func TestMethodsRefuseTheCallersWithoutTheRole(t *testing.T) {
	t.Parallel()
	r := newRig(t, false)
	rpctest.User(t, r.pool, "plain")
	r.staff(t, "volunteer", "volunteer")
	ctx := t.Context()

	_, err := r.as("").Me(ctx, connect.NewRequest(&queryv1.ResumeServiceMeRequest{}))
	rpctest.Refused(t, "Me anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
	for _, who := range []string{"", "plain", "volunteer"} {
		_, err := r.as(who).AdminList(ctx, connect.NewRequest(&queryv1.ResumeServiceAdminListRequest{}))
		if who == "" {
			rpctest.Refused(t, "AdminList anonymous", err, connect.CodeUnauthenticated, "Not authenticated")
		} else {
			rpctest.Refused(t, "AdminList "+who, err, connect.CodePermissionDenied, "Admin access required")
		}
	}
	// A bug tester reads the resume book, as it reads every admin query.
	r.staff(t, "tester", "bug_tester")
	if _, err := r.as("tester").AdminList(ctx, connect.NewRequest(&queryv1.ResumeServiceAdminListRequest{})); err != nil {
		t.Errorf("bug tester: %v", err)
	}
}

func TestMeIsTheCallersOwnResumeMetadata(t *testing.T) {
	t.Parallel()
	r := newRig(t, false)
	r.user(t, "ada", "Ada", 12345)
	r.user(t, "bob", "Bob", 999)
	rpctest.User(t, r.pool, "none")

	res, err := r.as("ada").Me(t.Context(), connect.NewRequest(&queryv1.ResumeServiceMeRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	f := res.Msg.File
	if f == nil || f.FileName != "ada.pdf" || f.SizeBytes != 12345 || time.Since(f.UploadedAt.AsTime()) > time.Minute {
		t.Errorf("file = %v", f)
	}
	// No resume yet is an answer, not an error.
	res, err = r.as("none").Me(t.Context(), connect.NewRequest(&queryv1.ResumeServiceMeRequest{}))
	if err != nil || res.Msg.File != nil {
		t.Errorf("none: %v, %v", res, err)
	}
}

// me is kept a minute under the caller's own key, "none yet" included, so a user who
// has not uploaded does not query on every portal visit.
func TestMeIsKeptPerCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t, true)
	rpctest.User(t, r.pool, "ada")
	me := func(id string) *queryv1.ResumeServiceFile {
		res, err := r.as(id).Me(t.Context(), connect.NewRequest(&queryv1.ResumeServiceMeRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.File
	}
	if me("ada") != nil {
		t.Fatal("a resume before any upload")
	}
	r.user(t, "bob", "Bob", 10)
	r.exec(t, `INSERT INTO member_resume (user_id, storage_key, file_name, size_bytes) VALUES ('ada', 'k', 'ada.pdf', 7)`)
	if me("ada") != nil {
		t.Error("the miss was read again inside its minute")
	}
	if got := me("bob"); got == nil || got.FileName != "bob.pdf" {
		t.Errorf("bob's resume leaked through ada's key: %v", got)
	}
	if _, ok := cache.Get[any](r.cache, "resume:me:ada"); !ok {
		t.Error("the answer is not under resume:me:ada")
	}
	r.cache.DeletePattern("resume:*")
	if got := me("ada"); got == nil || got.SizeBytes != 7 {
		t.Errorf("after the eviction: %v", got)
	}
}

// By default the book is the paid, unexpired members, who sort by last name with the
// people who have no profile last, and each row says who it is.
func TestAdminListDefaultsToCurrentMembersByLastName(t *testing.T) {
	t.Parallel()
	r := newRig(t, false)
	r.staff(t, "staff", "admin")
	r.user(t, "zed", "Zed Account", 1)
	r.profile(t, "zed", "Zed", "Abel", new(int32(2027)), true, in(30*day))
	r.user(t, "amy", "Amy Account", 2)
	r.profile(t, "amy", "Amy", "Zimmer", new(int32(2028)), true, in(day))
	r.user(t, "lapsed", "Lapsed", 3)
	r.profile(t, "lapsed", "La", "Psed", new(int32(2027)), true, in(-day))
	r.user(t, "off", "Off", 4)
	r.profile(t, "off", "Of", "F", new(int32(2027)), false, in(30*day))
	r.user(t, "open", "Open", 5)
	r.profile(t, "open", "Op", "En", new(int32(2027)), true, nil)
	r.user(t, "bare", "Bare", 6)

	got := r.list(t, &queryv1.ResumeServiceAdminListRequest{})
	if !equal(userIDs(got.Rows), []string{"zed", "amy"}) || got.Total != 2 {
		t.Fatalf("members = %v of %d", userIDs(got.Rows), got.Total)
	}
	row := got.Rows[0]
	if row.Email != "zed@gatech.edu" || row.GetName() != "Zed Account" || row.GetFirstName() != "Zed" || row.GetLastName() != "Abel" ||
		row.GetSchool() != "Georgia Tech" || row.GetMajor() != "Computer Science" || row.GetGraduationYear() != 2027 ||
		!row.GetIsMemberActive() || row.MembershipEndDate == nil || row.StorageKey != "resumes/zed" || row.FileName != "zed.pdf" ||
		row.SizeBytes != 1 || row.UploadedAt == nil || !row.IsCurrentMember || row.DisplayName != "Zed Abel" {
		t.Errorf("row = %+v", row)
	}

	// Everyone with a resume: the lapsed and the switched off are in, flagged not
	// current, and a user with no profile sorts after the named.
	got = r.list(t, &queryv1.ResumeServiceAdminListRequest{Scope: new("all")})
	if !equal(userIDs(got.Rows), []string{"zed", "open", "off", "lapsed", "amy", "bare"}) || got.Total != 6 {
		t.Fatalf("all = %v of %d", userIDs(got.Rows), got.Total)
	}
	current := map[string]bool{}
	for _, row := range got.Rows {
		current[row.UserId] = row.IsCurrentMember
	}
	for id, want := range map[string]bool{"zed": true, "amy": true, "open": false, "off": false, "lapsed": false, "bare": false} {
		if current[id] != want {
			t.Errorf("%s: current = %v", id, current[id])
		}
	}
	bare := got.Rows[5]
	if bare.FirstName != nil || bare.IsMemberActive != nil || bare.MembershipEndDate != nil || bare.DisplayName != "Bare" {
		t.Errorf("bare = %+v", bare)
	}
}

func TestAdminListDisplayNameFallsBackToTheAccount(t *testing.T) {
	t.Parallel()
	r := newRig(t, false)
	r.staff(t, "staff", "admin")
	r.user(t, "named", "Account Name", 1)
	r.user(t, "nameless", "", 1)
	r.user(t, "half", "Half Account", 1)
	r.exec(t, `INSERT INTO member (user_id, first_name, last_name, membership_start_date) VALUES ('half', 'Half', '', now())`)

	got := map[string]string{}
	for _, row := range r.list(t, &queryv1.ResumeServiceAdminListRequest{Scope: new("all")}).Rows {
		got[row.UserId] = row.DisplayName
	}
	if got["named"] != "Account Name" || got["nameless"] != "nameless@gatech.edu" || got["half"] != "Half Account" {
		t.Errorf("display names = %v", got)
	}
}

func TestAdminListFiltersByGraduationYearAndSearch(t *testing.T) {
	t.Parallel()
	r := newRig(t, false)
	r.staff(t, "staff", "admin")
	r.user(t, "ada", "Ada Lovelace", 1)
	r.profile(t, "ada", "Ada", "Lovelace", new(int32(2027)), true, in(30*day))
	r.user(t, "bob", "Bob Builder", 1)
	r.profile(t, "bob", "Bob", "Builder", new(int32(2028)), true, in(30*day))
	r.user(t, "cat", "Cat 100%_off", 1)
	r.profile(t, "cat", "Cat", "Dee", new(int32(2027)), true, in(30*day))
	r.user(t, "dot", "Dot Anything", 1)
	r.profile(t, "dot", "Dot", "Eee", new(int32(2027)), true, in(30*day))

	ids := func(req *queryv1.ResumeServiceAdminListRequest) []string {
		got := r.list(t, req)
		if int(got.Total) != len(got.Rows) {
			t.Errorf("total %d with %d rows", got.Total, len(got.Rows))
		}
		return userIDs(got.Rows)
	}
	if got := ids(&queryv1.ResumeServiceAdminListRequest{GradYear: new(int32(2028))}); !equal(got, []string{"bob"}) {
		t.Errorf("2028: %v", got)
	}
	if got := ids(&queryv1.ResumeServiceAdminListRequest{Search: new("LOVELACE")}); !equal(got, []string{"ada"}) {
		t.Errorf("by name: %v", got)
	}
	if got := ids(&queryv1.ResumeServiceAdminListRequest{Search: new("bob@gatech")}); !equal(got, []string{"bob"}) {
		t.Errorf("by email: %v", got)
	}
	if got := ids(&queryv1.ResumeServiceAdminListRequest{Search: new("computer science"), GradYear: new(int32(2028))}); !equal(got, []string{"bob"}) {
		t.Errorf("by major and year: %v", got)
	}
	// The needle is the words joined by one space, and the name has the one.
	if got := ids(&queryv1.ResumeServiceAdminListRequest{Search: new("  ada   lovelace  ")}); !equal(got, []string{"ada"}) {
		t.Errorf("runs of white space: %v", got)
	}
	// % _ and \ are dropped from the needle, not matched and not wildcards: "100%_off"
	// searches for "100off", which no name holds, and a bare "%" searches for nothing.
	if got := ids(&queryv1.ResumeServiceAdminListRequest{Search: new("100%_off")}); len(got) != 0 {
		t.Errorf("a wildcard matched: %v", got)
	}
	if got := ids(&queryv1.ResumeServiceAdminListRequest{Search: new("%")}); len(got) != 4 {
		t.Errorf("a bare %%: %v", got)
	}
	if got := ids(&queryv1.ResumeServiceAdminListRequest{Search: new("   ")}); len(got) != 4 {
		t.Errorf("a blank search: %v", got)
	}
	if got := ids(&queryv1.ResumeServiceAdminListRequest{Search: new("D_t")}); len(got) != 0 {
		t.Errorf("_ matched a letter: %v", got)
	}
}

func TestAdminListPagesAndCountsTheWholeMatch(t *testing.T) {
	t.Parallel()
	r := newRig(t, false)
	r.staff(t, "staff", "admin")
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		r.user(t, id, strings.ToUpper(id), 1)
		r.profile(t, id, strings.ToUpper(id), "Last"+string(rune('a'+i)), new(int32(2027)), true, in(30*day))
	}
	two, one, zero := int32(2), int32(1), int32(0)
	page := r.list(t, &queryv1.ResumeServiceAdminListRequest{Limit: &two, Offset: &two})
	if !equal(userIDs(page.Rows), []string{"c", "d"}) || page.Total != 5 {
		t.Errorf("page = %v of %d", userIDs(page.Rows), page.Total)
	}
	tail := r.list(t, &queryv1.ResumeServiceAdminListRequest{Limit: &two, Offset: &[]int32{4}[0]})
	if !equal(userIDs(tail.Rows), []string{"e"}) || tail.Total != 5 {
		t.Errorf("tail = %v of %d", userIDs(tail.Rows), tail.Total)
	}
	past := r.list(t, &queryv1.ResumeServiceAdminListRequest{Offset: &[]int32{50}[0]})
	if len(past.Rows) != 0 || past.Total != 5 {
		t.Errorf("past the end = %v of %d", userIDs(past.Rows), past.Total)
	}
	if got := r.list(t, &queryv1.ResumeServiceAdminListRequest{Limit: &one, Offset: &zero}); !equal(userIDs(got.Rows), []string{"a"}) {
		t.Errorf("first = %v", userIDs(got.Rows))
	}
	if got := r.list(t, &queryv1.ResumeServiceAdminListRequest{}); len(got.Rows) != 5 {
		t.Errorf("default limit gave %d", len(got.Rows))
	}
}

func TestAdminListRefusesWhatTheSchemaDoes(t *testing.T) {
	t.Parallel()
	r := newRig(t, false)
	r.staff(t, "staff", "admin")
	zero, many, high, negative := int32(0), int32(201), int32(100001), int32(-1)
	early, late := int32(2023), int32(2036)
	for name, req := range map[string]*queryv1.ResumeServiceAdminListRequest{
		"scope":     {Scope: new("everyone")},
		"search":    {Search: new(strings.Repeat("a", 201))},
		"year low":  {GradYear: &early},
		"year high": {GradYear: &late},
		"limit 0":   {Limit: &zero},
		"limit":     {Limit: &many},
		"offset":    {Offset: &high},
		"negative":  {Offset: &negative},
	} {
		_, err := r.as("staff").AdminList(t.Context(), connect.NewRequest(req))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid argument", name, err)
		}
	}
	if _, err := r.as("staff").AdminList(t.Context(), connect.NewRequest(&queryv1.ResumeServiceAdminListRequest{Search: new(strings.Repeat("a", 200))})); err != nil {
		t.Errorf("a search of 200: %v", err)
	}
}
