// ports: packages/api/src/.internal-tests/graded-once.test.ts (lines 688-1178)
package judgingdesk_test

import (
	"cmp"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/gen/query/v1/queryv1connect"
	"github.com/DataScience-GT/query/apps/api/internal/judging/grade"
)

const (
	nxtSponsorLabel   = "Best Use of AI"
	nxtSponsorRefusal = "Sponsor judges grade " + nxtSponsorLabel + ". Sit in its room to grade it."
	nxtOutsideRoom    = "That challenge is not judged at your room or table."
	nxtJoinTheRoom    = "Join the room or table that judges this challenge to evaluate this project."
)

type nxtClient = queryv1connect.JudgingDeskServiceClient

// nxtWorld is an edition with General (untimed), one rating item and two member
// judges who are checked in: me, who calls as user, and other, whose grades and holds
// the cases set up.
type nxtWorld struct {
	*rig
	rec             *recorder
	general, item   string
	user, me, other string
}

func newNxtWorld(t *testing.T) *nxtWorld {
	t.Helper()
	r, rec := newRecordedRig(t)
	w := &nxtWorld{rig: r, rec: rec}
	w.general = r.challenge("General", "unscheduled", true, nil)
	w.item = r.rubric("rating", "Impact", true, nil, 0)
	w.user, w.me = r.checkedInJudge("grace")
	_, w.other = r.checkedInJudge("alan")
	return w
}

func (w *nxtWorld) sponsorChallenge() string {
	return w.challenge(nxtSponsorLabel, "scheduled", false, nil)
}

// taken adds three projects to General that are not open to me: one I graded, one
// another judge graded, and one another judge is grading right now.
func (w *nxtWorld) taken() {
	w.evaluation(w.me, w.entry("Mine", w.general), w.general)
	w.evaluation(w.other, w.entry("Graded", w.general), w.general)
	w.draft(draftOf{judge: w.other, entry: w.entry("Held", w.general), challenge: w.general, updatedAt: minutesAgo(1)})
}

// crowd is taken plus two projects open to me: one nobody has touched, and one another
// judge started and left an hour ago.
func (w *nxtWorld) crowd() (open, stale string) {
	w.taken()
	open, stale = w.entry("Open", w.general), w.entry("Stale", w.general)
	w.draft(draftOf{judge: w.other, entry: stale, challenge: w.general, updatedAt: minutesAgo(60)})
	return open, stale
}

func (w *nxtWorld) next(c nxtClient, challenge string, skip ...string) *queryv1.JudgingDeskServiceNextProjectResponse {
	w.t.Helper()
	req := &queryv1.JudgingDeskServiceNextProjectRequest{HackathonId: w.hack, Skip: skip}
	if challenge != "" {
		req.ChallengeId = &challenge
	}
	res, err := c.NextProject(w.t.Context(), connect.NewRequest(req))
	if err != nil {
		w.t.Fatal(err)
	}
	return res.Msg
}

// projects lists the challenge's projects, in the judge's room or not.
func (w *nxtWorld) projects(c nxtClient, challenge string, inMyRoomOnly *bool) *queryv1.JudgingDeskServiceProjectsResponse {
	w.t.Helper()
	req := &queryv1.JudgingDeskServiceProjectsRequest{HackathonId: w.hack, InMyRoomOnly: inMyRoomOnly}
	if challenge != "" {
		req.ChallengeId = &challenge
	}
	res, err := c.Projects(w.t.Context(), connect.NewRequest(req))
	if err != nil {
		w.t.Fatal(err)
	}
	return res.Msg
}

func (w *nxtWorld) save(c nxtClient, entry, challenge string) *queryv1.JudgingDeskServiceSaveDraftResponse {
	w.t.Helper()
	res, err := c.SaveDraft(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceSaveDraftRequest{
		HackathonId: w.hack, EntryId: entry, ChallengeId: challenge, Ratings: map[string]int32{w.item: 4},
	}))
	if err != nil {
		w.t.Fatal(err)
	}
	return res.Msg
}

