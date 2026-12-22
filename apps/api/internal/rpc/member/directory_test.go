// ports: packages/api/src/routers/member.ts (list, getById); no TS test
package member_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/apps/api/internal/cache"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/rpctest"
)

func (r *rig) list(t *testing.T, req *queryv1.MemberServiceListRequest) []*queryv1.MemberServiceDirectoryEntry {
	t.Helper()
	res, err := r.as("staff").List(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Items
}

// directory makes five members, joined a day apart, oldest first: a and b are new,
// c is continuous, d is switched off and e's term has passed.
func (r *rig) directory(t *testing.T) {
	t.Helper()
	r.staff(t, "staff", "admin")
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		r.users(t, id)
		memberType := "new"
		if id == "c" {
			memberType = "continuous"
		}
		end := in(365 * day)
		if id == "e" {
			end = in(-day)
		}
		r.exec(t, `INSERT INTO member (user_id, first_name, last_name, member_type, is_active, phone_number, school, skills, membership_start_date, joined_at, membership_end_date)
			VALUES ($1, $2, 'Lovelace', $3, $4, '+14045550123', 'Georgia Tech', '{go}', now(), now() - ($5 * interval '1 day'), $6)`,
			id, "First-"+id, memberType, id != "d", 10-i, end)
		r.exec(t, `UPDATE "user" SET name = $2, image = 'https://img.test/' || id WHERE id = $1`, id, "Name "+id)
	}
}

// The directory is the active members, oldest first, with the account's name and
// image and without the phone number.
func TestListIsTheActiveMembersAndHidesThePhone(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.directory(t)

	got := r.list(t, &queryv1.MemberServiceListRequest{})
	if len(got) != 3 || got[0].FirstName != "First-a" || got[1].FirstName != "First-b" || got[2].FirstName != "First-c" {
		t.Fatalf("list = %v", got)
	}
	e := got[2]
	if e.MemberType != "continuous" || e.User.Id != "c" || e.User.GetName() != "Name c" || e.User.GetImage() != "https://img.test/c" ||
		e.GetSchool() != "Georgia Tech" || len(e.Skills) != 1 || e.JoinedAt == nil || e.Id == "" {
		t.Errorf("entry = %+v", e)
	}
	// The message has no field for the number, so the guarantee is the schema's. This
	// keeps anybody from adding one without meaning to.
	fields := e.ProtoReflect().Descriptor().Fields()
	for i := range fields.Len() {
		if name := string(fields.Get(i).Name()); strings.Contains(name, "phone") || strings.Contains(name, "pass") {
			t.Errorf("the directory entry has a %s field", name)
		}
	}
}

func TestListFiltersByTypeAndPages(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.directory(t)
	continuous, one, zero := "continuous", int32(1), int32(0)

	if got := r.list(t, &queryv1.MemberServiceListRequest{MemberType: &continuous}); len(got) != 1 || got[0].FirstName != "First-c" {
		t.Errorf("continuous = %v", got)
	}
	offset := int32(1)
	page := r.list(t, &queryv1.MemberServiceListRequest{Limit: &one, Offset: &offset})
	if len(page) != 1 || page[0].FirstName != "First-b" {
		t.Errorf("second page = %v", page)
	}
	if got := r.list(t, &queryv1.MemberServiceListRequest{Limit: &one, Offset: &zero}); len(got) != 1 || got[0].FirstName != "First-a" {
		t.Errorf("first page = %v", got)
	}
	if got := r.list(t, &queryv1.MemberServiceListRequest{}); len(got) != 3 {
		t.Errorf("default limit: %d entries", len(got))
	}
}

func TestListRefusesWhatTheSchemaDoes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.staff(t, "staff", "admin")
	bad := func(m *queryv1.MemberServiceListRequest) error {
		_, err := r.as("staff").List(t.Context(), connect.NewRequest(m))
		return err
	}
	kind, none, many, high, negative := "alumni", int32(0), int32(101), int32(10001), int32(-1)
	for name, req := range map[string]*queryv1.MemberServiceListRequest{
		"type":     {MemberType: &kind},
		"no rows":  {Limit: &none},
		"too many": {Limit: &many},
		"offset":   {Offset: &high},
		"negative": {Offset: &negative},
	} {
		rejected(t, name, bad(req))
	}
}

// The directory is kept a minute under a key that carries the filter, and a change
// to a member evicts every page of it.
func TestListIsKeptAndTheKeyCarriesTheFilter(t *testing.T) {
	t.Parallel()
	r := newCachedRig(t)
	r.directory(t)
	if got := r.list(t, &queryv1.MemberServiceListRequest{}); len(got) != 3 {
		t.Fatalf("list = %v", got)
	}
	if _, ok := cache.Get[any](r.cache, "members:list:all:50:0"); !ok {
		t.Error("the unfiltered page is not under members:list:all:50:0")
	}
	r.exec(t, `UPDATE member SET is_active = true WHERE user_id = 'd'`)
	if got := r.list(t, &queryv1.MemberServiceListRequest{}); len(got) != 3 {
		t.Errorf("the page was read again inside its minute: %d entries", len(got))
	}
	continuous := "continuous"
	if got := r.list(t, &queryv1.MemberServiceListRequest{MemberType: &continuous}); len(got) != 1 {
		t.Errorf("continuous shared the unfiltered page: %v", got)
	}
	if _, ok := cache.Get[any](r.cache, "members:list:continuous:50:0"); !ok {
		t.Error("the filtered page is not under members:list:continuous:50:0")
	}
	r.cache.DeletePattern("members:list:*")
	if got := r.list(t, &queryv1.MemberServiceListRequest{}); len(got) != 4 {
		t.Errorf("after the eviction: %d entries", len(got))
	}
}

func TestGetByIdIsOneEntryActiveOrNot(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.directory(t)
	var id string
	r.scan(t, `SELECT id FROM member WHERE user_id = 'd'`)(&id)

	res, err := r.as("staff").GetById(t.Context(), connect.NewRequest(&queryv1.MemberServiceGetByIdRequest{Id: id}))
	if err != nil {
		t.Fatal(err)
	}
	if e := res.Msg.Member; e.Id != id || e.FirstName != "First-d" || e.User.Id != "d" || e.User.GetName() != "Name d" {
		t.Errorf("entry = %+v", e)
	}
	_, err = r.as("staff").GetById(t.Context(), connect.NewRequest(&queryv1.MemberServiceGetByIdRequest{Id: "00000000-0000-4000-8000-000000000000"}))
	rpctest.Refused(t, "missing", err, connect.CodeNotFound, "Member not found")
	_, err = r.as("staff").GetById(t.Context(), connect.NewRequest(&queryv1.MemberServiceGetByIdRequest{Id: "not-a-uuid"}))
	rejected(t, "not a uuid", err)
}
