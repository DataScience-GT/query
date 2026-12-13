// ports: packages/api/src/.internal-tests/judge-check-in.test.ts
// ports: packages/api/src/.internal-tests/staff-check-in.db.test.ts (a judge at the desk, and a judge who is no longer checked in)
package judgingdesk_test

import (
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/descriptorpb"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

const (
	notCheckedIn = judging.JudgeNotCheckedIn
	notOnRoster  = judging.JudgeNotOnRoster
	someID       = "40e8c254-6f71-4092-9da3-1e2f3a4b5c01"
)

// checkInWorld is an edition with General, one rating item and one open project.
type checkInWorld struct {
	*rig
	challenge, item, entry string
}

func newCheckInWorld(t *testing.T) *checkInWorld {
	r := newRig(t)
	w := &checkInWorld{rig: r}
	w.challenge = r.challenge("General", "unscheduled", true, nil)
	w.item = r.rubric("rating", "Impact", true, nil, 0)
	w.entry = r.entry("Open project", w.challenge)
	return w
}

// A member judge on the roster, checked in or not.
func (w *checkInWorld) member(name string, checkedIn bool) (string, string) {
	user := w.user(name)
	return user, w.memberJudge(user, name, checkedIn)
}

func (w *checkInWorld) save(user string) error {
	_, err := w.as(user).SaveDraft(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSaveDraftRequest{
		HackathonId: w.hack, EntryId: w.entry, ChallengeId: w.challenge, Ratings: map[string]int32{w.item: 4},
	}))
	return err
}

// Writes that only let go of what the judge holds, so they stay open.
var exits = map[string]bool{"LeaveRoom": true, "Heartbeat": true, "ReleaseGrading": true}

// Not a judge's write: the guest name gate, which refuses a member itself. And the
// room link scan, which is nobody's desk call.
var notAJudgeWrite = map[string]bool{"SetGuestName": true, "ActivateRoomLink": true, "Itinerary": true}

// body is a valid request for each write, as the JSON a browser sends.
func (w *checkInWorld) body(method string) string {
	hack := fmt.Sprintf(`"hackathonId":%q`, w.hack)
	with := func(fields string) string { return "{" + hack + "," + fields + "}" }
	entry, challenge := fmt.Sprintf("%q", w.entry), fmt.Sprintf("%q", w.challenge)
	ratings := fmt.Sprintf(`{%q:4}`, w.item)
	return map[string]string{
		"JoinRoom":                    with(fmt.Sprintf(`"roomId":%q`, someID)),
		"LeaveRoom":                   "{" + hack + "}",
		"Heartbeat":                   "{" + hack + "}",
		"StartGrading":                with(`"entryId":` + entry),
		"ReleaseGrading":              with(`"entryId":` + entry),
		"SaveDraft":                   with(`"entryId":` + entry + `,"challengeId":` + challenge + `,"ratings":` + ratings + `,"responses":{},"revision":0`),
		"Submit":                      with(`"entryId":` + entry + `,"challengeId":` + challenge + `,"ratings":` + ratings + `,"responses":{},"expectedRevision":0`),
		"DeliberationAddSection":      with(`"title":"Top three"`),
		"DeliberationRenameSection":   with(fmt.Sprintf(`"sectionId":%q,"title":"Top"`, someID)),
		"DeliberationRemoveSection":   with(fmt.Sprintf(`"sectionId":%q`, someID)),
		"DeliberationReorderSections": with(`"sectionIds":[]`),
		"DeliberationAdd":             with(fmt.Sprintf(`"sectionId":%q,"entryId":%q`, someID, someID)),
		"DeliberationRemove":          with(fmt.Sprintf(`"rowId":%q`, someID)),
		"DeliberationMove":            with(fmt.Sprintf(`"rowId":%q,"sectionId":%q`, someID, someID)),
		"DeliberationReorder":         with(fmt.Sprintf(`"sectionId":%q,"rowIds":[]`, someID)),
		"DeliberationSetNote":         with(fmt.Sprintf(`"rowId":%q,"note":"x"`, someID)),
	}[method]
}

