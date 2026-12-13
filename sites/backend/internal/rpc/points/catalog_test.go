// ports: none, the TypeScript tests reach the catalog, the sales log and the settings only through store-sale.db.test.ts
package points_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/DataScience-GT/query/sites/backend/internal/cache"
	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

// audited is the audit row of an action on a resource: how many there are, and the
// severity and metadata of the newest.
func (r *rig) audited(action, resourceID string) (n int, severity, metadata string) {
	r.t.Helper()
	n = r.count(`SELECT count(*) FROM audit_logs WHERE action = $1 AND resource_id = $2`, action, resourceID)
	if n > 0 {
		severity = scan[string](r, `SELECT severity::text FROM audit_logs WHERE action = $1 AND resource_id = $2 ORDER BY created_at DESC LIMIT 1`, action, resourceID)
		metadata = scan[string](r, `SELECT metadata::text FROM audit_logs WHERE action = $1 AND resource_id = $2 ORDER BY created_at DESC LIMIT 1`, action, resourceID)
	}
	return n, severity, metadata
}

func TestSettingsReadUpdateAndEvictTheCachedHackathon(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	admin := r.staff("admin", "admin")
	c := r.as(admin)
	ctx := t.Context()

	got, err := c.StoreSettings(ctx, connect.NewRequest(&queryv1.PointsServiceStoreSettingsRequest{HackathonId: r.hackathon}))
	if err != nil || got.Msg.CatalogVisible || got.Msg.Open || got.Msg.Location != nil {
		t.Fatalf("defaults: %v, %v", got, err)
	}
	r.cache.Set("hackathon:"+r.hackathon, "row", time.Minute)
	r.cache.Set("hackathon:elsewhere", "row", time.Minute)

	res, err := c.StoreUpdateSettings(ctx, connect.NewRequest(&queryv1.PointsServiceStoreUpdateSettingsRequest{
		HackathonId: r.hackathon, CatalogVisible: ptr(true), Location: ptr("  Table 4  "),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Msg.CatalogVisible || res.Msg.Open || res.Msg.GetLocation() != "Table 4" {
		t.Errorf("updated = %v", res.Msg)
	}
	if _, ok := cache.Get[string](r.cache, "hackathon:"+r.hackathon); ok {
		t.Error("the cached hackathon row survived")
	}
	if _, ok := cache.Get[string](r.cache, "hackathon:elsewhere"); !ok {
		t.Error("another hackathon's cache key was evicted")
	}
	if n, severity, metadata := r.audited("points.store.updateSettings", r.hackathon); n != 1 || severity != "info" ||
		!strings.Contains(metadata, `"location": "Table 4"`) || !strings.Contains(metadata, `"catalogVisible": true`) {
		t.Errorf("audit = %d %s %s", n, severity, metadata)
	}

	// Left out, a column keeps its value; blank clears the location.
	res, err = c.StoreUpdateSettings(ctx, connect.NewRequest(&queryv1.PointsServiceStoreUpdateSettingsRequest{HackathonId: r.hackathon, Open: ptr(true)}))
	if err != nil || !res.Msg.CatalogVisible || !res.Msg.Open || res.Msg.GetLocation() != "Table 4" {
		t.Fatalf("partial = %v, %v", res, err)
	}
	res, err = c.StoreUpdateSettings(ctx, connect.NewRequest(&queryv1.PointsServiceStoreUpdateSettingsRequest{HackathonId: r.hackathon, Location: ptr("   ")}))
	if err != nil || res.Msg.Location != nil || !res.Msg.Open {
		t.Fatalf("blank location = %v, %v", res, err)
	}

	_, err = c.StoreUpdateSettings(ctx, connect.NewRequest(&queryv1.PointsServiceStoreUpdateSettingsRequest{HackathonId: r.hackathon, Location: ptr(strings.Repeat("x", 241))}))
	if got := violations(err); len(got) != 1 || got[0] != "value length must be at most 240 characters" {
		t.Errorf("long location: %v", got)
	}
	missing := newUUID(r)
	_, err = c.StoreUpdateSettings(ctx, connect.NewRequest(&queryv1.PointsServiceStoreUpdateSettingsRequest{HackathonId: missing, Open: ptr(true)}))
	rpctest.Refused(t, "unknown hackathon", err, connect.CodeNotFound, "Hackathon not found")
	_, err = c.StoreSettings(ctx, connect.NewRequest(&queryv1.PointsServiceStoreSettingsRequest{HackathonId: missing}))
	rpctest.Refused(t, "unknown settings", err, connect.CodeNotFound, "Hackathon not found")
}

func TestCreateItemTrimsAndDecidesWhatTheSoldOutSwitchMeans(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	c := r.as(r.staff("admin", "admin"))
	ctx := t.Context()
	create := func(req *queryv1.PointsServiceStoreCreateItemRequest) (*queryv1.PointsServiceStoreCreateItemResponse, error) {
		req.HackathonId = r.hackathon
		res, err := c.StoreCreateItem(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	counted, err := create(&queryv1.PointsServiceStoreCreateItemRequest{Name: "  Sticker  ", Description: ptr("   "), Price: 30, Stock: ptr(int32(3)), SoldOut: true})
	if err != nil {
		t.Fatal(err)
	}
	// The switch means nothing while stock is counted, and a blank description is none.
	if counted.Name != "Sticker" || counted.Description != nil || counted.SoldOut || counted.GetStock() != 3 || counted.Revision != 0 || counted.DisplayOrder != 0 || counted.Archived {
		t.Errorf("counted = %v", counted)
	}
	uncounted, err := create(&queryv1.PointsServiceStoreCreateItemRequest{Name: "Poster", Description: ptr(" A3 "), Price: 0, SoldOut: true, DisplayOrder: ptr(int32(2))})
	if err != nil {
		t.Fatal(err)
	}
	if uncounted.Stock != nil || !uncounted.SoldOut || uncounted.GetDescription() != "A3" || uncounted.DisplayOrder != 2 {
		t.Errorf("uncounted = %v", uncounted)
	}

	for name, want := range map[string]string{"   ": "Give the item a name", strings.Repeat("n", 121): "Keep the name under 120 characters"} {
		_, err := create(&queryv1.PointsServiceStoreCreateItemRequest{Name: name, Price: 1})
		if got := violations(err); len(got) != 1 || got[0] != want {
			t.Errorf("name %.5q: %v, want %q", name, got, want)
		}
	}
	for price, want := range map[int32]string{-1: "A price cannot be negative", 100001: "Number must be less than or equal to 100000"} {
		_, err := create(&queryv1.PointsServiceStoreCreateItemRequest{Name: "x", Price: price})
		if got := violations(err); len(got) != 1 || got[0] != want {
			t.Errorf("price %d: %v, want %q", price, got, want)
		}
	}
	_, err = c.StoreCreateItem(ctx, connect.NewRequest(&queryv1.PointsServiceStoreCreateItemRequest{HackathonId: newUUID(r), Name: "x", Price: 1}))
	rpctest.Refused(t, "unknown hackathon", err, connect.CodeNotFound, "Hackathon not found")
}

func TestUpdateItemIsGuardedByTheRevisionTheFormWasOpenedAt(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	c := s.as(s.scanner)
	ctx := t.Context()
	update := func(req *queryv1.PointsServiceStoreUpdateItemRequest) (*queryv1.PointsServiceStoreUpdateItemResponse, error) {
		req.HackathonId, req.ItemId = s.hackathon, s.item
		res, err := c.StoreUpdateItem(ctx, connect.NewRequest(req))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	const stale = "Someone changed Sticker since you opened it. Reload to see their changes, then edit again."

	got, err := update(&queryv1.PointsServiceStoreUpdateItemRequest{Revision: 0, Price: ptr(int32(40)), Description: ptr(" Glossy ")})
	if err != nil {
		t.Fatal(err)
	}
	if got.Price != 40 || got.GetDescription() != "Glossy" || got.Name != "Sticker" || got.GetStock() != stocked || got.Revision != 1 {
		t.Errorf("updated = %v", got)
	}

	// A form opened before that save is stale.
	_, err = update(&queryv1.PointsServiceStoreUpdateItemRequest{Revision: 0, Price: ptr(int32(50))})
	rpctest.Refused(t, "stale form", err, connect.CodeAlreadyExists, stale)

	// So is one opened before a sale, which would otherwise write its old stock
	// count over the decrement.
	if _, err := s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.UnitPrice = 40; r.Quantity = 2 })); err != nil {
		t.Fatal(err)
	}
	_, err = update(&queryv1.PointsServiceStoreUpdateItemRequest{Revision: 1, Stock: &queryv1.PointsServiceStoreUpdateItemRequest_StockCount{StockCount: stocked}})
	rpctest.Refused(t, "form before a sale", err, connect.CodeAlreadyExists, stale)
	if got := s.stock(s.item); got == nil || *got != stocked-2 {
		t.Errorf("stock = %v", got)
	}

	// Blank clears the description; a stock count and the uncounted switch both
	// reach the row; sold-out only means something while nobody is counting.
	got, err = update(&queryv1.PointsServiceStoreUpdateItemRequest{Revision: 2, Description: ptr(""), SoldOut: ptr(true), Stock: &queryv1.PointsServiceStoreUpdateItemRequest_StockCount{StockCount: 9}})
	if err != nil || got.Description != nil || got.GetStock() != 9 || got.SoldOut || got.Revision != 3 {
		t.Fatalf("counted = %v, %v", got, err)
	}
	got, err = update(&queryv1.PointsServiceStoreUpdateItemRequest{Revision: 3, SoldOut: ptr(true), Stock: &queryv1.PointsServiceStoreUpdateItemRequest_StockUncounted{}})
	if err != nil || got.Stock != nil || !got.SoldOut {
		t.Fatalf("uncounted = %v, %v", got, err)
	}
	// Left out, the switch stays as it was; archiving takes it out of the list.
	got, err = update(&queryv1.PointsServiceStoreUpdateItemRequest{Revision: 4, Archived: ptr(true), DisplayOrder: ptr(int32(7))})
	if err != nil || !got.SoldOut || !got.Archived || got.DisplayOrder != 7 {
		t.Fatalf("archived = %v, %v", got, err)
	}

	gone := &queryv1.PointsServiceStoreUpdateItemRequest{HackathonId: s.hackathon, ItemId: newUUID(s.rig), Revision: 0}
	_, err = c.StoreUpdateItem(ctx, connect.NewRequest(gone))
	rpctest.Refused(t, "unknown item", err, connect.CodeNotFound, "That item is no longer in the store.")
	_, err = update(&queryv1.PointsServiceStoreUpdateItemRequest{Revision: 5, Name: ptr("  ")})
	if got := violations(err); len(got) != 1 || got[0] != "Give the item a name" {
		t.Errorf("blank name: %v", got)
	}
}

func TestItemsListArchivedLastAndOnlyOnRequest(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	scanner := r.staff("scanner", "admin")
	r.item("Zine", 5, 1)
	archived := r.item("Archived", 5, 1)
	r.item("Badge", 5, 1)
	r.exec(`UPDATE hackathon_store_item SET archived = true WHERE id = $1`, archived)
	r.exec(`UPDATE hackathon_store_item SET display_order = 9 WHERE name = 'Zine'`)

	names := func(include bool) string {
		res, err := r.as(scanner).StoreItems(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreItemsRequest{HackathonId: r.hackathon, IncludeArchived: include}))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, i := range res.Msg.Items {
			out = append(out, i.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(false); got != "Badge,Zine" {
		t.Errorf("catalog = %s", got)
	}
	if got := names(true); got != "Badge,Zine,Archived" {
		t.Errorf("with archived = %s", got)
	}
}

func TestDeleteItemOnlyWhenNobodyHasBoughtIt(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	c := s.as(s.scanner)
	del := func(id string) error {
		_, err := c.StoreDeleteItem(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreDeleteItemRequest{HackathonId: s.hackathon, ItemId: id}))
		return err
	}
	if _, err := s.purchase(s.sale()); err != nil {
		t.Fatal(err)
	}
	rpctest.Refused(t, "one sale", del(s.item), connect.CodeAlreadyExists,
		"Sticker is on 1 purchase. Archive it instead; that takes it out of the catalog and keeps its history.")
	if _, err := s.purchase(s.sale()); err != nil {
		t.Fatal(err)
	}
	rpctest.Refused(t, "two sales", del(s.item), connect.CodeAlreadyExists,
		"Sticker is on 2 purchases. Archive it instead; that takes it out of the catalog and keeps its history.")

	free := s.rig.item("Pin", 5, 1)
	if err := del(free); err != nil {
		t.Fatal(err)
	}
	if n := s.count(`SELECT count(*) FROM hackathon_store_item WHERE id = $1`, free); n != 0 {
		t.Error("the item is still there")
	}
	if n, severity, meta := s.audited("points.store.deleteItem", free); n != 1 || severity != "info" || !strings.Contains(meta, `"name": "Pin"`) {
		t.Errorf("audit = %d %s %s", n, severity, meta)
	}
	rpctest.Refused(t, "unknown", del(free), connect.CodeNotFound, "That item is no longer in the store.")
}

func TestVoidPurchaseGivesThePointsBackAndRestocksOnRequest(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	c := s.as(s.scanner)
	ctx := t.Context()
	void := func(id string, restock bool, reason string) (*queryv1.PointsServiceStoreVoidPurchaseResponse, error) {
		res, err := c.StoreVoidPurchase(ctx, connect.NewRequest(&queryv1.PointsServiceStoreVoidPurchaseRequest{HackathonId: s.hackathon, PurchaseId: id, Restock: restock, Reason: reason}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}
	sale := s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.Quantity = 2 })
	if _, err := s.purchase(sale); err != nil {
		t.Fatal(err)
	}

	res, err := void(sale.PurchaseId, true, "  wrong buyer  ")
	if err != nil {
		t.Fatal(err)
	}
	p := res.Purchase
	if res.AlreadyVoided || p.VoidedAt == nil || p.GetVoidedById() != s.scanner || p.GetVoidReason() != "wrong buyer" || !p.Restocked {
		t.Errorf("voided = %v", res)
	}
	wantBalance(t, s.balance(s.scanner, s.buyerPID), earned, 0, earned)
	if got := s.stock(s.item); got == nil || *got != stocked {
		t.Errorf("stock = %v, want it back on the shelf", got)
	}
	if n, severity, meta := s.audited("points.store.voidPurchase", sale.PurchaseId); n != 1 || severity != "warn" ||
		!strings.Contains(meta, `"reason": "wrong buyer"`) || !strings.Contains(meta, `"restocked": true`) || !strings.Contains(meta, `"total": 60`) {
		t.Errorf("audit = %d %s %s", n, severity, meta)
	}

	// Voiding twice changes nothing: not the shelf, not the audit trail.
	again, err := void(sale.PurchaseId, true, "again")
	if err != nil || !again.AlreadyVoided || again.Purchase.GetVoidReason() != "wrong buyer" {
		t.Fatalf("second void = %v, %v", again, err)
	}
	if got := s.stock(s.item); got == nil || *got != stocked {
		t.Errorf("stock = %v after the second void", got)
	}
	if n, _, _ := s.audited("points.store.voidPurchase", sale.PurchaseId); n != 1 {
		t.Errorf("%d audit rows", n)
	}

	// Without restocking the shelf stays as the sale left it.
	plain := s.sale()
	if _, err := s.purchase(plain); err != nil {
		t.Fatal(err)
	}
	if res, err := void(plain.PurchaseId, false, "changed their mind"); err != nil || res.Purchase.Restocked {
		t.Fatalf("plain void = %v, %v", res, err)
	}
	if got := s.stock(s.item); got == nil || *got != stocked-1 {
		t.Errorf("stock = %v", got)
	}

	_, err = void(newUUID(s.rig), false, "x")
	rpctest.Refused(t, "unknown sale", err, connect.CodeNotFound, "That sale does not exist.")
	_, err = void(plain.PurchaseId, false, "   ")
	if got := violations(err); len(got) != 1 || got[0] != "Say why the sale is being voided" {
		t.Errorf("blank reason: %v", got)
	}
}

func TestVoidPurchaseCannotRestockWhatWasNeverCounted(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	uncounted := s.rig.item("Poster", price, -1)
	counted := s.sale()
	free := s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.ItemId = uncounted })
	for _, req := range []*queryv1.PointsServiceStorePurchaseRequest{counted, free} {
		if _, err := s.purchase(req); err != nil {
			t.Fatal(err)
		}
	}
	const cannot = "This sale cannot go back on the shelf count: stock was not being counted when it was sold, or is not now. Void it without restocking."
	void := func(id string) error {
		_, err := s.as(s.scanner).StoreVoidPurchase(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreVoidPurchaseRequest{HackathonId: s.hackathon, PurchaseId: id, Restock: true, Reason: "oops"}))
		return err
	}
	rpctest.Refused(t, "uncounted at the sale", void(free.PurchaseId), connect.CodeFailedPrecondition, cannot)

	// Counted at the sale, but nobody is counting now.
	s.exec(`UPDATE hackathon_store_item SET stock = NULL WHERE id = $1`, s.item)
	rpctest.Refused(t, "uncounted now", void(counted.PurchaseId), connect.CodeFailedPrecondition, cannot)
	// Or the item is gone.
	s.exec(`UPDATE hackathon_store_item SET stock = 4 WHERE id = $1`, s.item)
	s.exec(`DELETE FROM hackathon_store_item WHERE id = $1`, s.item)
	rpctest.Refused(t, "item deleted", void(counted.PurchaseId), connect.CodeFailedPrecondition, cannot)
	if n := s.count(`SELECT count(*) FROM hackathon_store_purchase WHERE voided_at IS NOT NULL`); n != 0 {
		t.Errorf("%d sales were voided by a refused void", n)
	}
}

func TestPurchasesListNewestFirstWithPagingAndWhetherAVoidCouldRestock(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	c := s.as(s.scanner)
	ctx := t.Context()
	_, otherPID := s.hacker("other", "checked_in")
	s.grant(otherPID, earned)
	uncounted := s.rig.item("Poster", price, -1)

	var ids []string
	for i, change := range []func(*queryv1.PointsServiceStorePurchaseRequest){
		func(*queryv1.PointsServiceStorePurchaseRequest) {},
		func(r *queryv1.PointsServiceStorePurchaseRequest) { r.ItemId = uncounted },
		func(r *queryv1.PointsServiceStorePurchaseRequest) { r.ParticipantId = otherPID },
		func(*queryv1.PointsServiceStorePurchaseRequest) {},
	} {
		req := s.sale(change)
		if _, err := s.purchase(req); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, req.PurchaseId)
		s.exec(`UPDATE hackathon_store_purchase SET created_at = now() - interval '1 hour' + $2 * interval '1 minute' WHERE id = $1`, req.PurchaseId, i)
	}
	s.exec(`UPDATE hackathon_store_purchase SET voided_at = now() WHERE id = $1`, ids[3])

	list := func(participant *string, limit, offset *int32) *queryv1.PointsServiceStorePurchasesResponse {
		t.Helper()
		res, err := c.StorePurchases(ctx, connect.NewRequest(&queryv1.PointsServiceStorePurchasesRequest{HackathonId: s.hackathon, ParticipantId: participant, Limit: limit, Offset: offset}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	all := list(nil, nil, nil)
	if all.Matching != 4 || len(all.Purchases) != 4 {
		t.Fatalf("all = %d of %d", len(all.Purchases), all.Matching)
	}
	for i, want := range []string{ids[3], ids[2], ids[1], ids[0]} {
		if all.Purchases[i].Id != want {
			t.Errorf("row %d = %s, want %s", i, all.Purchases[i].Id, want)
		}
	}
	// A void can restock only a sale that is still on and was counted, of an item
	// that is still counted.
	for i, want := range []bool{false, true, false, true} {
		if got := all.Purchases[i].CanRestock; got != want {
			t.Errorf("row %d can restock = %v, want %v", i, got, want)
		}
	}
	if first := all.Purchases[3]; first.GetActorName() != "User scanner" || first.ParticipantName != "Ada Lovelace buyer" {
		t.Errorf("names = %q, %q", first.GetActorName(), first.ParticipantName)
	}

	page := list(nil, ptr(int32(2)), ptr(int32(1)))
	if page.Matching != 4 || len(page.Purchases) != 2 || page.Purchases[0].Id != ids[2] || page.Purchases[1].Id != ids[1] {
		t.Errorf("page = %v", page)
	}
	mine := list(&s.buyerPID, nil, nil)
	if mine.Matching != 3 || len(mine.Purchases) != 3 {
		t.Errorf("one buyer = %d of %d", len(mine.Purchases), mine.Matching)
	}
	if theirs := list(&otherPID, nil, nil); theirs.Matching != 1 || theirs.Purchases[0].Id != ids[2] {
		t.Errorf("other buyer = %v", theirs)
	}

	for _, limit := range []int32{0, 101} {
		_, err := c.StorePurchases(ctx, connect.NewRequest(&queryv1.PointsServiceStorePurchasesRequest{HackathonId: s.hackathon, Limit: &limit}))
		if len(violations(err)) != 1 {
			t.Errorf("limit %d: %v", limit, err)
		}
	}
}

func TestSearchFindsAcceptedPeopleWithWhatTheyCanSpend(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	_, pending := s.hacker("pending", "pending")
	s.grant(pending, 5)
	c := s.as(s.scanner)
	search := func(q string) ([]*queryv1.PointsServiceBuyer, error) {
		res, err := c.StoreSearchParticipants(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreSearchParticipantsRequest{HackathonId: s.hackathon, Query: q}))
		if err != nil {
			return nil, err
		}
		return res.Msg.Items, nil
	}

	// By name, with the balance each can spend; pending people are not offered.
	found, err := search("  lovelace  ")
	if err != nil || len(found) != 2 {
		t.Fatalf("search = %v, %v", found, err)
	}
	for _, f := range found {
		wantBalance(t, f.Balance, earned, 0, earned)
	}
	// By email, and a % searches for itself.
	if found, _ := search(s.buyer + "@gatech"); len(found) != 1 || found[0].Id != s.buyerPID {
		t.Errorf("by email = %v", found)
	}
	if found, _ := search("%"); len(found) != 0 {
		t.Errorf("a bare %% matched %v", found)
	}
	if found, err := search("nobody"); err != nil || len(found) != 0 {
		t.Errorf("no match = %v, %v", found, err)
	}
	_, err = search("   ")
	if got := violations(err); len(got) != 1 || got[0] != "value length must be at least 1 characters" {
		t.Errorf("blank query: %v", got)
	}
	_, err = search(strings.Repeat("q", 121))
	if got := violations(err); len(got) != 1 || got[0] != fmt.Sprintf("value length must be at most %d characters", 120) {
		t.Errorf("long query: %v", got)
	}
}

func TestStoreSearchIsNotForABugTester(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	_, err := s.as(s.staff("tester", "bug_tester")).StoreSearchParticipants(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreSearchParticipantsRequest{HackathonId: s.hackathon, Query: "buyer"}))
	rpctest.Refused(t, "bug tester", err, connect.CodePermissionDenied, "Event staff access required")
}
