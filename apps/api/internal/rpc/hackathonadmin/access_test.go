// ports: none, new in the Go backend
package hackathonadmin_test

import (
	"flag"
	"os"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

// access.golden lists each method with its access level, whether it reads, its
// input kind and the cache keys it evicts, so a change to any of them is a diff
// someone reads. The coverage script holds the read and write marks to what tRPC
// had, because a bug tester's write refusal depends on them.
func TestAccessGolden(t *testing.T) {
	t.Parallel()
	var lines []string
	methods := queryv1.File_query_v1_hackathon_admin_proto.Services().Get(0).Methods()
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
