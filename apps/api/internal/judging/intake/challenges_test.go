// ports: packages/api/src/services/judging/challenges.test.ts
package intake

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	"github.com/DataScience-GT/query/apps/api/internal/judging"
)

// challenge is a plain scheduled challenge, changed by opts.
func challenge(id string, opts ...func(*dbq.JudgingChallenge)) dbq.JudgingChallenge {
	c := dbq.JudgingChallenge{ID: id, Label: id, Mode: "scheduled"}
	for _, opt := range opts {
		opt(&c)
	}
	return c
}

func label(l string) func(*dbq.JudgingChallenge) {
	return func(c *dbq.JudgingChallenge) { c.Label = l }
}
func parent(p string) func(*dbq.JudgingChallenge) {
	return func(c *dbq.JudgingChallenge) { c.ParentID = &p }
}
func match(m string) func(*dbq.JudgingChallenge) {
	return func(c *dbq.JudgingChallenge) { c.ImportLabelMatch = &m }
}
func group(c *dbq.JudgingChallenge)   { c.IsGroup = true }
func general(c *dbq.JudgingChallenge) { c.IsGeneral = true }
func mode(m string) func(*dbq.JudgingChallenge) {
	return func(c *dbq.JudgingChallenge) { c.Mode = m }
}

var (
	generalGroup = challenge("general", label("General"), group, general)
	mlhGroup     = challenge("mlh", label("MLH Challenges"), group, match("MLH"), mode("unscheduled"))
	sponsors     = challenge("sponsors", label("Sponsor Prizes"), group, match("Best Use of"))
	snowflake    = challenge("snowflake", label("Best Use of Snowflake"))
	mongo        = challenge("mongo", label("[MLH] Best Use of MongoDB Atlas"), parent("mlh"))
)

func TestGroupForLabel(t *testing.T) {
	t.Parallel()
	tree := []dbq.JudgingChallenge{generalGroup, mlhGroup, sponsors, snowflake, mongo}
	idOf := func(label string, tree []dbq.JudgingChallenge) string {
		if g := groupForLabel(label, tree); g != nil {
			return g.ID
		}
		return ""
	}

	t.Run("files a label under the first group whose match it contains", func(t *testing.T) {
		if got := idOf("[MLH] Best Use of Gemini API", tree); got != "mlh" {
			t.Errorf("got %q, want mlh", got)
		}
		if got := idOf("Best Use of Databricks", tree); got != "sponsors" {
			t.Errorf("got %q, want sponsors", got)
		}
	})
	t.Run("ignores case", func(t *testing.T) {
		if got := idOf("mlh: best domain name", tree); got != "mlh" {
			t.Errorf("got %q, want mlh", got)
		}
	})
	t.Run("is none when no group matches, and never picks a group with no match", func(t *testing.T) {
		if got := idOf("Best Overall", tree); got != "" {
			t.Errorf("got %q, want none", got)
		}
		if got := idOf("General", []dbq.JudgingChallenge{challenge("g", group)}); got != "" {
			t.Errorf("got %q, want none", got)
		}
	})
	t.Run("skips groups that are blank or not at the top level", func(t *testing.T) {
		blank := challenge("blank", group, match("  "))
		nested := challenge("nested", group, match("Best"), parent("x"))
		if got := idOf("Best Hack", []dbq.JudgingChallenge{blank, nested}); got != "" {
			t.Errorf("got %q, want none", got)
		}
	})
}