// offered are the ids of the challenges the desk offers the caller, sorted.
func (w *nxtWorld) offered(c nxtClient) []string {
	w.t.Helper()
	res, err := c.Context(w.t.Context(), connect.NewRequest(&queryv1.JudgingDeskServiceContextRequest{HackathonId: w.hack}))
	if err != nil {
		w.t.Fatal(err)
	}
	var ids []string
	for _, ch := range res.Msg.Challenges {
		ids = append(ids, ch.Id)
	}
	slices.Sort(ids)
	return ids
}

// calls is every desk call that picks a project or writes to one, aimed at challenge.
func (w *nxtWorld) calls(entry, challenge string) map[string]func(nxtClient) error {
	ctx, ratings := w.t.Context(), map[string]int32{w.item: 4}
	return map[string]func(nxtClient) error{
		"Projects": func(c nxtClient) error {
			_, err := c.Projects(ctx, connect.NewRequest(&queryv1.JudgingDeskServiceProjectsRequest{HackathonId: w.hack, ChallengeId: &challenge}))
			return err
		},
		"Project": func(c nxtClient) error {
			_, err := c.Project(ctx, connect.NewRequest(&queryv1.JudgingDeskServiceProjectRequest{HackathonId: w.hack, EntryId: entry, ChallengeId: &challenge}))
			return err
		},
		"NextProject": func(c nxtClient) error {
			_, err := c.NextProject(ctx, connect.NewRequest(&queryv1.JudgingDeskServiceNextProjectRequest{HackathonId: w.hack, ChallengeId: &challenge}))
			return err
		},
		"SaveDraft": func(c nxtClient) error {
			_, err := c.SaveDraft(ctx, connect.NewRequest(&queryv1.JudgingDeskServiceSaveDraftRequest{HackathonId: w.hack, EntryId: entry, ChallengeId: challenge, Ratings: ratings}))
			return err
		},
		"Submit": func(c nxtClient) error {
			_, err := c.Submit(ctx, connect.NewRequest(&queryv1.JudgingDeskServiceSubmitRequest{HackathonId: w.hack, EntryId: entry, ChallengeId: challenge, Ratings: ratings}))
			return err
		},
		"StartGrading": func(c nxtClient) error {
			_, err := c.StartGrading(ctx, connect.NewRequest(&queryv1.JudgingDeskServiceStartGradingRequest{HackathonId: w.hack, EntryId: entry, ChallengeId: &challenge}))
			return err
		},
	}
}

// untouched fails the test if what the desk ran since rec.reset took a grading lock or
// wrote anything, or if a draft or an evaluation exists.
func (w *nxtWorld) untouched() {
	w.t.Helper()
	if keys := w.rec.lockKeys(); len(keys) != 0 {
		w.t.Errorf("took grading locks %v", keys)
	}
	if n := w.rec.ran("INSERT INTO"); n != 0 {
		w.t.Errorf("ran %d inserts", n)
	}
	for _, table := range []string{"judging_evaluation_draft", "judging_evaluation"} {
		if n := w.count(`SELECT count(*)::int FROM ` + table); n != 0 {
			w.t.Errorf("%s holds %d rows", table, n)
		}
	}
}

// nxtScheduled is the sponsor's challenge under a saved schedule (two minutes to set up,
// six to judge), and a table that serves it. The judge sits nowhere yet.
type nxtScheduled struct {
	*nxtWorld
	sponsor, table, schedule string
}

func newNxtScheduled(t *testing.T) *nxtScheduled {
	t.Helper()
	w := newNxtWorld(t)
	s := &nxtScheduled{nxtWorld: w, sponsor: w.sponsorChallenge(), schedule: w.schedule(2, 6)}
	s.table = w.room(s.sponsor, "Table 4")
	return s
}

