// ports: none, new in the Go backend (the TypeScript desk tests did not cover these; spec is packages/api/src/routers/judging/desk/seating.ts)
package judgingdesk_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	validate "buf.build/gen/go/bufbuild/protovalidate/protocolbuffers/go/buf/validate"
	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/DataScience-GT/query/apps/api/internal/auth"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/judgingdesk"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
	"github.com/DataScience-GT/query/apps/api/internal/testdb"
)

// What the desk tells someone it cannot let in, word for word as the TypeScript
// router wrote it.
const (
	seatNotAJudge    = "Judge access needed. Sign in with the account an organizer approved as a judge, or scan the QR code at your judging room or table."
	seatNeedsName    = "Enter your name before you start judging."
	seatNotAdmitted  = "Waiting for an organizer to let you in."
	seatGuestsStay   = "Guest judges stay at the room or table their QR code opened."
	seatClosedRoom   = "That room or table is not open for judging. Pick another from the list."
	seatNotCheckedIn = "Check in at the registration desk before you start judging."
	seatNotRostered  = "You are not on this edition's judge roster. Ask an organizer to add you as a judge, then check in at the registration desk."
	seatUnknown      = "6f0c9a4e-2b1d-4c8a-9f3e-7a5d1b2c3e4f"
)

// seatWorld is an edition with judging open and four challenges: General, a sponsor's
// Acme Prize, and the group MLH Challenges holding Best Use of API.
type seatWorld struct {
	*rig
	name                       string
	general, acme, mlh, mlhAPI string
}

func newSeatWorld(t *testing.T) *seatWorld {
	t.Helper()
	r := newRig(t)
	w := &seatWorld{rig: r, name: r.id(`SELECT name FROM hackathon WHERE id = $1`, r.hack)}
	w.general = r.challenge("General", "scheduled", true, nil)
	w.acme = r.challenge("Acme Prize", "unscheduled", false, nil)
	w.mlh = r.group("MLH Challenges")
	w.mlhAPI = r.challenge("Best Use of API", "remote", false, &w.mlh)
	return w
}

type seatRoomRow struct {
	challenge, name, kind string
	building              *string
	order                 int
	archived              bool
}

// seatRoom is a room; an empty kind is a room rather than a table.
func (w *seatWorld) seatRoom(row seatRoomRow) string {
	return w.id(`INSERT INTO judging_room (hackathon_id, challenge_id, building_id, name, kind, display_order, archived_at)
		VALUES ($1, $2, $3, $4, COALESCE(NULLIF($5, ''), 'room'), $6, CASE WHEN $7 THEN now() END) RETURNING id`,
		w.hack, row.challenge, row.building, row.name, row.kind, row.order, row.archived)
}

func (w *seatWorld) building(name string) string {
	return w.id(`INSERT INTO judging_building (hackathon_id, name) VALUES ($1, $2) RETURNING id`, w.hack, name)
}

// otherRoom is an open room of another edition.
func (w *seatWorld) otherRoom() string {
	hack := w.id(`INSERT INTO hackathon (name, start_date, end_date) VALUES ($1, now() + interval '1 day', now() + interval '2 days') RETURNING id`,
		fmt.Sprintf("Other %d", next()))
	challenge := w.id(`INSERT INTO judging_challenge (hackathon_id, label, mode, is_general) VALUES ($1, 'General', 'scheduled', true) RETURNING id`, hack)
	return w.id(`INSERT INTO judging_room (hackathon_id, challenge_id, name) VALUES ($1, $2, 'Elsewhere') RETURNING id`, hack, challenge)
}

// seatReply is what a desk call came back with.
type seatReply[T any] struct {
	res T
	err error
}

func (r seatReply[T]) ok(t *testing.T) T {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.res
}

func (r seatReply[T]) refused(t *testing.T, code connect.Code, message string) {
	t.Helper()
	refusal(t, r.err, code, message)
}

func seatCall[Req, Res any](w *seatWorld, call func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req) seatReply[*Res] {
	res, err := call(w.t.Context(), connect.NewRequest(msg))
	if err != nil {
		return seatReply[*Res]{err: err}
	}
	return seatReply[*Res]{res: res.Msg}
}

func (w *seatWorld) context(c who) seatReply[*queryv1.JudgingDeskServiceContextResponse] {
	return seatCall(w, w.desk(c).Context, &queryv1.JudgingDeskServiceContextRequest{HackathonId: w.hack})
}

func (w *seatWorld) setName(c who, name string) seatReply[*queryv1.JudgingDeskServiceSetGuestNameResponse] {
	return seatCall(w, w.desk(c).SetGuestName, setName(w.hack, name))
}

func (w *seatWorld) rooms(c who) seatReply[*queryv1.JudgingDeskServiceRoomsResponse] {
	return seatCall(w, w.desk(c).Rooms, &queryv1.JudgingDeskServiceRoomsRequest{HackathonId: w.hack})
}

func (w *seatWorld) join(c who, room string) seatReply[*queryv1.JudgingDeskServiceJoinRoomResponse] {
	return seatCall(w, w.desk(c).JoinRoom, &queryv1.JudgingDeskServiceJoinRoomRequest{HackathonId: w.hack, RoomId: room})
}

func (w *seatWorld) leave(c who) seatReply[*queryv1.JudgingDeskServiceLeaveRoomResponse] {
	return seatCall(w, w.desk(c).LeaveRoom, &queryv1.JudgingDeskServiceLeaveRoomRequest{HackathonId: w.hack})
}

func (w *seatWorld) heartbeat(c who) seatReply[*queryv1.JudgingDeskServiceHeartbeatResponse] {
	return seatCall(w, w.desk(c).Heartbeat, &queryv1.JudgingDeskServiceHeartbeatRequest{HackathonId: w.hack})
}

func (w *seatWorld) announcements(c who) seatReply[*queryv1.JudgingDeskServiceAnnouncementsResponse] {
	return seatCall(w, w.desk(c).Announcements, &queryv1.JudgingDeskServiceAnnouncementsRequest{HackathonId: w.hack})
}

