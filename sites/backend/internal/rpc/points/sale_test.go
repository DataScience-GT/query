// ports: packages/api/src/.internal-tests/store-sale.db.test.ts
// ports: packages/api/src/.internal-tests/staff-check-in.db.test.ts (a volunteer is held out of every points.store tool)
package points_test

import (
	"fmt"
	"sync"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

const stocked = 5

// shop is an edition with a scanner, a checked-in buyer and one who has not
// arrived, each with 100 points, and a sticker that costs 30 with 5 on the shelf.
type shop struct {
	*rig
	scanner         string
	buyer, buyerPID string
	late, latePID   string
	item            string
}

func newShop(t *testing.T) *shop {
	t.Helper()
	r := newRig(t)
	s := &shop{rig: r, scanner: r.staff("scanner", "admin")}
	s.buyer, s.buyerPID = r.hacker("buyer", "checked_in")
	s.late, s.latePID = r.hacker("late", "approved")
	r.grant(s.buyerPID, earned)
	r.grant(s.latePID, earned)
	s.item = r.item("Sticker", price, stocked)
	return s
}

// sale is a fresh sale of one sticker to the buyer at the shelf price.
func (s *shop) sale(change ...func(*queryv1.PointsServiceStorePurchaseRequest)) *queryv1.PointsServiceStorePurchaseRequest {
	req := &queryv1.PointsServiceStorePurchaseRequest{
		HackathonId: s.hackathon, PurchaseId: newUUID(s.rig), ParticipantId: s.buyerPID, ItemId: s.item, Quantity: 1, UnitPrice: price,
	}
	for _, f := range change {
		f(req)
	}
	return req
}

func (s *shop) purchase(req *queryv1.PointsServiceStorePurchaseRequest) (*queryv1.PointsServiceStorePurchaseResponse, error) {
	s.t.Helper()
	res, err := s.as(s.scanner).StorePurchase(s.t.Context(), connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (s *shop) purchaseRows(participantID string) int {
	return s.count(`SELECT count(*) FROM hackathon_store_purchase WHERE participant_id = $1`, participantID)
}

func (s *shop) setStock(stock int) {
	s.exec(`UPDATE hackathon_store_item SET stock = $2 WHERE id = $1`, s.item, stock)
}

func wantBalance(t *testing.T, got *queryv1.PointsServiceBalance, earned, spent, available int32) {
	t.Helper()
	if got.Earned != earned || got.Spent != spent || got.Available != available {
		t.Errorf("balance = %d earned, %d spent, %d available; want %d, %d, %d", got.Earned, got.Spent, got.Available, earned, spent, available)
	}
}

func TestLookupShowsTheEarnedBalanceAfterAScan(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	res, err := s.as(s.scanner).StoreLookupParticipant(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreLookupParticipantRequest{HackathonId: s.hackathon, ParticipantId: s.buyerPID}))
	if err != nil {
		t.Fatal(err)
	}
	if res.Msg.Id != s.buyerPID || res.Msg.RegistrationStatus != "checked_in" {
		t.Errorf("lookup = %v", res.Msg)
	}
	wantBalance(t, res.Msg.Balance, earned, 0, earned)
	if res.Msg.Name != "Ada Lovelace buyer" || res.Msg.Email != s.buyer+"@gatech.edu" {
		t.Errorf("name %q, email %q", res.Msg.Name, res.Msg.Email)
	}
}

func TestLookupOfAPassFromAnotherHackathonSaysToSearch(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	_, elsewhere := s.hackerOf(s.newHackathon(), "elsewhere", "checked_in")
	_, err := s.as(s.scanner).StoreLookupParticipant(t.Context(), connect.NewRequest(&queryv1.PointsServiceStoreLookupParticipantRequest{HackathonId: s.hackathon, ParticipantId: elsewhere}))
	rpctest.Refused(t, "another edition's pass", err, connect.CodeNotFound, "That pass is not for this hackathon. Search for the person by name instead.")
}

func TestPurchaseTakesPriceTimesQuantityOffThePointsAndTheShelf(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const q = 2
	res, err := s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.Quantity = q }))
	if err != nil {
		t.Fatal(err)
	}
	if res.Replayed {
		t.Error("a first sale is not a replay")
	}
	p := res.Purchase
	if p.GetParticipantId() != s.buyerPID || p.GetItemId() != s.item || p.Quantity != q || p.UnitPrice != price || p.Total != price*q {
		t.Errorf("purchase = %v", p)
	}
	wantBalance(t, res.Balance, earned, price*q, earned-price*q)
	// What the station shows on the next scan.
	wantBalance(t, s.balance(s.scanner, s.buyerPID), earned, price*q, earned-price*q)
	if got := s.stock(s.item); got == nil || *got != stocked-q {
		t.Errorf("stock = %v, want %d", got, stocked-q)
	}
	if n := s.purchaseRows(s.buyerPID); n != 1 {
		t.Errorf("%d purchases", n)
	}
	if p.ParticipantName != "Ada Lovelace buyer" || !p.StockTracked || p.GetActorId() != s.scanner {
		t.Errorf("the row keeps %q, tracked %v, actor %q", p.ParticipantName, p.StockTracked, p.GetActorId())
	}
}