// slot is a new project in the sponsor's challenge, presenting at the table.
func (s *nxtScheduled) slot(table, title string, startsAt, deadlineAt time.Time) string {
	entry := s.entry(title, s.sponsor)
	s.appointment(s.schedule, entry, s.sponsor, table, startsAt, deadlineAt, nil)
	return entry
}

func TestNxtNextProject(t *testing.T) {
	t.Parallel()
	t.Run("sends the judge to the first open project in their own order", func(t *testing.T) {
		w := newNxtWorld(t)
		open, stale := w.crowd()

		got := w.next(w.as(w.user), "")

		want := grade.QueueOrder(w.me, w.general, []string{open, stale})[0]
		if got.GetEntryId() != want || got.Challenge.GetId() != w.general || got.Challenge.GetLabel() != "General" || got.NeedsRoom {
			t.Errorf("got %v, want project %s", got, want)
		}
	})

	t.Run("sends the same judge to the same project each time", func(t *testing.T) {
		w := newNxtWorld(t)
		w.crowd()
		judge := w.as(w.user)

		first, again := w.next(judge, ""), w.next(judge, "")

		if first.EntryId == nil || again.GetEntryId() != first.GetEntryId() {
			t.Errorf("got %v, then %v", first, again)
		}
	})

	t.Run("is nothing when every project is graded or held", func(t *testing.T) {
		w := newNxtWorld(t)
		w.taken()

		got := w.next(w.as(w.user), "")

		if got.EntryId != nil || got.NeedsRoom {
			t.Errorf("got %v", got)
		}
	})

	t.Run("is nothing when the challenge has no projects", func(t *testing.T) {
		w := newNxtWorld(t)

		if got := w.next(w.as(w.user), ""); got.EntryId != nil {
			t.Errorf("got %v", got)
		}
	})

	t.Run("leaves out withdrawn projects, and still grades prize-ineligible ones", func(t *testing.T) {
		w := newNxtWorld(t)
		withdrawn, ineligible := w.entry("Withdrawn", w.general), w.entry("Ineligible", w.general)
		w.exec(`UPDATE judging_entry SET deleted_at = now() WHERE id = $1`, withdrawn)
		w.exec(`UPDATE judging_entry SET prize_ineligible_at = now() WHERE id = $1`, ineligible)
		judge := w.as(w.user)

		if got := w.next(judge, ""); got.GetEntryId() != ineligible {
			t.Errorf("got %v, want the prize-ineligible project", got)
		}
		// With that one turned down, the withdrawn project would be next if it were on offer.
		if got := w.next(judge, "", ineligible); got.EntryId != nil || !got.AllSkipped {
			t.Errorf("got %v, want nothing but the skipped project on offer", got)
		}
	})

	t.Run("at a scheduled challenge", func(t *testing.T) {
		t.Run("sends the judge to a presentation running in their room", func(t *testing.T) {
			s := newNxtScheduled(t)
			s.sit(s.me, s.table)
			s.slot(s.table, "Over", minutesAgo(30), minutesAgo(20))
			running := s.slot(s.table, "Running", minutesAgo(5), minutesAhead(5))
			s.slot(s.table, "Not started", minutesAhead(20), minutesAhead(30))
			s.slot(s.room(s.sponsor, "Table 5"), "Running next door", minutesAgo(5), minutesAhead(5))
			judge := s.as(s.user)

			// Over, running, and not started: only the running one is on now.
			if got := s.next(judge, s.sponsor); got.GetEntryId() != running {
				t.Errorf("got %v, want %s", got, running)
			}
			// And the one running at another table is not on offer here.
			if got := s.next(judge, s.sponsor, running); got.EntryId != nil {
				t.Errorf("got %v", got)
			}
		})

		t.Run("is nothing when no presentation in the room is running", func(t *testing.T) {
			s := newNxtScheduled(t)
			s.sit(s.me, s.table)
			s.slot(s.table, "Not started", minutesAhead(10), minutesAhead(20))

			if got := s.next(s.as(s.user), s.sponsor); got.EntryId != nil || got.NeedsRoom {
				t.Errorf("got %v", got)
			}
		})

		t.Run("skips a running presentation another judge already graded", func(t *testing.T) {
			s := newNxtScheduled(t)
			s.sit(s.me, s.table)
			graded := s.slot(s.table, "Graded", minutesAgo(5), minutesAhead(5))
			free := s.slot(s.table, "Free", minutesAgo(5), minutesAhead(5))
			s.evaluation(s.other, graded, s.sponsor)

			if got := s.next(s.as(s.user), s.sponsor); got.GetEntryId() != free {
				t.Errorf("got %v, want %s", got, free)
			}
		})

		// A table judge can only reach a scheduled challenge that is General's: a sponsor's
		// is refused before the room matters (see "who may grade which challenge").
		for _, c := range []struct {
			title string
			sit   bool
		}{
			{"asks a judge seated elsewhere to join the room first", true},
			{"asks a judge with no seat to join the room first", false},
		} {
			t.Run(c.title, func(t *testing.T) {
				s := newNxtScheduled(t)
				s.exec(`UPDATE judging_challenge SET mode = 'scheduled' WHERE id = $1`, s.general)
				s.entry("Tidewater", s.general)
				if c.sit {
					s.sit(s.me, s.table)
				}
				s.rec.reset()

				got := s.next(s.as(s.user), s.general)

				if got.EntryId != nil || !got.NeedsRoom {
					t.Errorf("got %v", got)
				}
				if n := s.rec.ran("judging_entry"); n != 0 {
					t.Errorf("read the projects %d times before the judge was in the room", n)
				}
			})
		}
	})
}