func (w *seatWorld) itinerary(c who) seatReply[*queryv1.JudgingDeskServiceItineraryResponse] {
	return seatCall(w, w.desk(c).Itinerary, &queryv1.JudgingDeskServiceItineraryRequest{HackathonId: w.hack})
}

func (w *seatWorld) activate(c who, link, sig string) seatReply[*queryv1.JudgingDeskServiceActivateRoomLinkResponse] {
	return seatCall(w, w.desk(c).ActivateRoomLink, &queryv1.JudgingDeskServiceActivateRoomLinkRequest{LinkId: link, Sig: sig})
}

func seatEqual(t *testing.T, got, want proto.Message) {
	t.Helper()
	if !proto.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", prototext.Format(got), prototext.Format(want))
	}
}

// seatNow is the server's clock in a call just made, which a test cannot name exactly.
func seatNow(t *testing.T, got *timestamppb.Timestamp) *timestamppb.Timestamp {
	t.Helper()
	if d := time.Since(got.AsTime()); d < -time.Second || d > time.Minute {
		t.Errorf("server_now is %v", got.AsTime())
	}
	return got
}

// seatInvalid fails the test unless err is an invalid-argument refusal whose only
// violation says message.
func seatInvalid(t *testing.T, err error, message string) {
	t.Helper()
	var messages []string
	if ce, ok := errors.AsType[*connect.Error](err); ok {
		for _, d := range ce.Details() {
			if v, derr := d.Value(); derr == nil {
				if vs, ok := v.(*validate.Violations); ok {
					for _, violation := range vs.GetViolations() {
						messages = append(messages, violation.GetMessage())
					}
				}
			}
		}
	}
	if connect.CodeOf(err) != connect.CodeInvalidArgument || !slices.Equal(messages, []string{message}) {
		t.Errorf("got %v %q, want invalid argument %q", err, messages, message)
	}
}

// seatPost sends body to a desk method as the guest, which the
// generated client cannot do for a method it does not know.
func seatPost(t *testing.T, r *rig, method, token, body string) rpctest.Reply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, r.srv.URL+"/query.v1.JudgingDeskService/"+method, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.JudgeGuestHeader, token)
	req.Header.Set("x-test-caller", r.accountOf(token))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out := rpctest.Reply{Status: res.StatusCode, Body: map[string]any{}}
	if err := json.NewDecoder(res.Body).Decode(&out.Body); err != nil {
		t.Fatalf("%s: decode reply: %v", method, err)
	}
	return out
}

func TestSeatDeskRefusesWhoIsNotAJudge(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	link := w.link(w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall"}))
	plain := w.user("plain")
	inactive := w.user("inactive")
	w.exec(`INSERT INTO judge (user_id, hackathon_id, name, is_active) VALUES ($1, $2, 'Inactive', false)`, inactive, w.hack)
	volunteer := w.user("volunteer")
	w.admin(volunteer, "volunteer")
	nameless := w.scan(link)
	waiting := w.arrive(link, "zoe")

	// One body that every method takes: a field a method does not know is dropped.
	body := fmt.Sprintf(`{"hackathonId":%q,"roomId":%[2]q,"entryId":%[2]q,"challengeId":%[2]q,"sectionId":%[2]q,"rowId":%[2]q,
		"sectionIds":[],"rowIds":[],"title":"Top","note":"x","displayName":"Ada","ratings":{},"responses":{},"revision":0,"expectedRevision":0}`, w.hack, seatUnknown)
	var methods []string
	all := queryv1.File_query_v1_judging_desk_proto.Services().Get(0).Methods()
	for i := range all.Len() {
		if name := string(all.Get(i).Name()); name != "ActivateRoomLink" {
			methods = append(methods, name)
		}
	}

	// Context and SetGuestName are for a guest who has no name or no admission yet.
	gate := []string{"Context", "SetGuestName"}
	for _, c := range []struct {
		name          string
		who           who
		open          []string
		code, message string
	}{
		{"a signed-out caller", who{}, nil, "unauthenticated", seatNotAJudge},
		{"a signed-in user who is not a judge", who{user: plain}, nil, "unauthenticated", seatNotAJudge},
		{"a judge whose roster row is not active", who{user: inactive}, nil, "unauthenticated", seatNotAJudge},
		{"a volunteer, who is not staff", who{user: volunteer}, nil, "unauthenticated", seatNotAJudge},
		{"a guest with no name yet", who{guest: nameless.token}, gate, "unauthenticated", seatNeedsName},
		{"a guest an organizer has not let in", who{guest: waiting.token}, gate, "permission_denied", seatNotAdmitted},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, method := range methods {
				if slices.Contains(c.open, method) {
					continue
				}
				var got rpctest.Reply
				if c.who.guest != "" {
					got = seatPost(t, w.rig, method, c.who.guest, body)
				} else {
					got = w.srv.Post(t, "/query.v1.JudgingDeskService/"+method, c.who.user, body)
				}
				if got.Body["code"] != c.code || got.Body["message"] != c.message {
					t.Errorf("%s: got %d %v", method, got.Status, got.Body)
				}
			}
		})
	}
}

