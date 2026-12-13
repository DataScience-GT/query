// ports: none, new in the Go backend
package judgingadmin_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

func TestGenerateRoomLink(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	room, _ := w.createRoom("Room 1")
	generate := func(id string) (*queryv1.JudgingAdminServiceGenerateRoomLinkResponse, error) {
		res, err := w.admin.GenerateRoomLink(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceGenerateRoomLinkRequest{RoomId: id}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	first, err := generate(room.Id)
	if err != nil || first.Replaced || first.GuestsSignedOut != 0 || !strings.HasPrefix(first.Url, "https://portal.example.test/judge/activate/"+first.LinkId+"?sig=") {
		t.Fatalf("first = %v, %v", first, err)
	}
	// The first link locks the project list.
	if n := w.count(`SELECT count(*) FROM judging_config WHERE hackathon_id = $1 AND inventory_locked_at IS NOT NULL`, w.h); n != 1 {
		t.Error("the project list is not locked")
	}
	if a := w.audits("judging.generateRoomLink"); len(a) != 1 || a[0].severity != "info" {
		t.Errorf("audit = %+v", a)
	}

	w.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, expires_at) VALUES ('h1', $1, $2, $3, now() + interval '1 hour')`, first.LinkId, room.Id, w.h)
	second, err := generate(room.Id)
	if err != nil || !second.Replaced || second.GuestsSignedOut != 1 || second.LinkId == first.LinkId {
		t.Fatalf("second = %v, %v", second, err)
	}
	if a := w.audits("judging.generateRoomLink"); len(a) != 2 || a[1].severity != "warn" {
		t.Errorf("audit = %+v", a)
	}
	if n := w.count(`SELECT count(*) FROM judging_room_link WHERE room_id = $1 AND revoked_at IS NULL`, room.Id); n != 1 {
		t.Errorf("%d live links", n)
	}

	w.exec(`UPDATE judging_room SET archived_at = now() WHERE id = $1`, room.Id)
	_, err = generate(room.Id)
	refused(t, "link an archived room", err, connect.CodeInvalidArgument, "Unarchive the room before giving it a QR link.")
}

func TestGenerateRoomLinksIssuesOnlyToRoomsWithoutOne(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	linked, _ := w.createRoom("Linked")
	bare, _ := w.createRoom("Bare")
	archived, _ := w.createRoom("Archived")
	w.exec(`UPDATE judging_room SET archived_at = now() WHERE id = $1`, archived.Id)
	live := w.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, w.h, linked.Id)

	res, err := w.admin.GenerateRoomLinks(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceGenerateRoomLinksRequest{HackathonId: w.h, RoomIds: []string{linked.Id, bare.Id, archived.Id}}))
	if err != nil || res.Msg.Issued != 1 {
		t.Fatalf("res = %v, %v", res, err)
	}
	// One with a live link keeps it, so no printed code stops working.
	if n := w.count(`SELECT count(*) FROM judging_room_link WHERE id = $1 AND revoked_at IS NULL`, live); n != 1 {
		t.Error("a live link was replaced")
	}
	if n := w.count(`SELECT count(*) FROM judging_room_link WHERE room_id = $1 AND revoked_at IS NULL`, bare.Id); n != 1 {
		t.Error("the bare room has no link")
	}
	if a := w.audits("judging.generateRoomLinks"); len(a) != 1 || a[0].metadata["issued"] != 1.0 {
		t.Errorf("audit = %+v", a)
	}

	// Nothing to issue: nothing audited.
	if res, err = w.admin.GenerateRoomLinks(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceGenerateRoomLinksRequest{HackathonId: w.h, RoomIds: []string{linked.Id}})); err != nil || res.Msg.Issued != 0 || len(w.audits("judging.generateRoomLinks")) != 1 {
		t.Errorf("again = %v, %v", res, err)
	}
	if _, err = w.admin.GenerateRoomLinks(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceGenerateRoomLinksRequest{HackathonId: w.h})); code(err) != connect.CodeInvalidArgument {
		t.Errorf("no rooms: %v", err)
	}
}

func TestRevokeRoomLinkRetiresTheLinkAndSignsGuestsOut(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	room, _ := w.createRoom("Room 1")
	revoke := func() *queryv1.JudgingAdminServiceRevokeRoomLinkResponse {
		res, err := w.admin.RevokeRoomLink(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceRevokeRoomLinkRequest{RoomId: room.Id}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	if got := revoke(); got.Revoked || got.GuestsSignedOut != 0 || len(w.audits("judging.revokeRoomLink")) != 0 {
		t.Errorf("a room with no link: %v", got)
	}
	link := w.id(`INSERT INTO judging_room_link (hackathon_id, room_id) VALUES ($1, $2) RETURNING id`, w.h, room.Id)
	w.exec(`INSERT INTO judging_guest_session (token_hash, link_id, room_id, hackathon_id, expires_at) VALUES ('h1', $1, $2, $3, now() + interval '1 hour')`, link, room.Id, w.h)
	if got := revoke(); !got.Revoked || got.GuestsSignedOut != 1 {
		t.Errorf("revoke = %v", got)
	}
	if a := w.audits("judging.revokeRoomLink"); len(a) != 1 || a[0].severity != "warn" || a[0].metadata["links"] != 1.0 {
		t.Errorf("audit = %+v", a)
	}
}