func TestEveryDeskWriteIsRefusedBeforeCheckIn(t *testing.T) {
	t.Parallel()
	w := newCheckInWorld(t)
	user, _ := w.member("grace", false)

	var writes []string
	methods := queryv1.File_query_v1_judging_desk_proto.Services().Get(0).Methods()
	for i := range methods.Len() {
		md := methods.Get(i)
		if md.Options().(*descriptorpb.MethodOptions).GetIdempotencyLevel() != descriptorpb.MethodOptions_NO_SIDE_EFFECTS && !notAJudgeWrite[string(md.Name())] {
			writes = append(writes, string(md.Name()))
		}
	}

	t.Run("covers the grading and the shortlist writes", func(t *testing.T) {
		for _, want := range []string{"StartGrading", "SaveDraft", "Submit", "JoinRoom", "DeliberationAdd", "DeliberationSetNote"} {
			if !contains(writes, want) {
				t.Errorf("%s is not a write of the desk", want)
			}
		}
	})

	for _, method := range writes {
		procedure := "/query.v1.JudgingDeskService/" + method
		if exits[method] {
			t.Run(method+" stays open, so a judge can let go of what they hold", func(t *testing.T) {
				got := w.srv.Post(t, procedure, user, w.body(method))
				if got.Status != 200 {
					t.Errorf("got %d %v", got.Status, got.Body)
				}
			})
			continue
		}
		t.Run(method, func(t *testing.T) {
			body := w.body(method)
			if body == "" {
				t.Fatalf("%s is a write with no request here: name it as an exit or give it a body", method)
			}
			got := w.srv.Post(t, procedure, user, body)
			if got.Status != 403 || got.Body["message"] != notCheckedIn {
				t.Errorf("got %d %v", got.Status, got.Body)
			}
			for _, table := range []string{"judging_evaluation_draft", "judging_deliberation_section", "judging_presence"} {
				if n := w.count(`SELECT count(*)::int FROM ` + table); n != 0 {
					t.Errorf("%s holds %d rows", table, n)
				}
			}
		})
	}
	// The exits are writes too, so a typo in the set cannot hide one.
	for method := range exits {
		if !contains(writes, method) {
			t.Errorf("%s is not a write of the desk", method)
		}
	}
}

func contains(list []string, want string) bool {
	for _, got := range list {
		if strings.EqualFold(got, want) {
			return true
		}
	}
	return false
}