func TestSeatContextForEachKindOfCaller(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	klaus := w.building("Klaus")
	hall := w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall", kind: "table", building: &klaus})
	link := w.link(hall)
	room := &queryv1.JudgingDeskServiceRoom{Id: hall, Name: "Hall", Kind: "table", BuildingName: new("Klaus"), ChallengeId: w.general, ChallengeLabel: "General", Mode: "scheduled"}

	nameless := w.scan(link)
	waiting := w.arrive(link, "zoe")
	let := w.arrive(link, "yan")
	w.admit(let, w.user("organizer"))
	ada, adaJudge := w.checkedInJudge("ada")
	bea := w.user("bea")
	w.memberJudge(bea, "bea", false)
	cy, cyJudge := w.checkedInJudge("cy")
	w.sit(cyJudge, hall)
	sam := w.user("sam")
	w.admin(sam, "admin")

	for _, c := range []struct {
		name string
		who  who
		want func(*queryv1.JudgingDeskServiceContextResponse)
	}{
		{"a guest with no name yet", who{guest: nameless.token}, func(r *queryv1.JudgingDeskServiceContextResponse) {
			r.Kind, r.NeedsName = "guest", true
		}},
		{"a guest an organizer has not let in", who{guest: waiting.token}, func(r *queryv1.JudgingDeskServiceContextResponse) {
			r.Kind, r.Judge = "guest", &queryv1.JudgingDeskServiceJudge{Id: waiting.judge, DisplayName: "zoe"}
		}},
		{"a guest an organizer let in", who{guest: let.token}, func(r *queryv1.JudgingDeskServiceContextResponse) {
			r.Kind, r.Admitted, r.Judge = "guest", true, &queryv1.JudgingDeskServiceJudge{Id: let.judge, DisplayName: "yan"}
		}},
		{"a member staff have checked in", who{user: ada}, func(r *queryv1.JudgingDeskServiceContextResponse) {
			r.Kind, r.Admitted, r.Room = "member", true, nil
			r.CheckIn = &queryv1.JudgingDeskServiceCheckIn{CheckedIn: true, PassId: new(w.rosterID(ada))}
			r.Judge = &queryv1.JudgingDeskServiceJudge{Id: adaJudge, DisplayName: "ada"}
		}},
		{"a member staff have not checked in", who{user: bea}, func(r *queryv1.JudgingDeskServiceContextResponse) {
			r.Kind, r.Admitted, r.Room = "member", true, nil
			r.CheckIn = &queryv1.JudgingDeskServiceCheckIn{PassId: new(w.rosterID(bea))}
			r.Judge = &queryv1.JudgingDeskServiceJudge{Id: w.id(`SELECT id FROM judging_judge WHERE user_id = $1`, bea), DisplayName: "bea"}
		}},
		{"a member seated in a room", who{user: cy}, func(r *queryv1.JudgingDeskServiceContextResponse) {
			r.Kind, r.Admitted = "member", true
			r.CheckIn = &queryv1.JudgingDeskServiceCheckIn{CheckedIn: true, PassId: new(w.rosterID(cy))}
			r.Judge = &queryv1.JudgingDeskServiceJudge{Id: cyJudge, DisplayName: "cy"}
		}},
		{"staff with no roster row", who{user: sam}, func(r *queryv1.JudgingDeskServiceContextResponse) {
			r.Kind, r.Admitted, r.Room = "member", true, nil
			r.CheckIn = &queryv1.JudgingDeskServiceCheckIn{}
			r.Judge = &queryv1.JudgingDeskServiceJudge{Id: w.id(`SELECT id FROM judging_judge WHERE user_id = $1`, sam), DisplayName: "Judge"}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := w.context(c.who).ok(t)
			want := &queryv1.JudgingDeskServiceContextResponse{
				Hackathon: &queryv1.JudgingDeskServiceHackathon{Id: w.hack, Name: w.name}, State: "open", Room: room, ServerNow: seatNow(t, res.ServerNow),
				Challenges: []*queryv1.JudgingDeskServiceContextChallenge{{Id: w.general, Label: "General", IsGeneral: true, Mode: "scheduled"}},
			}
			c.want(want)
			seatEqual(t, res, want)
		})
	}
}

func TestSeatContextListsTheChallengesTheCallerMayPick(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	acmeRoom := w.seatRoom(seatRoomRow{challenge: w.acme, name: "Acme table"})
	mlhRoom := w.seatRoom(seatRoomRow{challenge: w.mlh, name: "MLH table"})
	acmeView := &queryv1.JudgingDeskServiceRoom{Id: acmeRoom, Name: "Acme table", Kind: "room", ChallengeId: w.acme, ChallengeLabel: "Acme Prize", Mode: "unscheduled"}
	mlhView := &queryv1.JudgingDeskServiceRoom{Id: mlhRoom, Name: "MLH table", Kind: "room", ChallengeId: w.mlh, ChallengeLabel: "MLH Challenges", Mode: "unscheduled"}
	// A child is judged the way its group is: Best Use of API says remote itself.
	byLabel := map[string]*queryv1.JudgingDeskServiceContextChallenge{
		"General":         {Id: w.general, Label: "General", IsGeneral: true, Mode: "scheduled"},
		"Acme Prize":      {Id: w.acme, Label: "Acme Prize", Mode: "unscheduled"},
		"MLH Challenges":  {Id: w.mlh, Label: "MLH Challenges", IsGroup: true, Mode: "unscheduled"},
		"Best Use of API": {Id: w.mlhAPI, Label: "Best Use of API", ParentId: &w.mlh, Mode: "unscheduled"},
	}

	free, _ := w.checkedInJudge("free")
	atAcme, atAcmeJudge := w.checkedInJudge("atacme")
	w.sit(atAcmeJudge, acmeRoom)
	atMLH, atMLHJudge := w.checkedInJudge("atmlh")
	w.sit(atMLHJudge, mlhRoom)

	for _, c := range []struct {
		name   string
		who    who
		room   *queryv1.JudgingDeskServiceRoom
		labels []string
	}{
		{"a table judge with no seat sees General's", who{user: free}, nil, []string{"General"}},
		{"a table judge seated at a sponsor's room adds the sponsor's", who{user: atAcme}, acmeView, []string{"Acme Prize", "General"}},
		{"a table judge seated at a group's room adds the group and its children", who{user: atMLH}, mlhView, []string{"Best Use of API", "General", "MLH Challenges"}},
		{"a guest sees only their room's challenge", who{guest: w.guestAt(acmeRoom, "gus").token}, acmeView, []string{"Acme Prize"}},
		{"a guest at a group's room sees the group and its children", who{guest: w.guestAt(mlhRoom, "mia").token}, mlhView, []string{"Best Use of API", "MLH Challenges"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := w.context(c.who).ok(t)
			var want []*queryv1.JudgingDeskServiceContextChallenge
			for _, label := range c.labels {
				want = append(want, byLabel[label])
			}
			seatEqual(t, &queryv1.JudgingDeskServiceContextResponse{Room: got.Room, Challenges: got.Challenges}, &queryv1.JudgingDeskServiceContextResponse{Room: c.room, Challenges: want})
		})
	}
}

