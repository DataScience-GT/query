// ports: none, new in the Go backend
package judgingadmin_test

import (
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
)

func TestAnnouncements(t *testing.T) {
	t.Parallel()
	w := newRoomWorld(t)
	room, _ := w.createRoom("Room 1")
	set := func(req *queryv1.JudgingAdminServiceSetAnnouncementRequest) (*queryv1.JudgingAdminServiceSetAnnouncementResponse, error) {
		req.HackathonId = w.h
		res, err := w.admin.SetAnnouncement(t.Context(), connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	list := func() []*queryv1.JudgingAdminServiceAnnouncementView {
		res, err := w.admin.ListAnnouncements(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceListAnnouncementsRequest{HackathonId: w.h}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Items
	}

	t.Run("sets the message for everyone and then a room's, which keep apart", func(t *testing.T) {
		all, err := set(&queryv1.JudgingAdminServiceSetAnnouncementRequest{Message: "  Lunch is\nat noon  ", IsUrgent: ptr(true)})
		if err != nil || all.Message != "Lunch is\nat noon" || all.RoomId != nil || !all.IncludeGuests || !all.IsUrgent || all.CreatedById == nil || *all.CreatedById != "organizer" {
			t.Fatalf("all = %v, %v", all, err)
		}
		if _, err := set(&queryv1.JudgingAdminServiceSetAnnouncementRequest{RoomId: &room.Id, Message: "Room 1 is closing", IncludeGuests: ptr(false)}); err != nil {
			t.Fatal(err)
		}
		items := list()
		if len(items) != 2 || items[0].RoomId != nil || items[1].RoomName == nil || *items[1].RoomName != "Room 1" || items[1].IncludeGuests {
			t.Errorf("items = %v", items)
		}
		a := w.audits("judging.setAnnouncement")
		if len(a) != 2 || a[0].metadata["scope"] != "everyone" || a[1].metadata["scope"] != "room" {
			t.Errorf("audit = %+v", a)
		}
	})
	t.Run("replaces the live message of the same scope only", func(t *testing.T) {
		if _, err := set(&queryv1.JudgingAdminServiceSetAnnouncementRequest{Message: "Lunch moved"}); err != nil {
			t.Fatal(err)
		}
		items := list()
		if len(items) != 2 || items[0].Message != "Lunch moved" || items[1].Message != "Room 1 is closing" {
			t.Errorf("items = %v", items)
		}
		if n := w.count(`SELECT count(*) FROM judging_announcement WHERE hackathon_id = $1`, w.h); n != 3 {
			t.Errorf("%d rows, the old message should stay on record", n)
		}
	})
	t.Run("refuses a message that cannot be shown", func(t *testing.T) {
		for name, message := range map[string]string{
			"blank":               "  \n ",
			"a control character": "Hello\x07there",
			"too long":            strings.Repeat("a", 1001),
		} {
			if _, err := set(&queryv1.JudgingAdminServiceSetAnnouncementRequest{Message: message}); code(err) != connect.CodeInvalidArgument {
				t.Errorf("%s: %v", name, err)
			}
		}
		_, err := set(&queryv1.JudgingAdminServiceSetAnnouncementRequest{Message: "x\x7f"})
		refusedWith(t, "delete character", err, connect.CodeInvalidArgument, "")
	})
	t.Run("refuses a room that is archived or of another edition", func(t *testing.T) {
		w.exec(`UPDATE judging_room SET archived_at = now() WHERE id = $1`, room.Id)
		_, err := set(&queryv1.JudgingAdminServiceSetAnnouncementRequest{RoomId: &room.Id, Message: "Hello"})
		refused(t, "archived room", err, connect.CodeInvalidArgument, "That room is not an active room of this hackathon.")
		w.exec(`UPDATE judging_room SET archived_at = NULL WHERE id = $1`, room.Id)
	})
	t.Run("clears a message once", func(t *testing.T) {
		id := list()[0].Id
		clear := func() bool {
			res, err := w.admin.ClearAnnouncement(t.Context(), connect.NewRequest(&queryv1.JudgingAdminServiceClearAnnouncementRequest{AnnouncementId: id}))
			if err != nil {
				t.Fatal(err)
			}
			return res.Msg.Cleared
		}
		if !clear() || clear() {
			t.Error("clearing should work once and report nothing the second time")
		}
		if a := w.audits("judging.clearAnnouncement"); len(a) != 1 || a[0].resourceID != id {
			t.Errorf("audit = %+v", a)
		}
	})
}
