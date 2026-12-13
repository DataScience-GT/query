// ports: packages/api/src/.internal-tests/judging-guest-admission.db.test.ts (the desk cases: what the desk lets a guest do, and when)
package judgingdesk_test

import (
	"regexp"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// guestWorld is an edition with General, two rooms with links, a project the hacker
// is on and another, the way the admission suite built it.
type guestWorld struct {
	*rig
	challenge, roomA, roomB, linkA, linkB, ownEntry, otherEntry string
	hacker, outsider, organizer                                 string
}

func newGuestWorld(t *testing.T) *guestWorld {
	r := newRig(t)
	w := &guestWorld{rig: r}
	w.hacker, w.outsider, w.organizer = r.user("hacker"), r.user("outsider"), r.user("organizer")
	r.admin(w.organizer, "admin")
	w.challenge = r.challenge("General", "unscheduled", true, nil)
	w.roomA, w.roomB = r.room(w.challenge, "Room A"), r.room(w.challenge, "Room B")
	w.linkA, w.linkB = r.link(w.roomA), r.link(w.roomB)
	w.ownEntry, w.otherEntry = r.entry("Own project", w.challenge), r.entry("Other project", w.challenge)
	r.teamMember(w.ownEntry, "Hana", "hacker@example.test", &w.hacker)
	return w
}

func (w *guestWorld) context(g guestSession) *queryv1.JudgingDeskServiceContextResponse {
	w.t.Helper()
	got, err := w.desk(who{user: g.user, guest: g.token}).Context(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceContextRequest{HackathonId: w.hack}))
	if err != nil {
		w.t.Fatal(err)
	}
	return got.Msg
}

func (w *guestWorld) startGrading(who who, entry string) error {
	_, err := w.desk(who).StartGrading(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceStartGradingRequest{HackathonId: w.hack, EntryId: entry, ChallengeId: &w.challenge}))
	return err
}

func waiting(t *testing.T, err error) {
	t.Helper()
	refusal(t, err, connect.CodePermissionDenied, judging.GuestNotAdmitted)
}

func TestAGuestWhoIsNotLetInYet(t *testing.T) {
	t.Parallel()
	t.Run("is told they are waiting, and gets nothing to judge", func(t *testing.T) {
		w := newGuestWorld(t)
		g := w.arrive(w.linkA, "Wren")
		got := w.context(g)
		if got.Kind != "guest" || got.NeedsName || got.Admitted {
			t.Errorf("got %v", got)
		}

		guest := w.desk(who{guest: g.token})
		_, err := guest.Projects(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectsRequest{
			HackathonId: w.hack, InMyRoomOnly: ptr(false), HideJudged: ptr(false),
		}))
		waiting(t, err)
		_, err = guest.NextProject(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceNextProjectRequest{HackathonId: w.hack}))
		waiting(t, err)
		_, err = guest.Heartbeat(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceHeartbeatRequest{HackathonId: w.hack}))
		waiting(t, err)
	})

	t.Run("cannot lock a project", func(t *testing.T) {
		w := newGuestWorld(t)
		g := w.arrive(w.linkA, "Quinn")
		waiting(t, w.startGrading(who{guest: g.token}, w.otherEntry))
		_, err := w.desk(who{guest: g.token}).Submit(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSubmitRequest{
			HackathonId: w.hack, EntryId: w.otherEntry, ChallengeId: w.challenge,
		}))
		if connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Errorf("submit: %v", err)
		}
		if n := w.drafts(g.judge, w.otherEntry); n != 0 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("sees it at once when an organizer lets them in", func(t *testing.T) {
		w := newGuestWorld(t)
		g := w.arrive(w.linkA, "Remy")
		w.admit(g, w.organizer)
		if got := w.context(g); !got.Admitted {
			t.Errorf("got %v", got)
		}
		_, err := w.desk(who{guest: g.token}).Projects(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceProjectsRequest{
			HackathonId: w.hack, InMyRoomOnly: ptr(false), HideJudged: ptr(false),
		}))
		if err != nil {
			t.Error(err)
		}
	})
}