func TestSeatContextTellsWhereJudgingStands(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	ada, _ := w.checkedInJudge("ada")
	guest := w.guestAt(w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall"}), "gus")

	for _, c := range []struct {
		name, config string
		state        string
		members      bool
	}{
		{"open, scores hidden", `UPDATE judging_config SET state = 'open', show_all_scores = false WHERE hackathon_id = $1`, "open", false},
		{"closed, scores shown", `UPDATE judging_config SET state = 'closed', show_all_scores = true WHERE hackathon_id = $1`, "closed", true},
		{"no config row yet is a draft", `DELETE FROM judging_config WHERE hackathon_id = $1`, "draft", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w.exec(c.config, w.hack)
			member := w.context(who{user: ada}).ok(t)
			if member.State != c.state || member.ShowAllScores != c.members {
				t.Errorf("member: %q, all scores %v", member.State, member.ShowAllScores)
			}
			// Scores are for table judges: a guest is told the state only.
			if got := w.context(who{guest: guest.token}).ok(t); got.State != c.state || got.ShowAllScores {
				t.Errorf("guest: %q, all scores %v", got.State, got.ShowAllScores)
			}
		})
	}
}

func TestSeatContextSubmitsTheJudgesDueDraftsFirst(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	item := w.rubric("rating", "Impact", true, nil, 0)
	hall := w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall"})
	entry := w.entry("Project", w.general)
	appointment := w.appointment(w.schedule(2, 6), entry, w.general, hall, minutesAgo(30), minutesAgo(20), nil)
	ada, adaJudge := w.checkedInJudge("ada")
	due := minutesAgo(20)
	w.draft(draftOf{judge: adaJudge, entry: entry, challenge: w.general, appointment: &appointment, ratings: fmt.Sprintf(`{%q: 4}`, item), deadline: &due, updatedAt: minutesAgo(25)})
	submitted := func() int {
		return w.count(`SELECT count(*)::int FROM judging_evaluation e JOIN judging_evaluation_rating r ON r.evaluation_id = e.id
			WHERE e.judge_id = $1 AND e.entry_id = $2 AND r.item_id = $3 AND r.value = 4`, adaJudge, entry, item)
	}

	// Someone who is not a judge reads the desk without settling another judge's draft.
	w.context(who{guest: w.scan(w.link(hall)).token}).ok(t)
	if submitted() != 0 || w.drafts(adaJudge, entry) != 1 {
		t.Fatal("a guest with no name settled a draft")
	}

	w.context(who{user: ada}).ok(t)
	if submitted() != 1 || w.drafts(adaJudge, entry) != 0 {
		t.Errorf("submitted %d evaluations, %d drafts left", submitted(), w.drafts(adaJudge, entry))
	}
}

// seatHookDB calls before ahead of each single-row read, as if another request had
// committed between two of the desk's reads.
type seatHookDB struct {
	judgingdesk.DB
	before func(sql string)
}

func (d seatHookDB) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	d.before(sql)
	return d.DB.QueryRow(ctx, sql, args...)
}

// Nobody can reach the desk of an edition that never existed, and the judge rows of a
// deleted one go with it, so the edition goes between the desk's reads.
func TestSeatContextOfAHackathonDeletedMeanwhile(t *testing.T) {
	t.Parallel()
	pool, _ := testdb.New(t)
	var hack string
	r := newRigOn(t, pool, seatHookDB{DB: pool, before: func(sql string) {
		if strings.Contains(sql, "FROM hackathon WHERE id") {
			if _, err := pool.Exec(t.Context(), `DELETE FROM hackathon WHERE id = $1`, hack); err != nil {
				t.Errorf("delete the edition: %v", err)
			}
		}
	}})
	hack = r.hack
	ada, _ := r.checkedInJudge("ada")

	_, err := r.as(ada).Context(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceContextRequest{HackathonId: r.hack}))
	refusal(t, err, connect.CodeNotFound, "That hackathon does not exist. Open the desk from the judging page.")
}