func TestPurchaseDoesNotChargeTwiceWhenTheSameSaleIsReplayed(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	req := s.sale()
	first, err := s.purchase(req)
	if err != nil || first.Replayed {
		t.Fatalf("first: %v, %v", first, err)
	}
	again, err := s.purchase(req)
	if err != nil {
		t.Fatal(err)
	}
	if !again.Replayed || again.Purchase.Id != req.PurchaseId {
		t.Errorf("replay = %v", again)
	}
	wantBalance(t, again.Balance, earned, price, earned-price)
	wantBalance(t, s.balance(s.scanner, s.buyerPID), earned, price, earned-price)
	if got := s.stock(s.item); got == nil || *got != stocked-1 {
		t.Errorf("stock = %v", got)
	}
	if n := s.purchaseRows(s.buyerPID); n != 1 {
		t.Errorf("%d purchases", n)
	}
}

func TestPurchaseIdReusedForADifferentSaleIsRefused(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const reused = "This sale's id was already used for a different sale. Start the sale again."
	req := s.sale()
	if _, err := s.purchase(req); err != nil {
		t.Fatal(err)
	}

	other := s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.PurchaseId = req.PurchaseId; r.Quantity = 2 })
	_, err := s.purchase(other)
	rpctest.Refused(t, "another quantity", err, connect.CodeAlreadyExists, reused)

	// Another buyer's locks do not collide with the first sale's, so the primary
	// key is what catches it.
	_, otherPID := s.hacker("other", "checked_in")
	s.grant(otherPID, earned)
	_, err = s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) {
		r.PurchaseId = req.PurchaseId
		r.ParticipantId = otherPID
	}))
	rpctest.Refused(t, "another buyer", err, connect.CodeAlreadyExists, reused)
	if s.purchaseRows(otherPID) != 0 || s.count(`SELECT count(*) FROM hackathon_store_purchase`) != 1 {
		t.Error("a refused sale left a row")
	}
}

func TestPurchaseRefusesWhatTheBuyerCannotAffordAndChargesNothing(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	// One unit more than they can pay for, with the shelf stocked for it.
	quantity := int32(earned/price + 1)
	s.setStock(20)

	_, err := s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.Quantity = quantity }))
	rpctest.Refused(t, "unaffordable", err, connect.CodeFailedPrecondition,
		fmt.Sprintf("Ada Lovelace buyer has %d points to spend; this costs %d.", earned, price*quantity))
	wantBalance(t, s.balance(s.scanner, s.buyerPID), earned, 0, earned)
	if got := s.stock(s.item); got == nil || *got != 20 {
		t.Errorf("stock = %v", got)
	}
	if n := s.purchaseRows(s.buyerPID); n != 0 {
		t.Errorf("%d purchases", n)
	}
}

func TestPurchaseRefusesWhenTheShelfCannotCoverItAndChargesNothing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		stock    int
		quantity int32
		message  string
	}{
		{1, 2, "Only 1 Sticker left."},
		{0, 1, "Sticker is sold out."},
	} {
		t.Run(tc.message, func(t *testing.T) {
			t.Parallel()
			s := newShop(t)
			// The points cover the sale, so only the shelf can be the reason to refuse.
			s.grant(s.buyerPID, price*int(tc.quantity))
			before := s.balance(s.scanner, s.buyerPID)
			s.setStock(tc.stock)

			_, err := s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.Quantity = tc.quantity }))
			rpctest.Refused(t, "short shelf", err, connect.CodeFailedPrecondition, tc.message)
			if got := s.balance(s.scanner, s.buyerPID); got.Available != before.Available || got.Spent != 0 {
				t.Errorf("balance moved: %v", got)
			}
			if got := s.stock(s.item); got == nil || int(*got) != tc.stock {
				t.Errorf("stock = %v", got)
			}
			if n := s.purchaseRows(s.buyerPID); n != 0 {
				t.Errorf("%d purchases", n)
			}
		})
	}
}

