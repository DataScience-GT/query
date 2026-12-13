// ports: none, new in the Go backend
package judginghacker_test

import (
	"flag"
	"os"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

var update = flag.Bool("update", false, "rewrite testdata/access.golden")

// access.golden lists each method with its access level, whether it reads, its
// input kind and the cache keys it evicts, so a change to any of them is a diff
// someone reads.
func TestAccessGolden(t *testing.T) {
	t.Parallel()
	var lines []string
	methods := queryv1.File_query_v1_judging_hacker_proto.Services().Get(0).Methods()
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

// Anonymous callers get nothing, a hacker gets nothing of the organisers', and a
// bug tester reads the claims but changes none.
func TestWhoMayCall(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.hacker("ada")
	r.staff("owen", "admin")
	r.staff("bea", "bug_tester")
	member := r.member(r.entry("Tide Pool", 1), "Grace", "grace@example.test", nil)
	ctx := t.Context()

	hackerCalls := map[string]func(c string) error{
		"MyClaim": func(c string) error {
			_, err := r.as(c).MyClaim(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceMyClaimRequest{HackathonId: r.hack}))
			return err
		},
		"Feedback": func(c string) error {
			_, err := r.as(c).Feedback(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceFeedbackRequest{HackathonId: r.hack}))
			return err
		},
	}
	for name, call := range hackerCalls {
		refused(t, name+" anonymous", call(""), connect.CodeUnauthenticated, "Not authenticated")
		if err := call("ada"); err != nil {
			t.Errorf("%s as a hacker: %v", name, err)
		}
	}

	admin := map[string]struct {
		write bool
		call  func(c string) error
	}{
		"ClaimOverview": {false, func(c string) error {
			_, err := r.as(c).ClaimOverview(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceClaimOverviewRequest{HackathonId: r.hack}))
			return err
		}},
		"ClaimLink": {true, func(c string) error {
			_, err := r.as(c).ClaimLink(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceClaimLinkRequest{HackathonId: r.hack, MemberId: member}))
			return err
		}},
		"SendClaimEmails": {true, func(c string) error {
			_, err := r.as(c).SendClaimEmails(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceSendClaimEmailsRequest{HackathonId: r.hack}))
			return err
		}},
	}
	for name, a := range admin {
		refused(t, name+" anonymous", a.call(""), connect.CodeUnauthenticated, "Not authenticated")
		refused(t, name+" as a hacker", a.call("ada"), connect.CodePermissionDenied, "Admin access required")
		if a.write {
			refused(t, name+" as a bug tester", a.call("bea"), connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")
		} else if err := a.call("bea"); err != nil {
			t.Errorf("%s as a bug tester: %v", name, err)
		}
		if err := a.call("owen"); err != nil {
			t.Errorf("%s as an admin: %v", name, err)
		}
	}
}

// Whoever takes part, takes part only when they are not banned from hackathons;
// reading what they already hold stays open.
func TestBannedHackerCannotTakePart(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.hacker("ada")
	r.ban("ada@gatech.edu")
	ctx := t.Context()
	const banned = "You can't take part in Hacklytics events. If you think this is a mistake, email hello@hacklytics.io."

	_, err := r.as("ada").ClaimByEmail(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceClaimByEmailRequest{HackathonId: r.hack, MemberId: r.member(r.entry("Tide Pool", 1), "Ada", "ada@gatech.edu", nil)}))
	refused(t, "ClaimByEmail", err, connect.CodePermissionDenied, banned)
	_, err = r.as("ada").ClaimByToken(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceClaimByTokenRequest{HackathonId: r.hack, Token: token(1)}))
	refused(t, "ClaimByToken", err, connect.CodePermissionDenied, banned)
	_, err = r.as("ada").Invite(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceInviteRequest{HackathonId: r.hack, Email: "grace@gatech.edu"}))
	refused(t, "Invite", err, connect.CodePermissionDenied, banned)

	if _, err := r.as("ada").MyClaim(ctx, connect.NewRequest(&queryv1.JudgingHackerServiceMyClaimRequest{HackathonId: r.hack})); err != nil {
		t.Errorf("a banned hacker can still read where they stand: %v", err)
	}
}