func TestSeatSetGuestName(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	hall := w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall"})
	link := w.link(hall)
	guestJudges := func() int {
		return w.count(`SELECT count(*)::int FROM judging_judge WHERE hackathon_id = $1 AND kind = 'guest'`, w.hack)
	}
	emoji := "\U0001F600" // two UTF-16 code units

	t.Run("keeps the name trimmed, on one line", func(t *testing.T) {
		for _, c := range []struct{ typed, saved string }{
			{"  Ada   Lovelace ", "Ada Lovelace"},
			{"Ada\t \nLovelace", "Ada Lovelace"},
			{" " + strings.Repeat("x", 80) + " ", strings.Repeat("x", 80)},
			{strings.Repeat(emoji, 40), strings.Repeat(emoji, 40)},
		} {
			res := w.setName(who{guest: w.scan(link).token}, c.typed).ok(t)
			if res.DisplayName != c.saved {
				t.Errorf("%q: saved %q", c.typed, res.DisplayName)
			}
			if saved := w.id(`SELECT display_name FROM judging_judge WHERE id = $1 AND kind = 'guest'`, res.JudgeId); saved != c.saved {
				t.Errorf("%q: the judge row says %q", c.typed, saved)
			}
		}
	})

	t.Run("refuses a name that is empty or over 80 characters", func(t *testing.T) {
		g, before := w.scan(link), guestJudges()
		for _, c := range []struct{ typed, message string }{
			{"", "Enter your name."},
			{" \t\n  ", "Enter your name."},
			{strings.Repeat("x", 81), "Keep your name under 80 characters."},
			{strings.Repeat(emoji, 40) + "x", "Keep your name under 80 characters."},
		} {
			seatInvalid(t, w.setName(who{guest: g.token}, c.typed).err, c.message)
		}
		if guestJudges() != before {
			t.Error("a refused name made a judge")
		}
	})

	t.Run("a second call returns the judge the first made", func(t *testing.T) {
		g := w.scan(link)
		first := w.setName(who{guest: g.token}, "Ada").ok(t)
		again := w.setName(who{guest: g.token}, "Someone else").ok(t)
		if again.JudgeId != first.JudgeId || again.DisplayName != "Ada" {
			t.Errorf("first %v, again %v", first, again)
		}
		if w.count(`SELECT count(*)::int FROM judging_guest_session WHERE id = $1 AND judge_id = $2`, g.session, first.JudgeId) != 1 {
			t.Error("the session does not hold the judge")
		}
	})

	t.Run("seats the guest in their room only once an organizer has let them in", func(t *testing.T) {
		waiting, let := w.scan(link), w.scan(link)
		w.admit(let, w.user("organizer"))
		a := w.setName(who{guest: waiting.token}, "Ada").ok(t)
		b := w.setName(who{guest: let.token}, "Bo").ok(t)
		if seats := w.seatsOf(a.JudgeId); len(seats) != 0 {
			t.Errorf("a guest nobody let in sits in %v", seats)
		}
		if seats := w.seatsOf(b.JudgeId); !slices.Equal(seats, []string{hall}) {
			t.Errorf("a guest let in sits in %v", seats)
		}
	})

	t.Run("refuses a member judge, who has no guest name to set", func(t *testing.T) {
		ada, _ := w.checkedInJudge("ada")
		w.setName(who{user: ada}, "Ada").refused(t, connect.CodeInvalidArgument, "You are signed in as a judge, so there is no guest name to set.")
		// The name is checked first, as the router checked its input before its handler.
		seatInvalid(t, w.setName(who{user: ada}, " ").err, "Enter your name.")
	})

	t.Run("checks who is calling before the name", func(t *testing.T) {
		w.setName(who{}, " ").refused(t, connect.CodeUnauthenticated, seatNotAJudge)
	})
}

func TestSeatRooms(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	klaus := w.building("Klaus")
	zed := w.seatRoom(seatRoomRow{challenge: w.mlhAPI, name: "Zed"})
	alpha := w.seatRoom(seatRoomRow{challenge: w.acme, name: "Alpha", kind: "table", building: &klaus, order: 1})
	beta := w.seatRoom(seatRoomRow{challenge: w.general, name: "Beta", order: 1})
	w.seatRoom(seatRoomRow{challenge: w.general, name: "Old", archived: true})
	w.otherRoom()
	// A room serving a child is judged the way its group is.
	zedView := &queryv1.JudgingDeskServiceRoom{Id: zed, Name: "Zed", Kind: "room", ChallengeId: w.mlhAPI, ChallengeLabel: "Best Use of API", Mode: "unscheduled"}
	alphaView := &queryv1.JudgingDeskServiceRoom{Id: alpha, Name: "Alpha", Kind: "table", BuildingName: new("Klaus"), ChallengeId: w.acme, ChallengeLabel: "Acme Prize", Mode: "unscheduled"}
	betaView := &queryv1.JudgingDeskServiceRoom{Id: beta, Name: "Beta", Kind: "room", ChallengeId: w.general, ChallengeLabel: "General", Mode: "scheduled"}
	yours := func(rooms ...*queryv1.JudgingDeskServiceRoom) []*queryv1.JudgingDeskServiceRoom {
		var out []*queryv1.JudgingDeskServiceRoom
		for _, room := range []*queryv1.JudgingDeskServiceRoom{zedView, alphaView, betaView} {
			c := proto.Clone(room).(*queryv1.JudgingDeskServiceRoom)
			c.YourTrack = slices.ContainsFunc(rooms, func(r *queryv1.JudgingDeskServiceRoom) bool { return r.Id == c.Id })
			out = append(out, c)
		}
		return out
	}

	t.Run("a member sees every open room of the edition by display order, then name", func(t *testing.T) {
		ada, _ := w.checkedInJudge("ada")
		seatEqual(t, w.rooms(who{user: ada}).ok(t), &queryv1.JudgingDeskServiceRoomsResponse{Rooms: yours()})
	})

	t.Run("names the room they sit in", func(t *testing.T) {
		bo, boJudge := w.checkedInJudge("bo")
		w.sit(boJudge, alpha)
		seatEqual(t, w.rooms(who{user: bo}).ok(t), &queryv1.JudgingDeskServiceRoomsResponse{CurrentRoomId: &alpha, Rooms: yours()})
	})

	t.Run("marks the rooms that serve the track they applied for, by challenge or group, ignoring case and spacing", func(t *testing.T) {
		for i, c := range []struct {
			track string
			rooms []*queryv1.JudgingDeskServiceRoom
		}{
			{"  mlh   CHALLENGES ", []*queryv1.JudgingDeskServiceRoom{zedView}},
			{"acme prize", []*queryv1.JudgingDeskServiceRoom{alphaView}},
			{"General", []*queryv1.JudgingDeskServiceRoom{betaView}},
			{"Nothing here", nil},
		} {
			user, _ := w.checkedInJudge(fmt.Sprintf("track%d", i))
			w.exec(`INSERT INTO judge_assignment (judge_id, hackathon_id, track) VALUES ($1, $2, $3)`, w.rosterID(user), w.hack, c.track)
			seatEqual(t, w.rooms(who{user: user}).ok(t), &queryv1.JudgingDeskServiceRoomsResponse{Rooms: yours(c.rooms...)})
		}
	})

	t.Run("a guest sees only the room their code opened", func(t *testing.T) {
		g := w.guestAt(beta, "gus")
		seatEqual(t, w.rooms(who{guest: g.token}).ok(t), &queryv1.JudgingDeskServiceRoomsResponse{CurrentRoomId: &beta, Rooms: []*queryv1.JudgingDeskServiceRoom{betaView}})
	})
}