func TestPurchaseOfAnUncountedItemFollowsTheSoldOutSwitch(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	uncounted := s.rig.item("Poster", price, -1)
	req := func(r *queryv1.PointsServiceStorePurchaseRequest) { r.ItemId = uncounted }
	if res, err := s.purchase(s.sale(req)); err != nil || res.Purchase.StockTracked {
		t.Fatalf("uncounted sale: %v, %v", res, err)
	}
	s.exec(`UPDATE hackathon_store_item SET sold_out = true WHERE id = $1`, uncounted)
	_, err := s.purchase(s.sale(req))
	rpctest.Refused(t, "switched off", err, connect.CodeFailedPrecondition, "Poster is sold out.")
}

func TestPurchaseRefusesAHackerWhoHasNotCheckedIn(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	_, err := s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.ParticipantId = s.latePID }))
	rpctest.Refused(t, "unchecked", err, connect.CodeFailedPrecondition,
		"Ada Lovelace late has not checked in at the registration desk, so they cannot spend points yet.")
	wantBalance(t, s.balance(s.scanner, s.latePID), earned, 0, earned)
	if n := s.purchaseRows(s.latePID); n != 0 {
		t.Errorf("%d purchases", n)
	}
	if got := s.stock(s.item); got == nil || *got != stocked {
		t.Errorf("stock = %v", got)
	}
}

func TestPurchaseRefusesAStaleUnitPrice(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	s.exec(`UPDATE hackathon_store_item SET price = $2 WHERE id = $1`, s.item, price+5)
	_, err := s.purchase(s.sale())
	rpctest.Refused(t, "stale price", err, connect.CodeAlreadyExists, "Sticker now costs 35 points. Check the new total with the buyer and try again.")
	wantBalance(t, s.balance(s.scanner, s.buyerPID), earned, 0, earned)
	if got := s.stock(s.item); got == nil || *got != stocked {
		t.Errorf("stock = %v", got)
	}
}

func TestPurchaseOfAnArchivedOrUnknownItemSaysToReload(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	const gone = "That item is no longer in the store. Reload the catalog."
	s.exec(`UPDATE hackathon_store_item SET archived = true WHERE id = $1`, s.item)
	_, err := s.purchase(s.sale())
	rpctest.Refused(t, "archived", err, connect.CodeNotFound, gone)
	_, err = s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.ItemId = newUUID(s.rig) }))
	rpctest.Refused(t, "unknown", err, connect.CodeNotFound, gone)
	_, err = s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.ParticipantId = newUUID(s.rig) }))
	rpctest.Refused(t, "unknown buyer", err, connect.CodeNotFound, "That person is not registered for this hackathon.")
}

func TestPurchaseQuantityAndPriceRulesKeepTheirMessages(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	for quantity, want := range map[int32]string{0: "Buy at least one", 21: "At most 20 of one item per sale"} {
		_, err := s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.Quantity = quantity }))
		if got := violations(err); len(got) != 1 || got[0] != want {
			t.Errorf("quantity %d: %v, want %q", quantity, got, want)
		}
	}
	_, err := s.purchase(s.sale(func(r *queryv1.PointsServiceStorePurchaseRequest) { r.UnitPrice = -1 }))
	if got := violations(err); len(got) != 1 || got[0] != "A price cannot be negative" {
		t.Errorf("price: %v", got)
	}
}

// Two stations selling to one buyer queue on the buyer's row, and each reads the
// balance the other left behind.
func TestConcurrentPurchasesNeverOverspendABalance(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	// 100 points buys three stickers at 30, however many stations try at once.
	s.setStock(50)
	const stations = 8
	var wg sync.WaitGroup
	results := make([]error, stations)
	for i := range stations {
		wg.Go(func() { _, results[i] = s.purchase(s.sale()) })
	}
	wg.Wait()

	sold := 0
	for _, err := range results {
		if err == nil {
			sold++
		}
	}
	for _, err := range results {
		if err != nil {
			rpctest.Refused(t, "overspend", err, connect.CodeFailedPrecondition, fmt.Sprintf("Ada Lovelace buyer has %d points to spend; this costs %d.", earned-sold*price, price))
		}
	}
	if sold != earned/price {
		t.Errorf("%d sales went through, want %d", sold, earned/price)
	}
	if got := s.balance(s.scanner, s.buyerPID); got.Spent != int32(sold*price) || got.Available != int32(earned-sold*price) {
		t.Errorf("balance = %v after %d sales", got, sold)
	}
	if got := s.stock(s.item); got == nil || int(*got) != 50-sold {
		t.Errorf("stock = %v after %d sales", got, sold)
	}
}

