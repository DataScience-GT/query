// ports: none, new in the Go backend
package volunteer_test

import (
	"flag"
	"os"
	"slices"
	"strings"
	"testing"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	domain "github.com/DataScience-GT/query/sites/backend/internal/volunteer"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

// access.golden lists each method with its access level, whether it reads, its
// input kind and the cache keys it evicts, so a change to any of them is a diff
// someone reads.
func TestAccessGolden(t *testing.T) {
	var lines []string
	methods := queryv1.File_query_v1_volunteer_proto.Services().Get(0).Methods()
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

// offered is the ids a field of a request accepts, as its protovalidate rule says.
func offered(fd protoreflect.FieldDescriptor) []string {
	rules, _ := proto.GetExtension(fd.Options(), validate.E_Field).(*validate.FieldRules)
	return rules.GetString().GetIn()
}

// The contract says which ids a filter takes, and the form's ids are in internal/volunteer.
// A form that offers one the contract refuses, or the other way round, shows here.
func TestTheFiltersOfTheContractAreTheIdsTheFormOffers(t *testing.T) {
	t.Parallel()
	for _, m := range []protoreflect.MessageDescriptor{
		(&queryv1.VolunteerServiceListRequest{}).ProtoReflect().Descriptor(),
		(&queryv1.VolunteerServiceExportApplicationsRequest{}).ProtoReflect().Descriptor(),
	} {
		for field, want := range map[protoreflect.Name][]string{
			"status": domain.Statuses, "mode": domain.Modes, "role": domain.Roles, "block": domain.Blocks,
			"topic": domain.Topics, "online_block": domain.OnlineBlocks,
		} {
			if got := offered(m.Fields().ByName(field)); !slices.Equal(got, want) {
				t.Errorf("%s.%s takes %v, the form offers %v", m.Name(), field, got, want)
			}
		}
	}
	if got := offered((&queryv1.VolunteerServiceDecideRequest{}).ProtoReflect().Descriptor().Fields().ByName("decision")); !slices.Equal(got, []string{"approved", "declined"}) {
		t.Errorf("decision takes %v", got)
	}
}
