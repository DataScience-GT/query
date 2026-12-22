// ports: packages/api/src/trpc.ts (protectedProcedure, isAdmin) and packages/api/src/.internal-tests/member-admin-search.test.ts (the bug tester); no TS test of the other gates of member
package member_test

import (
	"flag"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

// access.golden lists each method with its access level, whether it reads, its
// input kind and the cache keys it evicts, so a change to any of them is a diff
// someone reads.
func TestAccessGolden(t *testing.T) {
	var lines []string
	methods := queryv1.File_query_v1_member_proto.Services().Get(0).Methods()
	for i := range methods.Len() {
		md := methods.Get(i)
		opts := md.Options().(*descriptorpb.MethodOptions)
		access, _ := proto.GetExtension(opts, queryv1.E_Access).(queryv1.Access)
		input, _ := proto.GetExtension(opts, queryv1.E_Input).(queryv1.Input)
		evicts, _ := proto.GetExtension(opts, queryv1.E_Evicts).([]string)
		mode := "write"
		if opts.GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS {
			mode = "read"
		}
		lines = append(lines, strings.Join([]string{string(md.FullName()), access.String(), mode, input.String(), "evicts=" + strings.Join(evicts, ",")}, " "))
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

const (
	noSession = "Not authenticated"
	notStaff  = "Admin access required"
	readOnly  = "Bug testers have read-only access. Ask an admin to make this change."
)

// An anonymous call is refused before any handler runs, and a signed-in user who
// is not staff is refused the staff methods with the message of isAdmin. A
// volunteer holds an admin row, which is not the role of staff.
func TestMethodsRefuseTheCallersWithoutTheRole(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.users(t, "plain")
	r.staff(t, "volunteer", "volunteer")
	ctx := t.Context()
	uid := "00000000-0000-4000-8000-000000000000"

	signedIn := map[string]func(who string) error{
		"Me": func(who string) error {
			_, err := r.as(who).Me(ctx, connect.NewRequest(&queryv1.MemberServiceMeRequest{}))
			return err
		},
		"History": func(who string) error {
			_, err := r.as(who).History(ctx, connect.NewRequest(&queryv1.MemberServiceHistoryRequest{}))
			return err
		},
		"MyPass": func(who string) error {
			_, err := r.as(who).MyPass(ctx, connect.NewRequest(&queryv1.MemberServiceMyPassRequest{}))
			return err
		},
		"CheckStatus": func(who string) error {
			_, err := r.as(who).CheckStatus(ctx, connect.NewRequest(&queryv1.MemberServiceCheckStatusRequest{}))
			return err
		},
	}
	for name, call := range signedIn {
		rpctest.Refused(t, name+" anonymous", call(""), connect.CodeUnauthenticated, noSession)
		// A user with no profile is not refused: history alone says there is none.
		if err := call("plain"); err != nil && connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("%s: a signed-in user was refused: %v", name, err)
		}
	}

	staff := map[string]func(who string) error{
		"List": func(who string) error {
			_, err := r.as(who).List(ctx, connect.NewRequest(&queryv1.MemberServiceListRequest{}))
			return err
		},
		"GetById": func(who string) error {
			_, err := r.as(who).GetById(ctx, connect.NewRequest(&queryv1.MemberServiceGetByIdRequest{Id: uid}))
			return err
		},
		"AdminSearch": func(who string) error {
			_, err := r.as(who).AdminSearch(ctx, connect.NewRequest(&queryv1.MemberServiceAdminSearchRequest{Query: "a"}))
			return err
		},
		"AdminHistory": func(who string) error {
			_, err := r.as(who).AdminHistory(ctx, connect.NewRequest(&queryv1.MemberServiceAdminHistoryRequest{UserId: "u"}))
			return err
		},
		"AdminGrant": func(who string) error {
			_, err := r.as(who).AdminGrant(ctx, connect.NewRequest(&queryv1.MemberServiceAdminGrantRequest{UserId: "plain", Months: 12, Note: "x"}))
			return err
		},
		"AdminRevoke": func(who string) error {
			_, err := r.as(who).AdminRevoke(ctx, connect.NewRequest(&queryv1.MemberServiceAdminRevokeRequest{UserId: "plain", Note: "x"}))
			return err
		},
	}
	for name, call := range staff {
		rpctest.Refused(t, name+" anonymous", call(""), connect.CodeUnauthenticated, noSession)
		rpctest.Refused(t, name+" plain", call("plain"), connect.CodePermissionDenied, notStaff)
		rpctest.Refused(t, name+" volunteer", call("volunteer"), connect.CodePermissionDenied, notStaff)
	}

	// The writes of a signed-in user are theirs alone: with no profile, each says so.
	_, err := r.as("").Register(ctx, connect.NewRequest(&queryv1.MemberServiceRegisterRequest{FirstName: "Ada", LastName: "Lovelace"}))
	rpctest.Refused(t, "Register anonymous", err, connect.CodeUnauthenticated, noSession)
	_, err = r.as("").Join(ctx, connect.NewRequest(&queryv1.MemberServiceJoinRequest{}))
	rpctest.Refused(t, "Join anonymous", err, connect.CodeUnauthenticated, noSession)
	_, err = r.as("").Update(ctx, connect.NewRequest(&queryv1.MemberServiceUpdateRequest{}))
	rpctest.Refused(t, "Update anonymous", err, connect.CodeUnauthenticated, noSession)
	_, err = r.as("").RotatePass(ctx, connect.NewRequest(&queryv1.MemberServiceRotatePassRequest{}))
	rpctest.Refused(t, "RotatePass anonymous", err, connect.CodeUnauthenticated, noSession)
}

// A bug tester reads the directory and writes nothing: the staff mutations refuse
// with the read-only message, and the search is closed to them as well.
func TestABugTesterReadsAndWritesNothing(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "tester", "bug_tester")
	r.users(t, "target")
	ctx := t.Context()

	if _, err := r.as("tester").List(ctx, connect.NewRequest(&queryv1.MemberServiceListRequest{})); err != nil {
		t.Errorf("List: %v", err)
	}
	if _, err := r.as("tester").AdminHistory(ctx, connect.NewRequest(&queryv1.MemberServiceAdminHistoryRequest{UserId: "target"})); err != nil {
		t.Errorf("AdminHistory: %v", err)
	}
	_, err := r.as("tester").AdminGrant(ctx, connect.NewRequest(&queryv1.MemberServiceAdminGrantRequest{UserId: "target", Months: 12, Note: "x"}))
	rpctest.Refused(t, "AdminGrant", err, connect.CodePermissionDenied, readOnly)
	_, err = r.as("tester").AdminRevoke(ctx, connect.NewRequest(&queryv1.MemberServiceAdminRevokeRequest{UserId: "target", Note: "x"}))
	rpctest.Refused(t, "AdminRevoke", err, connect.CodePermissionDenied, readOnly)

	// Searching by address confirms an account exists, as admin.findUserByEmail
	// would, and that is refused a read-only account.
	_, err = r.as("tester").AdminSearch(ctx, connect.NewRequest(&queryv1.MemberServiceAdminSearchRequest{Query: "target@gatech.edu"}))
	rpctest.Refused(t, "AdminSearch", err, connect.CodePermissionDenied, notStaff)

	if n := r.count(t, `SELECT count(*) FROM member`); n != 0 {
		t.Errorf("%d member rows after a bug tester's writes", n)
	}
}