func TestSeatJoinRoom(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	north := w.seatRoom(seatRoomRow{challenge: w.general, name: "North"})
	south := w.seatRoom(seatRoomRow{challenge: w.general, name: "South"})

	t.Run("seats a member, and moves them from one room to the next", func(t *testing.T) {
		ada, adaJudge := w.checkedInJudge("ada")
		rows := func() int { return w.count(`SELECT count(*)::int FROM judging_presence WHERE judge_id = $1`, adaJudge) }
		for _, c := range []struct {
			room string
			rows int
		}{{north, 1}, {south, 2}, {south, 2}} {
			if got := w.join(who{user: ada}, c.room).ok(t); got.RoomId != c.room {
				t.Errorf("joined %v", got)
			}
			if seats := w.seatsOf(adaJudge); !slices.Equal(seats, []string{c.room}) || rows() != c.rows {
				t.Errorf("after joining %s: sits in %v, %d seats on record", c.room, seats, rows())
			}
		}
	})

	t.Run("refuses a room that is not open for judging", func(t *testing.T) {
		bo, boJudge := w.checkedInJudge("bo")
		for name, room := range map[string]string{
			"an archived room":          w.seatRoom(seatRoomRow{challenge: w.general, name: "Old", archived: true}),
			"a room of another edition": w.otherRoom(),
			"no such room":              seatUnknown,
		} {
			w.join(who{user: bo}, room).refused(t, connect.CodeNotFound, seatClosedRoom)
			if seats := w.seatsOf(boJudge); len(seats) != 0 {
				t.Errorf("%s: sits in %v", name, seats)
			}
		}
	})

	t.Run("refuses a guest, who stays where their code opened", func(t *testing.T) {
		g := w.guestAt(north, "gus")
		w.join(who{guest: g.token}, south).refused(t, connect.CodePermissionDenied, seatGuestsStay)
		if seats := w.seatsOf(g.judge); !slices.Equal(seats, []string{north}) {
			t.Errorf("sits in %v", seats)
		}
	})

	t.Run("needs the member to be checked in, or on the roster", func(t *testing.T) {
		unchecked := w.user("unchecked")
		w.memberJudge(unchecked, "unchecked", false)
		staff := w.user("staff")
		w.admin(staff, "admin")
		before := w.count(`SELECT count(*)::int FROM judging_presence`)
		w.join(who{user: unchecked}, north).refused(t, connect.CodePermissionDenied, seatNotCheckedIn)
		w.join(who{user: staff}, north).refused(t, connect.CodePermissionDenied, seatNotRostered)
		if w.count(`SELECT count(*)::int FROM judging_presence`) != before {
			t.Error("a refused judge was seated")
		}
	})
}

func TestSeatLeaveRoom(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	hall := w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall"})

	t.Run("ends the member's seat, once", func(t *testing.T) {
		ada, adaJudge := w.checkedInJudge("ada")
		w.sit(adaJudge, hall)
		if !w.leave(who{user: ada}).ok(t).Left || len(w.seatsOf(adaJudge)) != 0 {
			t.Error("the seat was not ended")
		}
		if w.leave(who{user: ada}).ok(t).Left {
			t.Error("left a seat they no longer held")
		}
	})

	t.Run("a judge whose check-in was undone can still leave", func(t *testing.T) {
		bo, boJudge := w.checkedInJudge("bo")
		w.sit(boJudge, hall)
		w.checkIn(bo, false)
		if !w.leave(who{user: bo}).ok(t).Left || len(w.seatsOf(boJudge)) != 0 {
			t.Error("the seat was not ended")
		}
	})

	t.Run("refuses a guest, who stays where their code opened", func(t *testing.T) {
		g := w.guestAt(hall, "gus")
		w.leave(who{guest: g.token}).refused(t, connect.CodePermissionDenied, seatGuestsStay)
		if len(w.seatsOf(g.judge)) != 1 {
			t.Error("the guest's seat was ended")
		}
	})
}

func TestSeatHeartbeat(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	hall := w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall"})
	// stale ages the seat, so a fresh one after the call is the call's doing.
	stale := func(judge string) {
		w.exec(`UPDATE judging_presence SET last_seen_at = now() - interval '10 minutes' WHERE judge_id = $1`, judge)
	}
	fresh := func(judge string) bool {
		return w.count(`SELECT count(*)::int FROM judging_presence WHERE judge_id = $1 AND left_at IS NULL AND last_seen_at > now() - interval '1 minute'`, judge) == 1
	}

	t.Run("keeps a member's seat alive and says which room it is", func(t *testing.T) {
		ada, adaJudge := w.checkedInJudge("ada")
		w.sit(adaJudge, hall)
		stale(adaJudge)
		if got := w.heartbeat(who{user: ada}).ok(t); got.GetRoomId() != hall || !fresh(adaJudge) {
			t.Errorf("room %v, seat fresh %v", got.RoomId, fresh(adaJudge))
		}
	})

	t.Run("names no room for a member with no seat", func(t *testing.T) {
		bo, _ := w.checkedInJudge("bo")
		if got := w.heartbeat(who{user: bo}).ok(t); got.RoomId != nil {
			t.Errorf("room %v", *got.RoomId)
		}
	})

	t.Run("keeps a guest's seat alive", func(t *testing.T) {
		g := w.guestAt(hall, "gus")
		stale(g.judge)
		if got := w.heartbeat(who{guest: g.token}).ok(t); got.GetRoomId() != hall || !fresh(g.judge) {
			t.Errorf("room %v, seat fresh %v", got.RoomId, fresh(g.judge))
		}
	})

	t.Run("ends the seat of a member whose check-in was undone, instead of keeping it", func(t *testing.T) {
		cy, cyJudge := w.checkedInJudge("cy")
		w.sit(cyJudge, hall)
		w.checkIn(cy, false)
		if got := w.heartbeat(who{user: cy}).ok(t); got.RoomId != nil || len(w.seatsOf(cyJudge)) != 0 {
			t.Errorf("room %v, sits in %v", got.RoomId, w.seatsOf(cyJudge))
		}
	})
}