func TestAVolunteerIsHeldOutOfEveryStoreToolUntilCheckedIn(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	volunteer := s.staff("volunteer", "volunteer")
	s.exec(`INSERT INTO hackathon_volunteer_application (user_id, hackathon_id, status, mode, answers) VALUES ($1, $2, 'approved', 'in_person', '{"mode":"in_person"}')`, volunteer, s.hackathon)
	c := s.as(volunteer)
	ctx := t.Context()
	const notIn = "Check in at the registration desk before you start your shift."
	h := s.hackathon

	_, err := c.StoreItems(ctx, connect.NewRequest(&queryv1.PointsServiceStoreItemsRequest{HackathonId: h}))
	rpctest.Refused(t, "items", err, connect.CodePermissionDenied, notIn)
	_, err = c.StoreSearchParticipants(ctx, connect.NewRequest(&queryv1.PointsServiceStoreSearchParticipantsRequest{HackathonId: h, Query: "buyer"}))
	rpctest.Refused(t, "search", err, connect.CodePermissionDenied, notIn)
	_, err = c.StoreLookupParticipant(ctx, connect.NewRequest(&queryv1.PointsServiceStoreLookupParticipantRequest{HackathonId: h, ParticipantId: s.buyerPID}))
	rpctest.Refused(t, "lookup", err, connect.CodePermissionDenied, notIn)
	_, err = c.StorePurchases(ctx, connect.NewRequest(&queryv1.PointsServiceStorePurchasesRequest{HackathonId: h}))
	rpctest.Refused(t, "purchases", err, connect.CodePermissionDenied, notIn)
	_, err = c.StorePurchase(ctx, connect.NewRequest(s.sale()))
	rpctest.Refused(t, "purchase", err, connect.CodePermissionDenied, notIn)
	if n := s.purchaseRows(s.buyerPID); n != 0 {
		t.Errorf("%d purchases", n)
	}

	// Checked in, the same calls work.
	s.exec(`UPDATE hackathon_volunteer_application SET checked_in_at = now() WHERE user_id = $1`, volunteer)
	if _, err := c.StorePurchase(ctx, connect.NewRequest(s.sale())); err != nil {
		t.Errorf("checked-in volunteer: %v", err)
	}

	// And one with no application, or one for another edition, is held out too.
	bare := s.staff("bare", "volunteer")
	_, err = s.as(bare).StoreItems(ctx, connect.NewRequest(&queryv1.PointsServiceStoreItemsRequest{HackathonId: h}))
	rpctest.Refused(t, "no application", err, connect.CodePermissionDenied,
		"You have no approved volunteer application for this hackathon, so you can't staff it yet. Ask an organizer.")
}

func TestOnlyFullStaffAdjustsTheCatalogAndABugTesterOnlyReads(t *testing.T) {
	t.Parallel()
	s := newShop(t)
	tester := s.staff("tester", "bug_tester")
	h := s.hackathon
	ctx := t.Context()
	c := s.as(tester)

	// The table's reads are open to a bug tester; its sale is not.
	if _, err := c.StoreItems(ctx, connect.NewRequest(&queryv1.PointsServiceStoreItemsRequest{HackathonId: h})); err != nil {
		t.Errorf("items: %v", err)
	}
	_, err := c.StorePurchase(ctx, connect.NewRequest(s.sale()))
	rpctest.Refused(t, "bug tester sale", err, connect.CodePermissionDenied, "Bug testers have read-only access. Ask an admin to make this change.")

	// A volunteer, even a checked-in one, is not full staff.
	volunteer := s.staff("vol", "volunteer")
	_, err = s.as(volunteer).StoreCreateItem(ctx, connect.NewRequest(&queryv1.PointsServiceStoreCreateItemRequest{HackathonId: h, Name: "Pin", Price: 5}))
	rpctest.Refused(t, "volunteer create", err, connect.CodePermissionDenied, "Admin access required")
	_, err = s.as(s.buyer).StoreItems(ctx, connect.NewRequest(&queryv1.PointsServiceStoreItemsRequest{HackathonId: h}))
	rpctest.Refused(t, "hacker items", err, connect.CodePermissionDenied, "Event staff access required")
}
