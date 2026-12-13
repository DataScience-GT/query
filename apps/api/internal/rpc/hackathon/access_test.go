// ports: none, new in the Go backend
package hackathon_test

import (
	"flag"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

// access.golden lists each method with its access level, whether it reads, its
// input kind and the cache keys it evicts, so a change to any of them is a diff
// someone reads.
func TestAccessGolden(t *testing.T) {
	t.Parallel()
	var lines []string
	methods := queryv1.File_query_v1_hackathon_proto.Services().Get(0).Methods()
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

// The three single-edition responses and the two application forms carry the
// fields of the message they copy, under its numbers, because into reads one
// into the other as bytes.
func TestSharedFieldsKeepTheirNumbers(t *testing.T) {
	t.Parallel()
	same := func(copy, of protoreflect.MessageDescriptor) {
		t.Helper()
		for i := range of.Fields().Len() {
			f := of.Fields().Get(i)
			if strings.HasPrefix(string(f.Name()), "agree_") || strings.HasPrefix(string(f.Name()), "mlh_c") || string(f.Name()) == "mlh_data_sharing" || string(f.Name()) == "current_participants" {
				continue
			}
			g := copy.Fields().ByName(f.Name())
			if g == nil || g.Number() != f.Number() || g.Kind() != f.Kind() || g.Cardinality() != f.Cardinality() {
				t.Errorf("%s.%s is not %s.%s", copy.Name(), f.Name(), of.Name(), f.Name())
			}
		}
	}
	edition := (&queryv1.HackathonServiceHackathon{}).ProtoReflect().Descriptor()
	same((&queryv1.HackathonServiceGetByIdResponse{}).ProtoReflect().Descriptor(), edition)
	same((&queryv1.HackathonServiceCreateResponse{}).ProtoReflect().Descriptor(), edition)
	same((&queryv1.HackathonServiceUpdateResponse{}).ProtoReflect().Descriptor(), edition)
	same((&queryv1.HackathonServiceUpdateMyRegistrationRequest{}).ProtoReflect().Descriptor(), (&queryv1.HackathonServiceRegisterRequest{}).ProtoReflect().Descriptor())
}

func TestEveryMethodRefusesAnAnonymousCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	c := r.as("")
	ctx := t.Context()
	for name, err := range map[string]error{
		"ListAll":                     second(c.ListAll(ctx, connect.NewRequest(&queryv1.HackathonServiceListAllRequest{}))),
		"Create":                      second(c.Create(ctx, connect.NewRequest(&queryv1.HackathonServiceCreateRequest{}))),
		"Update":                      second(c.Update(ctx, connect.NewRequest(&queryv1.HackathonServiceUpdateRequest{Id: unknown}))),
		"Delete":                      second(c.Delete(ctx, connect.NewRequest(&queryv1.HackathonServiceDeleteRequest{HackathonId: unknown, ConfirmName: "x"}))),
		"Register":                    second(c.Register(ctx, connect.NewRequest(application(unknown)))),
		"GetMyDraft":                  second(c.GetMyDraft(ctx, connect.NewRequest(&queryv1.HackathonServiceGetMyDraftRequest{HackathonId: unknown}))),
		"SaveMyDraft":                 second(c.SaveMyDraft(ctx, connect.NewRequest(&queryv1.HackathonServiceSaveMyDraftRequest{HackathonId: unknown, Data: &queryv1.HackathonServiceDraftData{}}))),
		"WithdrawRegistration":        second(c.WithdrawRegistration(ctx, connect.NewRequest(&queryv1.HackathonServiceWithdrawRegistrationRequest{HackathonId: unknown}))),
		"UpdateMyRegistration":        second(c.UpdateMyRegistration(ctx, connect.NewRequest(edit(application(unknown))))),
		"ConfirmAttendance":           second(c.ConfirmAttendance(ctx, connect.NewRequest(&queryv1.HackathonServiceConfirmAttendanceRequest{HackathonId: unknown}))),
		"MyRegistrations":             second(c.MyRegistrations(ctx, connect.NewRequest(&queryv1.HackathonServiceMyRegistrationsRequest{}))),
		"MyInterest":                  second(c.MyInterest(ctx, connect.NewRequest(&queryv1.HackathonServiceMyInterestRequest{HackathonId: unknown}))),
		"RegisterInterest":            second(c.RegisterInterest(ctx, connect.NewRequest(&queryv1.HackathonServiceRegisterInterestRequest{HackathonId: unknown}))),
		"WithdrawInterest":            second(c.WithdrawInterest(ctx, connect.NewRequest(&queryv1.HackathonServiceWithdrawInterestRequest{HackathonId: unknown}))),
		"RegistrationOpenEmailStatus": second(c.RegistrationOpenEmailStatus(ctx, connect.NewRequest(&queryv1.HackathonServiceRegistrationOpenEmailStatusRequest{HackathonId: unknown}))),
		"NotifyRegistrationOpen":      second(c.NotifyRegistrationOpen(ctx, connect.NewRequest(&queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: unknown}))),
		"ListInterest":                second(c.ListInterest(ctx, connect.NewRequest(&queryv1.HackathonServiceListInterestRequest{HackathonId: unknown}))),
		"InterestCount":               second(c.InterestCount(ctx, connect.NewRequest(&queryv1.HackathonServiceInterestCountRequest{HackathonId: unknown}))),
	} {
		rpctest.Refused(t, name, err, connect.CodeUnauthenticated, "Not authenticated")
	}
}

// second is the error of a call, whatever it answered.
func second[T any](_ T, err error) error { return err }

// A signed-in caller who is not staff is refused the staff methods in the words
// the tRPC gates used. Delete wants a super admin.
func TestStaffMethodsRefuseWhoIsNotStaff(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	u := r.user("plain")
	admin := r.staff("admin", "admin")
	c, ctx := r.as(u), t.Context()
	for name, err := range map[string]error{
		"ListAll":                     second(c.ListAll(ctx, connect.NewRequest(&queryv1.HackathonServiceListAllRequest{}))),
		"RegistrationOpenEmailStatus": second(c.RegistrationOpenEmailStatus(ctx, connect.NewRequest(&queryv1.HackathonServiceRegistrationOpenEmailStatusRequest{HackathonId: unknown}))),
		"NotifyRegistrationOpen":      second(c.NotifyRegistrationOpen(ctx, connect.NewRequest(&queryv1.HackathonServiceNotifyRegistrationOpenRequest{HackathonId: unknown}))),
		"ListInterest":                second(c.ListInterest(ctx, connect.NewRequest(&queryv1.HackathonServiceListInterestRequest{HackathonId: unknown}))),
		"InterestCount":               second(c.InterestCount(ctx, connect.NewRequest(&queryv1.HackathonServiceInterestCountRequest{HackathonId: unknown}))),
		"Update":                      second(c.Update(ctx, connect.NewRequest(&queryv1.HackathonServiceUpdateRequest{Id: unknown}))),
	} {
		rpctest.Refused(t, name, err, connect.CodePermissionDenied, "Admin access required")
	}
	_, err := r.as(admin).Delete(ctx, connect.NewRequest(&queryv1.HackathonServiceDeleteRequest{HackathonId: unknown, ConfirmName: "x"}))
	rpctest.Refused(t, "Delete as admin", err, connect.CodePermissionDenied, "Super admin access required")
}