// nxtGuest is a guest let in at a room that serves a sponsor's challenge, with one
// project in it.
type nxtGuest struct {
	*nxtWorld
	sponsor, entry, judge string
	client                nxtClient
}

func newNxtGuest(t *testing.T) *nxtGuest {
	t.Helper()
	w := newNxtWorld(t)
	sponsor := w.sponsorChallenge()
	g := w.guestAt(w.room(sponsor, "Table 4"), "Guest Judge")
	return &nxtGuest{nxtWorld: w, sponsor: sponsor, entry: w.entry("Tidewater", sponsor), judge: g.judge, client: w.desk(who{guest: g.token})}
}

func TestNxtWhoMayGradeWhichChallenge(t *testing.T) {
	t.Parallel()
	t.Run("keeps a sponsor's guest judge on their room's challenge when saving", func(t *testing.T) {
		g := newNxtGuest(t)
		g.rec.reset()

		refusal(t, g.calls(g.entry, g.general)["SaveDraft"](g.client), connect.CodePermissionDenied, nxtOutsideRoom)

		g.untouched()
	})

	t.Run("keeps a sponsor's guest judge on their room's challenge when submitting", func(t *testing.T) {
		g := newNxtGuest(t)
		g.rec.reset()

		refusal(t, g.calls(g.entry, g.general)["Submit"](g.client), connect.CodePermissionDenied, nxtOutsideRoom)

		g.untouched()
	})

	t.Run("keeps a guest from opening or queueing another challenge", func(t *testing.T) {
		g := newNxtGuest(t)
		calls := g.calls(g.entry, g.general)

		for _, name := range []string{"Project", "NextProject", "Projects"} {
			refusal(t, calls[name](g.client), connect.CodePermissionDenied, nxtOutsideRoom)
		}
	})

	t.Run("queues a guest in their room's challenge without being told which", func(t *testing.T) {
		g := newNxtGuest(t)

		got := g.next(g.client, "")

		if got.Challenge.GetId() != g.sponsor || got.GetEntryId() != g.entry {
			t.Errorf("got %v", got)
		}
	})

	t.Run("lets a guest grade their own room's challenge", func(t *testing.T) {
		g := newNxtGuest(t)

		if got := g.save(g.client, g.entry, g.sponsor); got.Revision != 1 {
			t.Errorf("got %v", got)
		}
		if n := g.drafts(g.judge, g.entry); n != 1 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("a table judge and a scheduled sponsor challenge", func(t *testing.T) {
		t.Run("cannot grade it from a table that judges another challenge", func(t *testing.T) {
			s := newNxtScheduled(t)
			entry := s.slot(s.table, "Tidewater", minutesAgo(5), minutesAhead(5))
			s.sit(s.me, s.room(s.general, "General table"))
			calls := s.calls(entry, s.sponsor)
			s.rec.reset()

			refusal(t, calls["SaveDraft"](s.as(s.user)), connect.CodePermissionDenied, nxtSponsorRefusal)
			s.untouched()
			refusal(t, calls["Submit"](s.as(s.user)), connect.CodePermissionDenied, nxtSponsorRefusal)
			s.untouched()
		})

		t.Run("still needs the room for a scheduled General", func(t *testing.T) {
			s := newNxtScheduled(t)
			s.sit(s.me, s.table)
			s.exec(`UPDATE judging_challenge SET mode = 'scheduled' WHERE id = $1`, s.general)
			entry := s.entry("Tidewater", s.general)
			s.appointment(s.schedule, entry, s.general, s.room(s.general, "General table"), minutesAgo(5), minutesAhead(5), nil)

			refusal(t, s.calls(entry, s.general)["SaveDraft"](s.as(s.user)), connect.CodeFailedPrecondition, nxtJoinTheRoom)

			if n := s.drafts(s.me, entry); n != 0 {
				t.Errorf("%d drafts", n)
			}
		})

		t.Run("can grade it when seated at the room that judges it", func(t *testing.T) {
			s := newNxtScheduled(t)
			entry := s.slot(s.table, "Tidewater", minutesAgo(5), minutesAhead(5))
			s.sit(s.me, s.table)

			if got := s.save(s.as(s.user), entry, s.sponsor); got.Revision != 1 {
				t.Errorf("got %v", got)
			}
			if n := s.drafts(s.me, entry); n != 1 {
				t.Errorf("%d drafts", n)
			}
		})
	})
}

// nxtSponsors is General, a sponsor's challenge with one project in it, and an MLH group
// with a prize inside it. The judge sits at a table that serves seatedAt, or nowhere.
type nxtSponsors struct {
	*nxtWorld
	// ids are the challenge ids by label.
	ids   map[string]string
	entry string
}

func newNxtSponsors(t *testing.T, seatedAt string) *nxtSponsors {
	t.Helper()
	w := newNxtWorld(t)
	s := &nxtSponsors{nxtWorld: w, ids: map[string]string{"General": w.general, nxtSponsorLabel: w.sponsorChallenge()}}
	mlh := w.group("MLH Challenges")
	s.ids["MLH Challenges"] = mlh
	s.ids["Best Use of MongoDB"] = w.challenge("Best Use of MongoDB", "unscheduled", false, &mlh)
	s.entry = w.entry("Tidewater", s.ids[nxtSponsorLabel])
	if seatedAt != "" {
		w.sit(w.me, w.room(s.ids[seatedAt], "Table 4"))
	}
	return s
}

func TestNxtSponsorChallengesBelongToSponsorJudges(t *testing.T) {
	t.Parallel()
	t.Run("refuses a table judge who is not seated in the sponsor's room, on every call that picks or writes", func(t *testing.T) {
		for _, seatedAt := range []string{"", "General", "MLH Challenges"} {
			t.Run("seated at "+cmp.Or(seatedAt, "no table"), func(t *testing.T) {
				s := newNxtSponsors(t, seatedAt)
				judge := s.as(s.user)
				s.rec.reset()

				for name, call := range s.calls(s.entry, s.ids[nxtSponsorLabel]) {
					t.Run(name, func(t *testing.T) {
						refusal(t, call(judge), connect.CodePermissionDenied, nxtSponsorRefusal)
					})
				}

				s.untouched()
			})
		}
	})

	t.Run("names the group when the judge asked for a prize inside it", func(t *testing.T) {
		s := newNxtSponsors(t, "General")

		refusal(t, s.calls(s.entry, s.ids["Best Use of MongoDB"])["Projects"](s.as(s.user)),
			connect.CodePermissionDenied, "Sponsor judges grade MLH Challenges. Sit in its room to grade it.")
	})

	t.Run("lets a table judge in once they are seated in the room that serves it", func(t *testing.T) {
		s := newNxtSponsors(t, nxtSponsorLabel)
		sponsor, judge := s.ids[nxtSponsorLabel], s.as(s.user)

		if listed := s.projects(judge, sponsor, new(false)); listed.Challenge.GetId() != sponsor {
			t.Errorf("listed %v", listed)
		}
		if got := s.next(judge, sponsor); got.GetEntryId() != s.entry {
			t.Errorf("got %v", got)
		}
		if got := s.save(judge, s.entry, sponsor); got.Revision != 1 {
			t.Errorf("got %v", got)
		}
		if n := s.drafts(s.me, s.entry); n != 1 {
			t.Errorf("%d drafts", n)
		}
	})

	t.Run("lets a table judge grade a prize inside a group from a seat at the group's room", func(t *testing.T) {
		s := newNxtSponsors(t, "MLH Challenges")

		if listed := s.projects(s.as(s.user), s.ids["Best Use of MongoDB"], nil); listed.Challenge.GetId() != s.ids["MLH Challenges"] {
			t.Errorf("listed %v", listed)
		}
	})

	t.Run("keeps General open to a table judge wherever they sit", func(t *testing.T) {
		for _, seatedAt := range []string{"", "General", nxtSponsorLabel} {
			s := newNxtSponsors(t, seatedAt)

			if listed := s.projects(s.as(s.user), s.general, nil); listed.Challenge.GetId() != s.general {
				t.Errorf("seated at %q: listed %v", seatedAt, listed)
			}
		}
	})

	t.Run("defaults an unseated table judge to General", func(t *testing.T) {
		s := newNxtSponsors(t, "")

		if listed := s.projects(s.as(s.user), "", nil); listed.Challenge.GetId() != s.general {
			t.Errorf("listed %v", listed)
		}
	})

	t.Run("the challenges the desk offers", func(t *testing.T) {
		// offers checks the challenges the desk lists for a table judge seated at seatedAt.
		offers := func(t *testing.T, seatedAt string, labels ...string) {
			t.Helper()
			s := newNxtSponsors(t, seatedAt)
			var want []string
			for _, label := range labels {
				want = append(want, s.ids[label])
			}
			slices.Sort(want)
			if got := s.offered(s.as(s.user)); !slices.Equal(got, want) {
				t.Errorf("seated at %q: got %v, want %v", seatedAt, got, labels)
			}
		}

		t.Run("is General alone for a table judge with no seat or another's", func(t *testing.T) {
			offers(t, "", "General")
			offers(t, "General", "General")
		})

		t.Run("adds the sponsor's challenge, and what is below it, from its room", func(t *testing.T) {
			offers(t, nxtSponsorLabel, "General", nxtSponsorLabel)
			offers(t, "MLH Challenges", "General", "MLH Challenges", "Best Use of MongoDB")
		})

		t.Run("is still only the room's challenge for a guest", func(t *testing.T) {
			g := newNxtGuest(t)

			if got := g.offered(g.client); !slices.Equal(got, []string{g.sponsor}) {
				t.Errorf("got %v, want only %s", got, g.sponsor)
			}
		})
	})
}