func TestPlanLabels(t *testing.T) {
	t.Parallel()
	t.Run("reuses challenges by label, ignoring case and spacing, never groups", func(t *testing.T) {
		plan := planLabels(
			[]string{"best use of  snowflake", "MLH Challenges", "Best Overall", "best overall"},
			[]dbq.JudgingChallenge{generalGroup, mlhGroup, snowflake},
		)
		if want := map[string]string{"best use of snowflake": "snowflake"}; !reflect.DeepEqual(plan.Reuse, want) {
			t.Errorf("reuse = %v, want %v", plan.Reuse, want)
		}
		want := []newLabel{{"MLH Challenges", ptr("mlh")}, {"Best Overall", nil}}
		if !reflect.DeepEqual(plan.Create, want) {
			t.Errorf("create = %+v, want %+v", plan.Create, want)
		}
	})
	t.Run("files new labels under matching groups", func(t *testing.T) {
		plan := planLabels([]string{"[MLH] Best Use of Gemini API", "Best Use of Databricks"}, []dbq.JudgingChallenge{generalGroup, mlhGroup, sponsors})
		want := []newLabel{{"[MLH] Best Use of Gemini API", ptr("mlh")}, {"Best Use of Databricks", ptr("sponsors")}}
		if !reflect.DeepEqual(plan.Create, want) {
			t.Errorf("create = %+v, want %+v", plan.Create, want)
		}
	})
	t.Run("skips blank labels", func(t *testing.T) {
		if plan := planLabels([]string{"  ", ""}, nil); len(plan.Create) != 0 {
			t.Errorf("create = %+v, want none", plan.Create)
		}
	})
}

