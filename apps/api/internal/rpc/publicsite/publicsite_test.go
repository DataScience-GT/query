// ports: apps/web/app/events/page.tsx, lib/bootcamp-sessions.server.ts, lib/club-projects.server.ts
package publicsite_test

import (
	"flag"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/membership"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/publicsite"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

func client(t *testing.T, seed ...string) queryv1connect.PublicSiteServiceClient {
	t.Helper()
	pool, _ := testdb.New(t)
	rpctest.User(t, pool, "creator")
	for _, q := range seed {
		if _, err := pool.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	srv := rpctest.Start(t, pool, func(opts ...connect.HandlerOption) (string, http.Handler) {
		return queryv1connect.NewPublicSiteServiceHandler(publicsite.New(pool), opts...)
	})
	return queryv1connect.NewPublicSiteServiceClient(http.DefaultClient, srv.URL)
}

func event(qr, title, kind string, offset string, checkIns int) []string {
	term, week := "NULL", "NULL"
	if kind == "bootcamp" {
		// The last digit of the id is the week, which is unique within a term.
		term, week = "'2026-fall'", qr[len(qr)-1:]
	}
	q := []string{`INSERT INTO event (id, title, location, event_date, qr_code, bootcamp_term, bootcamp_week, max_check_ins, created_by_id)
		VALUES ('` + qr + `', '` + title + `', 'Room 1', now() + interval '` + offset + `', '` + qr + `', ` + term + `, ` + week + `, 10, 'creator')`}
	for range checkIns {
		q = append(q, `INSERT INTO event_check_in (event_id, user_id, check_in_method) VALUES ('`+qr+`', 'creator', 'qr_code') ON CONFLICT DO NOTHING`)
	}
	return q
}

// A club event is upcoming or past by the split; bootcamp sessions are in neither.
func TestEventsSplitAtSinceAndCountCheckIns(t *testing.T) {
	var seed []string
	seed = append(seed, event("00000000-0000-0000-0000-000000000001", "Later", "club", "3 days", 0)...)
	seed = append(seed, event("00000000-0000-0000-0000-000000000002", "Soon", "club", "1 day", 0)...)
	seed = append(seed, event("00000000-0000-0000-0000-000000000003", "Ago", "club", "-2 days", 1)...)
	seed = append(seed, event("00000000-0000-0000-0000-000000000004", "Camp", "bootcamp", "1 day", 0)...)
	c := client(t, seed...)
	res, err := c.Events(t.Context(), connect.NewRequest(&queryv1.PublicSiteServiceEventsRequest{Since: timestamppb.New(time.Now())}))
	if err != nil {
		t.Fatal(err)
	}
	var up, past []string
	for _, e := range res.Msg.Upcoming {
		up = append(up, e.Title)
	}
	for _, e := range res.Msg.Past {
		past = append(past, e.Title)
	}
	if strings.Join(up, ",") != "Soon,Later" || strings.Join(past, ",") != "Ago" {
		t.Fatalf("upcoming %v, past %v", up, past)
	}
	if got := res.Msg.Past[0]; got.CurrentCheckIns != 1 || got.GetMaxCheckIns() != 10 || got.GetLocation() != "Room 1" {
		t.Errorf("past event = %v", got)
	}
}

func TestBootcampSessionsAreOneTermsOldestFirst(t *testing.T) {
	var seed []string
	seed = append(seed, event("00000000-0000-0000-0000-000000000011", "B", "bootcamp", "2 days", 0)...)
	seed = append(seed, event("00000000-0000-0000-0000-000000000012", "A", "bootcamp", "1 day", 0)...)
	seed = append(seed, event("00000000-0000-0000-0000-000000000013", "Club", "club", "1 day", 0)...)
	c := client(t, seed...)
	res, err := c.BootcampSessions(t.Context(), connect.NewRequest(&queryv1.PublicSiteServiceBootcampSessionsRequest{Term: "2026-fall"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Items) != 2 || res.Msg.Items[0].Title != "A" || res.Msg.Items[1].Title != "B" || res.Msg.Items[0].GetBootcampWeek() != 2 || res.Msg.Term != "2026-fall" {
		t.Fatalf("items = %v", res.Msg.Items)
	}
	other, err := c.BootcampSessions(t.Context(), connect.NewRequest(&queryv1.PublicSiteServiceBootcampSessionsRequest{Term: "2025-fall"}))
	if err != nil || len(other.Msg.Items) != 0 {
		t.Fatalf("other term: %v, %v", other, err)
	}
}

func TestBootcampSessionsWithNoTermAreTheRunningSemesters(t *testing.T) {
	term := membership.CurrentTerm(time.Now())
	var seed []string
	seed = append(seed, event("00000000-0000-0000-0000-000000000021", "Now", "bootcamp", "1 day", 0)...)
	seed = append(seed, `UPDATE event SET bootcamp_term = '`+term+`'`)
	seed = append(seed, event("00000000-0000-0000-0000-000000000022", "Old", "bootcamp", "1 day", 0)...)
	seed = append(seed, `UPDATE event SET bootcamp_term = '1999-fall' WHERE title = 'Old'`)
	seed = append(seed, event("00000000-0000-0000-0000-000000000023", "Later", "bootcamp", "1 day", 0)...)
	seed = append(seed, `UPDATE event SET bootcamp_term = '`+membership.NextTerm(term)+`' WHERE title = 'Later'`)
	c := client(t, seed...)
	res, err := c.BootcampSessions(t.Context(), connect.NewRequest(&queryv1.PublicSiteServiceBootcampSessionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Term != term || len(res.Msg.Items) != 1 || res.Msg.Items[0].Title != "Now" {
		t.Fatalf("term %q, items %v", res.Msg.Term, res.Msg.Items)
	}
	// A semester not started yet is not public, even when asked for by name.
	later, err := c.BootcampSessions(t.Context(), connect.NewRequest(&queryv1.PublicSiteServiceBootcampSessionsRequest{Term: membership.NextTerm(term)}))
	if err != nil || len(later.Msg.Items) != 0 {
		t.Fatalf("next term: %v, %v", later, err)
	}
}

func TestClubProjectsAreThePublishedOnesInDisplayOrder(t *testing.T) {
	c := client(t,
		`INSERT INTO club_project (slug, name, status, summary, tech, sort_order, is_published) VALUES ('b', 'Beta', 'active', 's', '{go,ts}', 1, true)`,
		`INSERT INTO club_project (slug, name, status, summary, tech, sort_order, is_published) VALUES ('a', 'Alpha', 'past', 's', '{}', 1, true)`,
		`INSERT INTO club_project (slug, name, status, summary, tech, sort_order, is_published) VALUES ('c', 'Hidden', 'active', 's', '{}', 0, false)`,
	)
	res, err := c.ClubProjects(t.Context(), connect.NewRequest(&queryv1.PublicSiteServiceClubProjectsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Msg.Items) != 2 || res.Msg.Items[0].Name != "Alpha" || res.Msg.Items[1].Name != "Beta" || strings.Join(res.Msg.Items[1].Tech, ",") != "go,ts" || res.Msg.Items[1].LeadName != nil {
		t.Fatalf("items = %v", res.Msg.Items)
	}
}

// access.golden lists each method with its access level, whether it reads, its
// input kind and the cache keys it evicts, so a change to any of them is a diff
// someone reads.
func TestAccessGolden(t *testing.T) {
	var lines []string
	methods := queryv1.File_query_v1_public_site_proto.Services().Get(0).Methods()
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
