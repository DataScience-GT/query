// ports: sites/mainweb/app/status/load.ts (the response is what loadStatus read)
package status_test

import (
	"flag"
	"net/http"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/status"
	"github.com/DataScience-GT/query/sites/backend/internal/testdb"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

func summary(t *testing.T, caller string) (*queryv1.StatusServiceSummaryResponse, error) {
	t.Helper()
	pool, _ := testdb.New(t)
	for _, q := range []string{
		// Two instances in the current bucket's day, one with a p99 and one without.
		`INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p95_ms, p99_ms, db_ok, db_ms) VALUES (date_trunc('hour', now()) - interval '1 hour', 'a', 100, 2, 80, 120, true, 5)`,
		`INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p95_ms, p99_ms, db_ok, db_ms) VALUES (date_trunc('hour', now()) - interval '1 hour', 'b', 50, 0, 40, NULL, true, 9)`,
		`INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p95_ms, p99_ms, db_ok, db_ms) VALUES (date_trunc('hour', now()) - interval '10 days', 'a', 10, 0, 30, NULL, true, 1)`,
	} {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewStatusServiceHandler(status.New(pool), opts...)
	})
	var opts []connect.ClientOption
	if caller != "" {
		opts = append(opts, rpctest.As(caller))
	}
	res, err := queryv1connect.NewStatusServiceClient(http.DefaultClient, srv.URL, opts...).
		Summary(t.Context(), connect.NewRequest(&queryv1.StatusServiceSummaryRequest{}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// The page is public: anyone may see aggregates, and nothing here is about a person.
func TestSummaryIsPublicAndCarriesTheLiveCheckAndTheHistory(t *testing.T) {
	got, err := summary(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.GetLive().GetDbOk() || !got.GetHistoryOk() || got.GetGeneratedAt() == nil || got.GetLive().GetCheckedAt() == nil {
		t.Fatalf("got %v", got)
	}
	if len(got.Hours) < 1 || len(got.Days) < 2 {
		t.Fatalf("hours %d, days %d: %v", len(got.Hours), len(got.Days), got)
	}
	// The two instances are one bucket: their requests sum, the slower p95 and the
	// recorded p99 stand in.
	var summed *queryv1.StatusServiceBucket
	for _, h := range got.Hours {
		if h.Requests == 150 {
			summed = h
		}
	}
	if summed == nil || summed.Errors != 2 || summed.P95Ms != 80 || summed.GetP99Ms() != 120 || summed.P99Ms == nil || !summed.DbOk || summed.DbMs != 9 {
		t.Errorf("summed bucket = %v", summed)
	}
	// A day whose buckets recorded no p99 has none, which a client reads as undefined.
	old := got.Days[0]
	if old.Requests != 10 || old.WorstP99Ms != nil || old.WorstP95Ms != 30 || old.MinutesWithData != 5 || old.MinutesUp != 5 || old.MinutesDbDown != 0 {
		t.Errorf("oldest day = %v", old)
	}
}

func TestSummaryAnswersASignedInCallerToo(t *testing.T) {
	if _, err := summary(t, "someone"); err != nil {
		t.Fatal(err)
	}
}

// access.golden lists each method with its access level, whether it reads, its
// input kind and the cache keys it evicts, so a change to any of them is a diff
// someone reads.
func TestAccessGolden(t *testing.T) {
	var lines []string
	methods := queryv1.File_query_v1_status_proto.Services().Get(0).Methods()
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