func TestDerivedMemberships(t *testing.T) {
	t.Parallel()
	tree := []dbq.JudgingChallenge{generalGroup, mlhGroup, snowflake, mongo}

	t.Run("adds each opt-in's group and every general challenge", func(t *testing.T) {
		got := DerivedMemberships(
			[]Membership{{"e1", "mongo"}, {"e1", "snowflake"}},
			[]string{"e1", "e2"}, tree)
		want := []Membership{{"e1", "mlh"}, {"e1", "general"}, {"e2", "general"}}
		if !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("leaves out rows that are already opt-ins, and repeats nothing", func(t *testing.T) {
		got := DerivedMemberships(
			[]Membership{{"e1", "general"}, {"e1", "mongo"}, {"e1", "mongo"}},
			[]string{"e1"}, tree)
		if want := []Membership{{"e1", "mlh"}}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
	})
	t.Run("ignores a parent that is not in the list", func(t *testing.T) {
		orphan := challenge("orphan", parent("deleted-group"))
		if got := DerivedMemberships([]Membership{{"e1", "orphan"}}, []string{"e1"}, []dbq.JudgingChallenge{orphan}); len(got) != 0 {
			t.Errorf("got %v, want none", got)
		}
	})
}

func TestGroupingProblem(t *testing.T) {
	t.Parallel()
	tree := []dbq.JudgingChallenge{generalGroup, mlhGroup, snowflake, mongo}
	plain := Child{ID: "snowflake"}

	t.Run("allows the top level and a top-level group", func(t *testing.T) {
		for _, c := range []struct {
			child  Child
			parent *string
		}{{plain, nil}, {plain, ptr("mlh")}, {Child{}, ptr("general")}} {
			if got := GroupingProblem(tree, c.child, c.parent); got != "" {
				t.Errorf("GroupingProblem(%+v, %v) = %q, want none", c.child, c.parent, got)
			}
		}
	})
	t.Run("refuses a parent that is not a group, missing, or itself", func(t *testing.T) {
		for _, c := range []struct {
			child  Child
			parent string
			want   string
		}{
			{plain, "mongo", "Only a group can hold challenges."},
			{plain, "nope", "That group is not part of this hackathon."},
			{Child{ID: "mlh", IsGroup: true}, "mlh", "A challenge cannot sit inside itself."},
		} {
			if got := GroupingProblem(tree, c.child, &c.parent); got != c.want {
				t.Errorf("GroupingProblem(%+v, %q) = %q, want %q", c.child, c.parent, got, c.want)
			}
		}
	})
	t.Run("refuses nesting groups and moving a general challenge down", func(t *testing.T) {
		if got := GroupingProblem(tree, Child{ID: "sponsors", IsGroup: true}, ptr("mlh")); got != "A group cannot sit inside another group." {
			t.Errorf("got %q", got)
		}
		if got := GroupingProblem(tree, Child{ID: "snowflake", General: true}, ptr("mlh")); got != "A general challenge covers every project, so it stays at the top level." {
			t.Errorf("got %q", got)
		}
	})
	t.Run("refuses a group that is itself nested", func(t *testing.T) {
		nested := challenge("nested", group, parent("mlh"))
		if got := GroupingProblem(append(slices.Clone(tree), nested), plain, ptr("nested")); got != "Groups sit at the top level; pick a top-level group." {
			t.Errorf("got %q", got)
		}
	})
}

// InitializeGroups and ResolveLabels ran on a recorded fake in TypeScript; here they
// run on the real tables.

func TestInitializeGroups(t *testing.T) {
	t.Parallel()
	now := time.Now()

	t.Run("does nothing once the edition has been seeded", func(t *testing.T) {
		w := newWorld(t)
		h := w.hackathon()
		w.config(h)
		w.exec(`UPDATE judging_config SET groups_initialized_at = now() WHERE hackathon_id = $1`, h)
		made, err := InitializeGroups(t.Context(), w.pool, h, nil, now)
		if err != nil || made {
			t.Fatalf("InitializeGroups = %v, %v; want false, nil", made, err)
		}
		if got := w.challengeLabels(h); len(got) != 0 {
			t.Errorf("challenges = %q, want none", got)
		}
	})

	t.Run("seeds General and MLH Challenges and records that it did", func(t *testing.T) {
		w := newWorld(t)
		h := w.hackathon()
		made, err := InitializeGroups(t.Context(), w.pool, h, nil, now)
		if err != nil || !made {
			t.Fatalf("InitializeGroups = %v, %v; want true, nil", made, err)
		}
		rows, err := ReadChallenges(t.Context(), w.pool, h)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 {
			t.Fatalf("challenges = %+v, want 2", rows)
		}
		if g := rows[0]; g.Label != "General" || !g.IsGroup || !g.IsGeneral || g.Mode != "scheduled" || g.ImportLabelMatch != nil {
			t.Errorf("General = %+v", g)
		}
		if g := rows[1]; g.Label != "MLH Challenges" || !g.IsGroup || g.IsGeneral || g.Mode != "unscheduled" || g.ImportLabelMatch == nil || *g.ImportLabelMatch != "MLH" {
			t.Errorf("MLH Challenges = %+v", g)
		}
		config, err := judging.EnsureConfig(t.Context(), w.pool, h)
		if err != nil || config.GroupsInitializedAt == nil {
			t.Errorf("config = %+v, %v; want groups_initialized_at set", config, err)
		}
		if again, err := InitializeGroups(t.Context(), w.pool, h, nil, now); err != nil || again {
			t.Errorf("a second call = %v, %v; want false, nil", again, err)
		}
	})

	t.Run("does not compete with a group that already collects MLH labels", func(t *testing.T) {
		w := newWorld(t)
		h := w.hackathon()
		w.group(h, "Mine", "mlh")
		if _, err := InitializeGroups(t.Context(), w.pool, h, nil, now); err != nil {
			t.Fatal(err)
		}
		got := w.strings(`SELECT coalesce(import_label_match, '-') FROM judging_challenge WHERE hackathon_id = $1 AND label <> 'Mine' ORDER BY display_order`, h)
		if want := []string{"-", "-"}; !slices.Equal(got, want) {
			t.Errorf("import matches = %q, want %q", got, want)
		}
	})
}

func TestResolveLabels(t *testing.T) {
	t.Parallel()
	t.Run("returns existing ids and inserts the rest once", func(t *testing.T) {
		w := newWorld(t)
		h := w.hackathon()
		w.group(h, "MLH Challenges", "MLH")
		mlh := w.id(`SELECT id FROM judging_challenge WHERE hackathon_id = $1`, h)
		snow := w.challenge(h, "Best Use of Snowflake", "scheduled", nil)

		labels, err := ResolveLabels(t.Context(), w.pool, h, []string{
			"Best Use of Snowflake", "[MLH] Best Use of Gemini API", "[mlh] best use of gemini api",
		})
		if err != nil {
			t.Fatal(err)
		}
		if labels.Created != 1 {
			t.Errorf("created = %d, want 1", labels.Created)
		}
		if got := labels.ID("best use of snowflake"); got != snow {
			t.Errorf("snowflake id = %q, want %q", got, snow)
		}
		made := labels.ID("[MLH]  Best Use of Gemini API")
		if made == "" {
			t.Fatal("the new label has no id")
		}
		gotParent := w.strings(`SELECT coalesce(parent_id::text, '-') FROM judging_challenge WHERE id = $1`, made)
		if !slices.Equal(gotParent, []string{mlh}) {
			t.Errorf("parent = %q, want the MLH group %q", gotParent, mlh)
		}
		if n := w.count(`SELECT count(*) FROM judging_challenge WHERE hackathon_id = $1`, h); n != 3 {
			t.Errorf("%d challenges, want 3", n)
		}
	})

	t.Run("inserts nothing when every label is known", func(t *testing.T) {
		w := newWorld(t)
		h := w.hackathon()
		w.challenge(h, "Best Use of Snowflake", "scheduled", nil)
		labels, err := ResolveLabels(t.Context(), w.pool, h, []string{"Best Use of Snowflake"})
		if err != nil || labels.Created != 0 {
			t.Fatalf("ResolveLabels = %+v, %v; want none created", labels, err)
		}
		if n := w.count(`SELECT count(*) FROM judging_challenge WHERE hackathon_id = $1`, h); n != 1 {
			t.Errorf("%d challenges, want 1", n)
		}
	})
}

func TestRebuildDerivedMemberships(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	h := w.hackathon()
	if _, err := InitializeGroups(t.Context(), w.pool, h, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	mlh := w.id(`SELECT id FROM judging_challenge WHERE hackathon_id = $1 AND label = 'MLH Challenges'`, h)
	gemini := w.challenge(h, "[MLH] Best Use of Gemini API", "scheduled", &mlh)
	e1 := w.entry(h, "One")
	w.entry(h, "Two")
	w.exec(`INSERT INTO judging_entry_challenge (entry_id, challenge_id, hackathon_id, is_opt_in) VALUES ($1, $2, $3, true)`, e1, gemini, h)

	// Sorted here, not by the database, whose collation decides where "[" falls.
	pairs := func() []string {
		got := w.strings(`SELECT (SELECT title FROM judging_entry WHERE id = entry_id) || ':' || (SELECT label FROM judging_challenge WHERE id = challenge_id) || ':' || is_opt_in
			FROM judging_entry_challenge WHERE hackathon_id = $1`, h)
		slices.Sort(got)
		return got
	}
	want := []string{
		"One:General:false", "One:MLH Challenges:false", "One:[MLH] Best Use of Gemini API:true", "Two:General:false",
	}

	if err := RebuildDerivedMemberships(t.Context(), w.pool, h, nil); err != nil {
		t.Fatal(err)
	}
	if got := pairs(); !slices.Equal(got, want) {
		t.Errorf("after a full rebuild:\n got %q\nwant %q", got, want)
	}

	// A second rebuild of one entry changes nothing, and never touches an opt-in.
	if err := RebuildDerivedMemberships(t.Context(), w.pool, h, []string{e1}); err != nil {
		t.Fatal(err)
	}
	if got := pairs(); !slices.Equal(got, want) {
		t.Errorf("after rebuilding one entry:\n got %q\nwant %q", got, want)
	}

	// No entries is no work.
	if err := RebuildDerivedMemberships(t.Context(), w.pool, h, []string{}); err != nil {
		t.Fatal(err)
	}
}

func TestLockEditionRefusesAnEditionThatIsGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	_, err := LockEdition(t.Context(), w.pool, "00000000-0000-4000-8000-000000000000")
	if ce := refusal(err); ce == nil || ce.Code() != connect.CodeNotFound {
		t.Errorf("err = %v, want NotFound", err)
	}
}

func TestAssertStructureEditable(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	h := w.hackathon()
	if err := AssertStructureEditable(t.Context(), w.pool, h); err != nil {
		t.Fatalf("a quiet edition: %v", err)
	}
	w.exec(`INSERT INTO judging_schedule (hackathon_id, window_start, window_end, setup_minutes, judging_minutes, teardown_minutes)
		VALUES ($1, now(), now() + interval '1 day', 5, 10, 5)`, h)
	err := AssertStructureEditable(t.Context(), w.pool, h)
	if ce := refusal(err); ce == nil || ce.Code() != connect.CodeFailedPrecondition {
		t.Errorf("a saved schedule: err = %v, want FailedPrecondition", err)
	}
}