func TestSeatAnnouncements(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	roomA := w.seatRoom(seatRoomRow{challenge: w.general, name: "Room A"})
	roomB := w.seatRoom(seatRoomRow{challenge: w.general, name: "Room B"})
	closed := w.seatRoom(seatRoomRow{challenge: w.general, name: "Closed", archived: true})
	// An edition and a room have one live message each. Room A's is older than the
	// edition's, and each has a cleared one before it.
	created := map[string]time.Time{}
	for _, n := range []struct {
		message         string
		room            *string
		ago             int
		urgent, cleared bool
	}{
		{"Old lunch", nil, 90, false, true},
		{"Old Room A", &roomA, 80, false, true},
		{"Room A", &roomA, 60, true, false},
		{"Room B", &roomB, 45, false, false},
		{"Lunch at noon", nil, 30, false, false},
		{"Closing time", &closed, 20, false, false},
	} {
		created[n.message] = minutesAgo(n.ago).Truncate(time.Millisecond)
		w.exec(`INSERT INTO judging_announcement (hackathon_id, room_id, message, is_urgent, created_at, cleared_at)
			VALUES ($1, $2, $3, $4, $5, CASE WHEN $6 THEN now() END)`, w.hack, n.room, n.message, n.urgent, created[n.message], n.cleared)
	}
	messages := func(who who) []string {
		var out []string
		for _, item := range w.announcements(who).ok(t).Items {
			out = append(out, item.Message)
		}
		return out
	}
	member := func(name, room string) who {
		user, judge := w.checkedInJudge(name)
		if room != "" {
			w.sit(judge, room)
		}
		return who{user: user}
	}
	atA, atNowhere, atClosed := member("ada", roomA), member("bo", ""), member("cy", closed)
	guest := who{guest: w.guestAt(roomA, "gus").token}

	t.Run("a member sees the edition's message, then their room's, and not a cleared one", func(t *testing.T) {
		res := w.announcements(atA).ok(t)
		seatEqual(t, res, &queryv1.JudgingDeskServiceAnnouncementsResponse{Items: []*queryv1.JudgingDeskServiceAnnouncement{
			{
				Id: w.id(`SELECT id FROM judging_announcement WHERE message = 'Lunch at noon'`), Message: "Lunch at noon",
				CreatedAt: timestamppb.New(created["Lunch at noon"]),
			},
			{
				Id: w.id(`SELECT id FROM judging_announcement WHERE message = 'Room A'`), Message: "Room A", IsUrgent: true,
				RoomId: &roomA, RoomName: new("Room A"), CreatedAt: timestamppb.New(created["Room A"]),
			},
		}})
	})

	t.Run("another room's message is not shown, and a member with no seat sees the edition's only", func(t *testing.T) {
		if got := messages(atNowhere); !slices.Equal(got, []string{"Lunch at noon"}) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("a seat in a room since archived still shows that room's message", func(t *testing.T) {
		if got := messages(atClosed); !slices.Equal(got, []string{"Lunch at noon", "Closing time"}) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("a guest sees only what organizers marked for guests", func(t *testing.T) {
		if got := messages(guest); !slices.Equal(got, []string{"Lunch at noon", "Room A"}) {
			t.Errorf("both marked: got %v", got)
		}
		w.exec(`UPDATE judging_announcement SET include_guests = false WHERE message = 'Lunch at noon'`)
		if got := messages(guest); !slices.Equal(got, []string{"Room A"}) {
			t.Errorf("edition's message not marked: got %v", got)
		}
		w.exec(`UPDATE judging_announcement SET include_guests = false WHERE message = 'Room A'`)
		if got := messages(guest); len(got) != 0 {
			t.Errorf("neither marked: got %v", got)
		}
		if got := messages(atA); !slices.Equal(got, []string{"Lunch at noon", "Room A"}) {
			t.Errorf("a member still sees both: got %v", got)
		}
	})
}

func TestSeatItinerary(t *testing.T) {
	t.Parallel()
	t.Run("is empty before a schedule is saved, and still asks for a re-balance", func(t *testing.T) {
		w := newSeatWorld(t)
		ada, _ := w.checkedInJudge("ada")
		got := w.itinerary(who{user: ada}).ok(t)
		seatEqual(t, got, &queryv1.JudgingDeskServiceItineraryResponse{ServerNow: seatNow(t, got.ServerNow)})
		if !slices.Equal(*w.rebalanced, []string{w.hack}) {
			t.Errorf("re-balanced %v", *w.rebalanced)
		}
	})

	t.Run("lists the judge's presentations that have not ended, soonest first", func(t *testing.T) {
		w := newSeatWorld(t)
		klaus := w.building("Klaus")
		hall := w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall", building: &klaus})
		table := w.seatRoom(seatRoomRow{challenge: w.general, name: "Table 4", kind: "table"})
		schedule := w.schedule(2, 6)
		ada, adaJudge := w.checkedInJudge("ada")
		bo, boJudge := w.checkedInJudge("bo")
		w.sit(adaJudge, hall)
		at := func(minutes int) time.Time { return minutesAhead(minutes).Truncate(time.Millisecond) }
		slot := func(title, room string, starts, deadline time.Time, judge *string) (entry, appointment string) {
			entry = w.entry(title, w.general)
			return entry, w.appointment(schedule, entry, w.general, room, starts, deadline, judge)
		}

		alphaStart, alphaDeadline := at(30), at(40)
		alpha, alphaAt := slot("Alpha", hall, alphaStart, alphaDeadline, &adaJudge)
		betaStart, betaDeadline := at(-5), at(5)
		beta, betaAt := slot("Beta", table, betaStart, betaDeadline, &adaJudge)
		slot("Ended", table, at(-15), at(-5), &adaJudge)
		_, deltaAt := slot("Delta", hall, at(10), at(20), &boJudge)
		slot("Unassigned", hall, at(12), at(22), nil) // Not at(10): Delta holds that slot in hall, and two clock reads can land in the same millisecond.
		withdrawn, _ := slot("Withdrawn", hall, at(15), at(25), &adaJudge)
		w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, withdrawn)
		// Alpha is graded, and another judge holds Beta.
		w.evaluation(boJudge, alpha, w.general)
		w.draft(draftOf{judge: boJudge, entry: beta, challenge: w.general})

		got := w.itinerary(who{user: ada}).ok(t)
		seatEqual(t, got, &queryv1.JudgingDeskServiceItineraryResponse{
			ServerNow: seatNow(t, got.ServerNow),
			Presentations: []*queryv1.JudgingDeskServiceItineraryItem{
				{
					Id: betaAt, EntryId: beta, ChallengeId: w.general, Title: "Beta", RoomId: table, RoomName: "Table 4", RoomKind: "table",
					StartsAt: timestamppb.New(betaStart), DeadlineAt: timestamppb.New(betaDeadline), ChallengeLabel: "General", TakenOver: true,
				},
				{
					Id: alphaAt, EntryId: alpha, ChallengeId: w.general, Title: "Alpha", RoomId: hall, RoomName: "Hall", RoomKind: "room", BuildingName: new("Klaus"),
					StartsAt: timestamppb.New(alphaStart), DeadlineAt: timestamppb.New(alphaDeadline), ChallengeLabel: "General", Graded: true, InRoom: true,
				},
			},
		})
		if !slices.Equal(*w.rebalanced, []string{w.hack}) {
			t.Errorf("re-balanced %v", *w.rebalanced)
		}

		if theirs := w.itinerary(who{user: bo}).ok(t); len(theirs.Presentations) != 1 || theirs.Presentations[0].Id != deltaAt {
			t.Errorf("another judge's presentations: %v", theirs.Presentations)
		}
	})
}

func TestSeatActivateRoomLink(t *testing.T) {
	t.Parallel()
	w := newSeatWorld(t)
	hall := w.seatRoom(seatRoomRow{challenge: w.general, name: "Hall"})
	link := w.link(hall)
	signer, err := judging.NewSigner(secret)
	if err != nil {
		t.Fatal(err)
	}
	sessions := func() int { return w.count(`SELECT count(*)::int FROM judging_guest_session`) }
	scanner := w.user("scanner")

	t.Run("is refused with no session, and starts nothing", func(t *testing.T) {
		got := w.activate(who{}, link, signer.Sign(link))
		if got.err == nil || connect.CodeOf(got.err) != connect.CodeUnauthenticated {
			t.Errorf("got %+v", got)
		}
		if sessions() != 0 {
			t.Error("a signed-out scan started a session")
		}
	})

	t.Run("is invalid for a bad signature and for a link that is dead", func(t *testing.T) {
		revoked := w.link(w.seatRoom(seatRoomRow{challenge: w.general, name: "Gone"}))
		w.exec(`UPDATE judging_room_link SET revoked_at = now() WHERE id = $1`, revoked)
		archived := w.link(w.seatRoom(seatRoomRow{challenge: w.general, name: "Old", archived: true}))
		for _, c := range []struct{ name, link, sig string }{
			{"a signature that is not the link's", link, "not-the-signature"},
			{"another link's signature", link, signer.Sign(revoked)},
			{"a link nobody made", seatUnknown, signer.Sign(seatUnknown)},
			{"a revoked link", revoked, signer.Sign(revoked)},
			{"an archived room's link", archived, signer.Sign(archived)},
		} {
			got := w.activate(who{user: scanner}, c.link, c.sig).ok(t)
			if got.Kind != "invalid" || got.HackathonId != nil || got.Token != nil {
				t.Errorf("%s: %v", c.name, got)
			}
		}
		if sessions() != 0 {
			t.Error("a dead link started a session")
		}
	})

	t.Run("sends a signed-in judge to their desk with no cookie, and seats them once checked in", func(t *testing.T) {
		for _, checkedIn := range []bool{true, false} {
			user := w.user(fmt.Sprintf("judge%t", checkedIn))
			judge := w.memberJudge(user, "Judge", checkedIn)
			got := w.activate(who{user: user}, link, signer.Sign(link)).ok(t)
			if got.Kind != "member" || got.GetHackathonId() != w.hack || got.Token != nil {
				t.Errorf("checked in %v: %v", checkedIn, got)
			}
			if seated := len(w.seatsOf(judge)) == 1; seated != checkedIn {
				t.Errorf("checked in %v, seated %v", checkedIn, seated)
			}
		}
		if sessions() != 0 {
			t.Error("a member started a guest session")
		}
	})

	t.Run("gives a guest a token the first time and keeps their session on a second scan", func(t *testing.T) {
		first := w.activate(who{user: scanner}, link, signer.Sign(link)).ok(t)
		token := first.GetToken()
		if first.Kind != "guest" || first.GetHackathonId() != w.hack || token == "" || first.CookieMaxAgeSeconds != 12*60*60 {
			t.Fatalf("first scan: %v", first)
		}
		// The database holds the hash, never the token.
		if w.count(`SELECT count(*)::int FROM judging_guest_session WHERE token_hash = $1 AND link_id = $2 AND room_id = $3 AND hackathon_id = $4
			AND judge_id IS NULL AND admitted_at IS NULL AND expires_at BETWEEN now() + interval '7 hours 59 minutes' AND now() + interval '8 hours'`,
			judging.HashGuestToken(token), link, hall, w.hack) != 1 || w.count(`SELECT count(*)::int FROM judging_guest_session WHERE token_hash = $1`, token) != 0 {
			t.Error("the session row does not hold the hash of the token")
		}

		again := w.activate(who{user: scanner, guest: token}, link, signer.Sign(link)).ok(t)
		if again.Kind != "guest" || again.GetHackathonId() != w.hack || again.Token != nil || again.CookieMaxAgeSeconds != 12*60*60 {
			t.Errorf("second scan: %v", again)
		}
		if sessions() != 1 {
			t.Errorf("%d sessions", sessions())
		}
	})
}