func TestAnAdmittedGuestOnTheirOwnTeam(t *testing.T) {
	t.Parallel()
	ownTeam := regexp.MustCompile(`on this project's team`)
	refusedOwn := func(t *testing.T, w *guestWorld, who who) {
		t.Helper()
		err := w.startGrading(who, w.ownEntry)
		var ce *connect.Error
		if !asConnect(err, &ce) || ce.Code() != connect.CodePermissionDenied || !ownTeam.MatchString(ce.Message()) {
			t.Errorf("got %v", err)
		}
		if n := w.count(`SELECT count(*)::int FROM judging_evaluation_draft WHERE entry_id = $1`, w.ownEntry); n != 0 {
			t.Errorf("%d drafts", n)
		}
	}

	t.Run("can open a project they are not on", func(t *testing.T) {
		w := newGuestWorld(t)
		g := w.arrive(w.linkA, "Rhea", signedInAs(w.outsider))
		w.admit(g, w.organizer)
		if err := w.startGrading(who{user: w.outsider, guest: g.token}, w.otherEntry); err != nil {
			t.Error(err)
		}
		if n := w.drafts(g.judge, w.otherEntry); n != 1 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("is refused their own team's project, as the account that scanned", func(t *testing.T) {
		w := newGuestWorld(t)
		g := w.arrive(w.linkA, "Hana", signedInAs(w.hacker))
		w.admit(g, w.organizer)
		// Signed out in this browser now; the session remembers who scanned.
		refusedOwn(t, w, who{guest: g.token})
	})

	t.Run("is refused their own team's project, as the account signed in now", func(t *testing.T) {
		w := newGuestWorld(t)
		// The account signed in now counts too, beside the one that scanned.
		g := w.arrive(w.linkA, "Hana B")
		w.admit(g, w.organizer)
		refusedOwn(t, w, who{user: w.hacker, guest: g.token})
	})
}

func TestAGuestMovingToAnotherRoom(t *testing.T) {
	t.Parallel()
	t.Run("carries admission and the scanning account to the next room's session", func(t *testing.T) {
		w := newGuestWorld(t)
		first := w.arrive(w.linkA, "Wilder", signedInAs(w.hacker))
		w.admit(first, w.organizer)

		// Same browser, another door, signed out this time.
		next := w.scan(w.linkB, cookie(first.token))
		if next.token == "" {
			t.Fatal("no session")
		}
		if got := w.context(next); !got.Admitted || got.Room.GetId() != w.roomB {
			t.Errorf("got %v", got)
		}
	})
}

func TestAGuestLetInBeforeTheyGaveAName(t *testing.T) {
	t.Parallel()
	w := newGuestWorld(t)
	g := w.scan(w.linkA)
	w.admit(g, w.organizer)
	judgeID := func() *string {
		var id *string
		if err := w.pool.QueryRow(t.Context(), `SELECT judge_id FROM judging_guest_session WHERE id = $1`, g.session).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if judgeID() != nil {
		t.Fatal("the guest has a judge row before naming themselves")
	}

	if _, err := w.desk(who{guest: g.token}).SetGuestName(t.Context(), connect.NewRequest(setName(w.hack, "Zoe"))); err != nil {
		t.Fatal(err)
	}
	// They are seated in their room as they give a name.
	if seats := w.seatsOf(*judgeID()); len(seats) != 1 || seats[0] != w.roomA {
		t.Errorf("seats: %v", seats)
	}
}

// A guest scans a room link, an organizer admits them, and they grade one project once.
func TestAGuestGradesAProjectOnce(t *testing.T) {
	t.Parallel()
	w := newGuestWorld(t)
	item := w.rubric("rating", "Impact", true, nil, 0)
	signer, err := judging.NewSigner(secret)
	if err != nil {
		t.Fatal(err)
	}

	scanned, err := w.desk(who{user: w.outsider}).ActivateRoomLink(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceActivateRoomLinkRequest{LinkId: w.linkA, Sig: signer.Sign(w.linkA)}))
	if err != nil || scanned.Msg.Kind != judging.ActivationGuest || scanned.Msg.GetToken() == "" || scanned.Msg.GetHackathonId() != w.hack {
		t.Fatalf("scan: %v, %v", scanned, err)
	}
	guest := w.desk(who{guest: scanned.Msg.GetToken()})
	named, err := guest.SetGuestName(t.Context(), connect.NewRequest(setName(w.hack, "Wren")))
	if err != nil {
		t.Fatal(err)
	}
	w.admit(guestSession{session: w.id(`SELECT id FROM judging_guest_session WHERE token_hash = $1`, judging.HashGuestToken(scanned.Msg.GetToken())), judge: named.Msg.JudgeId}, w.organizer)

	if _, err := guest.StartGrading(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceStartGradingRequest{HackathonId: w.hack, EntryId: w.otherEntry})); err != nil {
		t.Fatal(err)
	}
	saved, err := guest.SaveDraft(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSaveDraftRequest{
		HackathonId: w.hack, EntryId: w.otherEntry, ChallengeId: w.challenge, Ratings: map[string]int32{item: 4},
	}))
	if err != nil || saved.Msg.Revision != 1 {
		t.Fatalf("save: %v, %v", saved, err)
	}
	submitted, err := guest.Submit(t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSubmitRequest{
		HackathonId: w.hack, EntryId: w.otherEntry, ChallengeId: w.challenge, Ratings: map[string]int32{item: 4},
	}))
	if err != nil || submitted.Msg.Revision != 1 || !submitted.Msg.IsComplete || submitted.Msg.GetScore() != 4 {
		t.Fatalf("submit: %v, %v", submitted, err)
	}
	if n := w.drafts(named.Msg.JudgeId, w.otherEntry); n != 0 {
		t.Errorf("%d drafts left", n)
	}

	// Graded once: another judge cannot open it.
	user := w.user("later")
	w.memberJudge(user, "Later", true)
	refusal(t, w.startGrading(who{user: user}, w.otherEntry), connect.CodeAlreadyExists,
		"Another judge has already graded this project for General. Each project is graded once.")
}