func TestSavingAGradeBeforeCheckIn(t *testing.T) {
	t.Parallel()
	t.Run("is refused for a member staff have not checked in, and writes nothing", func(t *testing.T) {
		w := newCheckInWorld(t)
		user, judge := w.member("grace", false)
		refusal(t, w.save(user), connect.CodePermissionDenied, notCheckedIn)
		if n := w.drafts(judge, w.entry); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("is refused for staff with no roster row, who have nothing to check in", func(t *testing.T) {
		w := newCheckInWorld(t)
		staff := w.user("staff")
		w.admin(staff, "admin")
		refusal(t, w.save(staff), connect.CodePermissionDenied, notOnRoster)
		if n := w.count(`SELECT count(*)::int FROM judging_evaluation_draft`); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("passes the gate once they are checked in", func(t *testing.T) {
		w := newCheckInWorld(t)
		user, _ := w.member("grace", true)
		if err := w.save(user); err != nil {
			t.Error(err)
		}
	})
}

func TestTheDeskBeforeCheckIn(t *testing.T) {
	t.Parallel()
	context := func(w *checkInWorld, user string) *queryv1.JudgingDeskServiceContextResponse {
		t.Helper()
		got, err := w.as(user).Context(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceContextRequest{HackathonId: w.hack}))
		if err != nil {
			t.Fatal(err)
		}
		return got.Msg
	}

	t.Run("still opens, and carries the pass id the judge shows", func(t *testing.T) {
		w := newCheckInWorld(t)
		user, _ := w.member("grace", false)
		got := context(w, user)
		if got.Kind != "member" || got.CheckIn.GetCheckedIn() || got.CheckIn.GetPassId() != w.rosterID(user) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("reports the judge checked in once staff have scanned them", func(t *testing.T) {
		w := newCheckInWorld(t)
		user, _ := w.member("grace", true)
		got := context(w, user)
		if !got.CheckIn.GetCheckedIn() || got.CheckIn.GetPassId() != w.rosterID(user) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("has no pass for staff with no roster row", func(t *testing.T) {
		w := newCheckInWorld(t)
		staff := w.user("staff")
		w.admin(staff, "admin")
		got := context(w, staff)
		if got.CheckIn == nil || got.CheckIn.GetCheckedIn() || got.CheckIn.PassId != nil {
			t.Errorf("got %v", got)
		}
	})
}

// A judge at the desk, as staff check them in and out.
func TestAJudgeAtTheDesk(t *testing.T) {
	t.Parallel()
	w := newCheckInWorld(t)
	user, judge := w.member("ada", false)
	start := func() error {
		_, err := w.as(user).StartGrading(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceStartGradingRequest{HackathonId: w.hack, EntryId: w.entry, ChallengeId: &w.challenge}))
		return err
	}

	t.Run("cannot start a project before staff check them in", func(t *testing.T) {
		refusal(t, start(), connect.CodePermissionDenied, "Check in at the registration desk before you start judging.")
		if n := w.drafts(judge, w.entry); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("can start the project once they are checked in, with no reload", func(t *testing.T) {
		w.checkIn(user, true)
		if err := start(); err != nil {
			t.Fatal(err)
		}
		got, err := w.as(user).Context(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceContextRequest{HackathonId: w.hack}))
		if err != nil || !got.Msg.CheckIn.GetCheckedIn() {
			t.Errorf("got %v, %v", got, err)
		}
	})

	t.Run("is refused again when staff undo the check-in, but may give back what they hold", func(t *testing.T) {
		w.checkIn(user, false)
		// The hold they took is theirs to give back, checked in or not.
		released, err := w.as(user).ReleaseGrading(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceReleaseGradingRequest{HackathonId: w.hack, EntryId: w.entry, ChallengeId: &w.challenge}))
		if err != nil || !released.Msg.Released {
			t.Errorf("got %v, %v", released, err)
		}
		refusal(t, start(), connect.CodePermissionDenied, notCheckedIn)
	})
}

// A judge who is no longer checked in keeps no seat by a heartbeat.
func TestAHeartbeatAfterCheckOut(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (*checkInWorld, string, string, string) {
		w := newCheckInWorld(t)
		user, judge := w.member("ada", true)
		room := w.room(w.challenge, "Seat room")
		w.sit(judge, room)
		return w, user, judge, room
	}
	beat := func(w *checkInWorld, user string) *queryv1.JudgingDeskServiceHeartbeatResponse {
		got, err := w.as(user).Heartbeat(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceHeartbeatRequest{HackathonId: w.hack}))
		if err != nil {
			w.t.Fatal(err)
		}
		return got.Msg
	}

	t.Run("keeps their seat alive with a heartbeat while they are checked in", func(t *testing.T) {
		w, user, judge, room := setup(t)
		if got := beat(w, user); got.GetRoomId() != room {
			t.Errorf("got %v", got)
		}
		if seats := w.seatsOf(judge); len(seats) != 1 {
			t.Errorf("seats: %v", seats)
		}
	})

	t.Run("is not kept in a room by a heartbeat that arrives after, and may still send it", func(t *testing.T) {
		w, user, judge, _ := setup(t)
		// The stamp goes without the seat, as when an undo raced a join.
		w.checkIn(user, false)
		if seats := w.seatsOf(judge); len(seats) != 1 {
			t.Fatalf("seats: %v", seats)
		}
		if got := beat(w, user); got.RoomId != nil {
			t.Errorf("got %v", got)
		}
		if seats := w.seatsOf(judge); len(seats) != 0 {
			t.Errorf("seats: %v", seats)
		}
	})
}
