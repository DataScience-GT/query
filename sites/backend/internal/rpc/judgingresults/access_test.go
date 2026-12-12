// ports: packages/api/src/routers/judging/results.ts (isAdmin on every procedure), the rest new in the Go backend
package judgingresults_test

import (
	"context"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

// access.golden lists each method with its access level, whether it reads, its input
// kind and the cache keys it evicts, so a change to any of them is a diff someone
// reads. The coverage script holds the read and write marks to what tRPC had, because
// a bug tester's write refusal depends on them.
func TestAccessGolden(t *testing.T) {
	var lines []string
	methods := queryv1.File_query_v1_judging_results_proto.Services().Get(0).Methods()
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
		writeGolden(t, "testdata/access.golden", got)
	}
	want, err := os.ReadFile("testdata/access.golden")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("access changed; rerun with -update if it is meant to.\ngot:\n%swant:\n%s", got, want)
	}
}

// call is one method of the service with a request that names the edition and, where
// the method needs one, the ids of a thing in it.
type call struct {
	name  string
	write bool
	run   func(ctx context.Context, c queryv1connect.JudgingResultsServiceClient, h string) error
}

func calls() []call {
	missing := uuidOf(7)
	return []call{
		{"compute", true, func(ctx context.Context, c queryv1connect.JudgingResultsServiceClient, h string) error {
			_, err := c.Compute(ctx, connect.NewRequest(&queryv1.JudgingResultsServiceComputeRequest{HackathonId: h}))
			return err
		}},
		{"publish", true, func(ctx context.Context, c queryv1connect.JudgingResultsServiceClient, h string) error {
			_, err := c.Publish(ctx, connect.NewRequest(&queryv1.JudgingResultsServicePublishRequest{HackathonId: h}))
			return err
		}},
		{"unpublish", true, func(ctx context.Context, c queryv1connect.JudgingResultsServiceClient, h string) error {
			_, err := c.Unpublish(ctx, connect.NewRequest(&queryv1.JudgingResultsServiceUnpublishRequest{HackathonId: h}))
			return err
		}},
		{"list", false, func(ctx context.Context, c queryv1connect.JudgingResultsServiceClient, h string) error {
			_, err := c.List(ctx, connect.NewRequest(&queryv1.JudgingResultsServiceListRequest{HackathonId: h}))
			return err
		}},
		{"appointmentResults", false, func(ctx context.Context, c queryv1connect.JudgingResultsServiceClient, h string) error {
			_, err := c.AppointmentResults(ctx, connect.NewRequest(&queryv1.JudgingResultsServiceAppointmentResultsRequest{HackathonId: h, AppointmentId: missing}))
			return err
		}},
		{"evaluationAudit", false, func(ctx context.Context, c queryv1connect.JudgingResultsServiceClient, h string) error {
			_, err := c.EvaluationAudit(ctx, connect.NewRequest(&queryv1.JudgingResultsServiceEvaluationAuditRequest{HackathonId: h}))
			return err
		}},
		{"revisions", false, func(ctx context.Context, c queryv1connect.JudgingResultsServiceClient, h string) error {
			_, err := c.Revisions(ctx, connect.NewRequest(&queryv1.JudgingResultsServiceRevisionsRequest{HackathonId: h, EvaluationId: missing}))
			return err
		}},
	}
}

func TestEveryMethodIsForStaffAndABugTesterOnlyReads(t *testing.T) {
	r := newRig(t)
	h := r.hackathon("Hacklytics 2027")
	rpctest.User(t, r.pool, "hacker")
	tester := r.staff("tester", "bug_tester")
	r.exec(`INSERT INTO judging_placement (hackathon_id, entry_id, scope, placement) VALUES ($1, $2, 'overall', 1)`, h, r.entry(h, "Draft"))

	for _, c := range calls() {
		for who, client := range map[string]queryv1connect.JudgingResultsServiceClient{"anonymous": r.as(""), "hacker": r.as("hacker")} {
			want := connect.CodePermissionDenied
			if who == "anonymous" {
				want = connect.CodeUnauthenticated
			}
			if got := code(c.run(t.Context(), client, h)); got != want {
				t.Errorf("%s as %s: code = %v, want %v", c.name, who, got, want)
			}
		}
		got := code(c.run(t.Context(), tester, h))
		if c.write && got != connect.CodePermissionDenied {
			t.Errorf("%s as a bug tester: code = %v, want permission_denied", c.name, got)
		}
		if !c.write && got == connect.CodePermissionDenied {
			t.Errorf("%s as a bug tester was refused", c.name)
		}
	}
	// The refused writes changed nothing.
	if n := r.count(`SELECT count(*) FROM judging_placement WHERE published_at IS NOT NULL`); n != 0 {
		t.Errorf("%d placings published", n)
	}
	if n := r.count(`SELECT count(*) FROM audit_logs WHERE action LIKE 'judging.results.%'`); n != 0 {
		t.Errorf("%d audit rows written by refused calls", n)
	}
}

func TestEveryMethodRejectsAnIdThatIsNotAUUID(t *testing.T) {
	r := newRig(t)
	admin := r.organiser("organizer")
	for _, c := range calls() {
		if got := code(c.run(t.Context(), admin, "not-a-uuid")); got != connect.CodeInvalidArgument {
			t.Errorf("%s: code = %v, want invalid_argument", c.name, got)
		}
	}
	_, err := admin.EvaluationAudit(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceEvaluationAuditRequest{HackathonId: uuidOf(1), EntryId: ptr("nope")}))
	if got := code(err); got != connect.CodeInvalidArgument {
		t.Errorf("a malformed entry filter: code = %v, want invalid_argument", got)
	}
	_, err = admin.AppointmentResults(t.Context(), connect.NewRequest(&queryv1.JudgingResultsServiceAppointmentResultsRequest{HackathonId: uuidOf(1), AppointmentId: "nope"}))
	if got := code(err); got != connect.CodeInvalidArgument {
		t.Errorf("a malformed appointment: code = %v, want invalid_argument", got)
	}
}
