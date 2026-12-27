package points

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/DataScience-GT/query/apps/api/internal/audit"
	"github.com/DataScience-GT/query/apps/api/internal/auth"
	"github.com/DataScience-GT/query/apps/api/internal/db"
	"github.com/DataScience-GT/query/apps/api/internal/dbq"
	queryv1 "github.com/DataScience-GT/query/apps/api/internal/gen/query/v1"
	"github.com/DataScience-GT/query/apps/api/internal/jstext"
	domain "github.com/DataScience-GT/query/apps/api/internal/points"
	"github.com/DataScience-GT/query/apps/api/internal/ptr"
	"github.com/DataScience-GT/query/apps/api/internal/rpc"
	"github.com/DataScience-GT/query/apps/api/internal/rpc/initiative"
)

const (
	hackathonNotFound = "Hackathon not found"
	itemGone          = "That item is no longer in the store."
	saleIDReused      = "This sale's id was already used for a different sale. Start the sale again."
)

func staleItem(name string) *connect.Error {
	return rpc.Conflict(fmt.Sprintf("Someone changed %s since you opened it. Reload to see their changes, then edit again.", name))
}

// itemName is an item's name, trimmed, which has to be 1 to 120 characters.
func itemName(form *initiative.Form, value string) string {
	value = jstext.Trim(value)
	switch n := jstext.UTF16Len(value); {
	case n < 1:
		form.Violate("name", "Give the item a name")
	case n > 120:
		form.Violate("name", "Keep the name under 120 characters")
	}
	return value
}

func settingsOf(r dbq.PointsStoreSettingsRow) (visible, open bool, location *string) {
	return r.StoreCatalogVisible, r.StoreOpen, r.StoreLocation
}

// StoreSettings is whether the catalog is shown and the table open, and where the
// pickup is.
func (s *Service) StoreSettings(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreSettingsRequest]) (*connect.Response[queryv1.PointsServiceStoreSettingsResponse], error) {
	r, err := dbq.New(s.db).PointsStoreSettings(ctx, req.Msg.HackathonId)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(hackathonNotFound)
	}
	if err != nil {
		return nil, err
	}
	visible, open, location := settingsOf(r)
	return connect.NewResponse(&queryv1.PointsServiceStoreSettingsResponse{CatalogVisible: visible, Open: open, Location: location}), nil
}

// StoreUpdateSettings changes what the request names. Visibility and open are
// separate on purpose: a catalog can go up the night before so hackers can plan,
// while the table opens on Sunday.
func (s *Service) StoreUpdateSettings(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreUpdateSettingsRequest]) (*connect.Response[queryv1.PointsServiceStoreUpdateSettingsResponse], error) {
	m := req.Msg
	var form initiative.Form
	location := form.Optional("location", m.Location, 240)
	if err := form.Err(); err != nil {
		return nil, err
	}
	updated, err := dbq.New(s.db).PointsUpdateStoreSettings(ctx, dbq.PointsUpdateStoreSettingsParams{
		ID: m.HackathonId, CatalogVisible: m.CatalogVisible, Open: m.Open,
		SetLocation: m.Location != nil, Location: ptr.NilIfEmpty(location), UpdatedAt: rpc.Now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(hackathonNotFound)
	}
	if err != nil {
		return nil, err
	}
	// getById serves the hackathon row from cache, store columns included.
	rpc.CacheFrom(ctx).Delete(hackathonKey(m.HackathonId))

	s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: "points.store.updateSettings", ResourceID: m.HackathonId, Metadata: map[string]any{
		"catalogVisible": updated.StoreCatalogVisible, "open": updated.StoreOpen, "location": updated.StoreLocation,
	}})
	return connect.NewResponse(&queryv1.PointsServiceStoreUpdateSettingsResponse{
		CatalogVisible: updated.StoreCatalogVisible, Open: updated.StoreOpen, Location: updated.StoreLocation,
	}), nil
}

func itemMessage(i dbq.HackathonStoreItem) *queryv1.PointsServiceStoreItem {
	return &queryv1.PointsServiceStoreItem{
		Id: i.ID, HackathonId: i.HackathonID, Name: i.Name, Description: i.Description, Price: i.Price, Stock: i.Stock,
		SoldOut: i.SoldOut, Archived: i.Archived, DisplayOrder: i.DisplayOrder, Revision: i.Revision,
		CreatedAt: rpc.TS(i.CreatedAt), UpdatedAt: rpc.TS(i.UpdatedAt),
	}
}

// StoreItems is the catalog as the table sees it: archived items only on request,
// because their purchases still point at them.
func (s *Service) StoreItems(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreItemsRequest]) (*connect.Response[queryv1.PointsServiceStoreItemsResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	rows, err := dbq.New(s.db).PointsStoreItems(ctx, dbq.PointsStoreItemsParams{HackathonID: m.HackathonId, IncludeArchived: m.IncludeArchived})
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.PointsServiceStoreItem, len(rows))
	for i, r := range rows {
		items[i] = itemMessage(r)
	}
	return connect.NewResponse(&queryv1.PointsServiceStoreItemsResponse{Items: items}), nil
}

// StoreCreateItem adds an item.
func (s *Service) StoreCreateItem(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreCreateItemRequest]) (*connect.Response[queryv1.PointsServiceStoreCreateItemResponse], error) {
	m := req.Msg
	var form initiative.Form
	name := itemName(&form, m.Name)
	description := form.Optional("description", m.Description, 2000)
	if err := form.Err(); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	if _, err := q.PointsHackathonExists(ctx, m.HackathonId); errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(hackathonNotFound)
	} else if err != nil {
		return nil, err
	}
	var displayOrder int32
	if m.DisplayOrder != nil {
		displayOrder = *m.DisplayOrder
	}
	i, err := q.PointsInsertStoreItem(ctx, dbq.PointsInsertStoreItemParams{
		HackathonID: m.HackathonId, Name: name, Description: ptr.NilIfEmpty(description), Price: m.Price, Stock: m.Stock,
		// The switch means nothing while stock is counted.
		SoldOut: m.Stock == nil && m.SoldOut, DisplayOrder: displayOrder,
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.PointsServiceStoreCreateItemResponse{
		Id: i.ID, HackathonId: i.HackathonID, Name: i.Name, Description: i.Description, Price: i.Price, Stock: i.Stock,
		SoldOut: i.SoldOut, Archived: i.Archived, DisplayOrder: i.DisplayOrder, Revision: i.Revision,
		CreatedAt: rpc.TS(i.CreatedAt), UpdatedAt: rpc.TS(i.UpdatedAt),
	}), nil
}

// StoreUpdateItem makes partial edits, guarded by the revision the form was opened
// at. A sale bumps the revision too, so a stale form cannot write its old stock
// count over a decrement that happened while it was open.
func (s *Service) StoreUpdateItem(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreUpdateItemRequest]) (*connect.Response[queryv1.PointsServiceStoreUpdateItemResponse], error) {
	m := req.Msg
	var form initiative.Form
	var name *string
	if m.Name != nil {
		n := itemName(&form, *m.Name)
		name = &n
	}
	description := form.Optional("description", m.Description, 2000)
	if err := form.Err(); err != nil {
		return nil, err
	}
	q := dbq.New(s.db)
	current, err := q.PointsStoreItem(ctx, dbq.PointsStoreItemParams{ID: m.ItemId, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound(itemGone)
	}
	if err != nil {
		return nil, err
	}
	if current.Revision != m.Revision {
		return nil, staleItem(current.Name)
	}

	stock := current.Stock
	switch v := m.Stock.(type) {
	case *queryv1.PointsServiceStoreUpdateItemRequest_StockCount:
		stock = &v.StockCount
	case *queryv1.PointsServiceStoreUpdateItemRequest_StockUncounted:
		stock = nil
	}
	soldOut := current.SoldOut
	if m.SoldOut != nil {
		soldOut = *m.SoldOut
	}
	i, err := q.PointsUpdateStoreItem(ctx, dbq.PointsUpdateStoreItemParams{
		ID: current.ID, Revision: m.Revision, Name: name, SetDescription: m.Description != nil, Description: ptr.NilIfEmpty(description),
		Price: m.Price, Stock: stock, SoldOut: stock == nil && soldOut, Archived: m.Archived, DisplayOrder: m.DisplayOrder, UpdatedAt: rpc.Now(),
	})
	// Someone saved, or something sold, between the read and the write.
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, staleItem(current.Name)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.PointsServiceStoreUpdateItemResponse{
		Id: i.ID, HackathonId: i.HackathonID, Name: i.Name, Description: i.Description, Price: i.Price, Stock: i.Stock,
		SoldOut: i.SoldOut, Archived: i.Archived, DisplayOrder: i.DisplayOrder, Revision: i.Revision,
		CreatedAt: rpc.TS(i.CreatedAt), UpdatedAt: rpc.TS(i.UpdatedAt),
	}), nil
}

// StoreDeleteItem removes an item nobody has bought. Once there are purchases,
// archiving takes it out of the catalog and keeps the link a restock needs.
func (s *Service) StoreDeleteItem(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreDeleteItemRequest]) (*connect.Response[queryv1.PointsServiceStoreDeleteItemResponse], error) {
	m := req.Msg
	var item dbq.PointsLockStoreItemRow
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Locked as a sale locks it, so a sale in flight finishes before the count.
		locked, err := q.PointsLockStoreItem(ctx, dbq.PointsLockStoreItemParams{ID: m.ItemId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound(itemGone)
		}
		if err != nil {
			return err
		}
		sold, err := q.PointsStoreItemSales(ctx, &locked.ID)
		if err != nil {
			return err
		}
		if sold > 0 {
			plural := "s"
			if sold == 1 {
				plural = ""
			}
			return rpc.Conflict(fmt.Sprintf("%s is on %d purchase%s. Archive it instead; that takes it out of the catalog and keeps its history.", locked.Name, sold, plural))
		}
		item = locked
		return q.PointsDeleteStoreItem(ctx, locked.ID)
	})
	if err != nil {
		return nil, err
	}
	s.record(ctx, audit.Entry{UserID: rpc.CallerFrom(ctx).ID, Action: "points.store.deleteItem", ResourceID: item.ID, Metadata: map[string]any{
		"hackathonId": m.HackathonId, "name": item.Name,
	}})
	return connect.NewResponse(&queryv1.PointsServiceStoreDeleteItemResponse{Success: true}), nil
}

// StoreSearchParticipants finds the buyer by name or email, with what they can
// spend.
func (s *Service) StoreSearchParticipants(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreSearchParticipantsRequest]) (*connect.Response[queryv1.PointsServiceStoreSearchParticipantsResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	// Searching by email confirms that an account exists; a read-only QA account has no need.
	if auth.IsBugTester(rpc.CallerFrom(ctx).Admin.Role) {
		return nil, rpc.Refuse(connect.CodePermissionDenied, "Event staff access required")
	}
	var form initiative.Form
	query := form.Text("query", m.Query, 1, 120, "")
	if err := form.Err(); err != nil {
		return nil, err
	}
	matches, err := domain.SearchParticipants(ctx, s.db, m.HackathonId, query, 20)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(matches))
	for i, match := range matches {
		ids[i] = match.ID
	}
	balances, err := domain.BalancesFor(ctx, s.db, m.HackathonId, ids)
	if err != nil {
		return nil, err
	}
	items := make([]*queryv1.PointsServiceBuyer, len(matches))
	for i, match := range matches {
		items[i] = &queryv1.PointsServiceBuyer{
			Id: match.ID, Name: match.Name, Email: match.Email, RegistrationStatus: match.RegistrationStatus,
			Balance: balanceOf(balances[match.ID]),
		}
	}
	return connect.NewResponse(&queryv1.PointsServiceStoreSearchParticipantsResponse{Items: items}), nil
}

// StoreLookupParticipant is the buyer from a scanned pass, which carries only
// their participant id.
func (s *Service) StoreLookupParticipant(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreLookupParticipantRequest]) (*connect.Response[queryv1.PointsServiceStoreLookupParticipantResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	if rpc.IsBugTester(ctx) {
		return nil, rpc.Refuse(connect.CodePermissionDenied, "Event staff access required")
	}
	p, err := dbq.New(s.db).PointsParticipant(ctx, dbq.PointsParticipantParams{ID: m.ParticipantId, HackathonID: m.HackathonId})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rpc.NotFound("That pass is not for this hackathon. Search for the person by name instead.")
	}
	if err != nil {
		return nil, err
	}
	balance, err := domain.ReadBalance(ctx, s.db, p.ID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&queryv1.PointsServiceStoreLookupParticipantResponse{
		Id: p.ID, Name: fullName(p.FirstName, p.LastName, p.AccountName, p.Email), Email: p.Email,
		RegistrationStatus: p.RegistrationStatus, Balance: balanceOf(balance),
	}), nil
}

func purchaseMessage(p dbq.HackathonStorePurchase) *queryv1.PointsServicePurchase {
	return &queryv1.PointsServicePurchase{
		Id: p.ID, HackathonId: p.HackathonID, ParticipantId: p.ParticipantID, ParticipantName: p.ParticipantName,
		ItemId: p.ItemID, ItemName: p.ItemName, UnitPrice: p.UnitPrice, Quantity: p.Quantity, Total: p.Total,
		StockTracked: p.StockTracked, ActorId: p.ActorID, CreatedAt: rpc.TS(p.CreatedAt), VoidedAt: rpc.TSPtr(p.VoidedAt),
		VoidedById: p.VoidedByID, VoidReason: p.VoidReason, Restocked: p.Restocked,
	}
}

// StorePurchase is one sale at the table. The id comes from the station's browser
// and is the idempotency key: a retry after a dropped response finds the sale it
// already made instead of charging twice.
func (s *Service) StorePurchase(ctx context.Context, req *connect.Request[queryv1.PointsServiceStorePurchaseRequest]) (*connect.Response[queryv1.PointsServiceStorePurchaseResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	actor := rpc.CallerFrom(ctx).ID

	var res *queryv1.PointsServiceStorePurchaseResponse
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		// Participant first, then item. Two sales to one person, or a sale and a
		// deduction, queue here and each reads the balance the other left behind;
		// that is what stops two stations overspending it.
		buyer, err := q.PointsBuyerForUpdate(ctx, dbq.PointsBuyerForUpdateParams{ID: m.ParticipantId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound(notRegistered)
		}
		if err != nil {
			return err
		}

		existing, err := q.PointsPurchase(ctx, m.PurchaseId)
		if err == nil {
			same := existing.HackathonID == m.HackathonId && existing.ParticipantID != nil && *existing.ParticipantID == m.ParticipantId &&
				existing.ItemID != nil && *existing.ItemID == m.ItemId && existing.Quantity == m.Quantity && existing.UnitPrice == m.UnitPrice
			if !same {
				return rpc.Conflict(saleIDReused)
			}
			balance, err := domain.ReadBalance(ctx, tx, buyer.ID)
			if err != nil {
				return err
			}
			res = &queryv1.PointsServiceStorePurchaseResponse{Purchase: purchaseMessage(existing), Replayed: true, Balance: balanceOf(balance)}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		name := fullName(buyer.FirstName, buyer.LastName, buyer.AccountName, buyer.Email)
		if buyer.RegistrationStatus != "checked_in" {
			return rpc.PreconditionFailed(fmt.Sprintf("%s has not checked in at the registration desk, so they cannot spend points yet.", name))
		}

		item, err := q.PointsItemForUpdate(ctx, dbq.PointsItemForUpdateParams{ID: m.ItemId, HackathonID: m.HackathonId})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err != nil || item.Archived {
			return rpc.NotFound("That item is no longer in the store. Reload the catalog.")
		}
		if item.Price != m.UnitPrice {
			return rpc.Conflict(fmt.Sprintf("%s now costs %d points. Check the new total with the buyer and try again.", item.Name, item.Price))
		}
		if !domain.CanSupply(domain.Stocked{Stock: item.Stock, SoldOut: item.SoldOut}, m.Quantity) {
			if item.Stock == nil || *item.Stock == 0 {
				return rpc.PreconditionFailed(item.Name + " is sold out.")
			}
			return rpc.PreconditionFailed(fmt.Sprintf("Only %d %s left.", *item.Stock, item.Name))
		}

		total := item.Price * m.Quantity
		balance, err := domain.ReadBalance(ctx, tx, buyer.ID)
		if err != nil {
			return err
		}
		if total > balance.Available {
			return rpc.PreconditionFailed(fmt.Sprintf("%s has %d points to spend; this costs %d.", name, balance.Available, total))
		}

		purchase, err := q.PointsInsertPurchase(ctx, dbq.PointsInsertPurchaseParams{
			ID: m.PurchaseId, HackathonID: m.HackathonId, ParticipantID: &buyer.ID, ParticipantName: name, ItemID: &item.ID,
			ItemName: item.Name, UnitPrice: item.Price, Quantity: m.Quantity, Total: total, StockTracked: item.Stock != nil, ActorID: &actor,
		})
		if err != nil {
			return err
		}
		if item.Stock != nil {
			if err := q.PointsSetStock(ctx, dbq.PointsSetStockParams{ID: item.ID, Stock: *item.Stock - m.Quantity, UpdatedAt: rpc.Now()}); err != nil {
				return err
			}
		}
		// Affordable means earned - spent covered the total, so this stays exact
		// without the clamp.
		res = &queryv1.PointsServiceStorePurchaseResponse{Purchase: purchaseMessage(purchase), Balance: balanceOf(domain.Balance{
			Earned: balance.Earned, Spent: balance.Spent + total, Available: balance.Available - total,
		})}
		return nil
	})
	// The same id sent for a different buyer: their locks do not collide, so the
	// primary key is what catches it.
	if db.IsUniqueViolation(err) {
		return nil, rpc.Conflict(saleIDReused)
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

// StoreVoidPurchase undoes a sale and gives the points back. The row stays, marked
// voided, so history shows what happened. Voiding twice changes nothing.
func (s *Service) StoreVoidPurchase(ctx context.Context, req *connect.Request[queryv1.PointsServiceStoreVoidPurchaseRequest]) (*connect.Response[queryv1.PointsServiceStoreVoidPurchaseResponse], error) {
	m := req.Msg
	var form initiative.Form
	reason := form.Text("reason", m.Reason, 1, 300, "Say why the sale is being voided")
	if err := form.Err(); err != nil {
		return nil, err
	}
	actor := rpc.CallerFrom(ctx).ID

	var purchase dbq.HackathonStorePurchase
	var changed bool
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var err error
		purchase, err = q.PointsPurchaseForUpdate(ctx, dbq.PointsPurchaseForUpdateParams{ID: m.PurchaseId, HackathonID: m.HackathonId})
		if errors.Is(err, pgx.ErrNoRows) {
			return rpc.NotFound("That sale does not exist.")
		}
		if err != nil {
			return err
		}
		if purchase.VoidedAt != nil {
			return nil
		}

		if m.Restock {
			var item dbq.HackathonStoreItem
			found := false
			if purchase.ItemID != nil {
				item, err = q.PointsItemByID(ctx, *purchase.ItemID)
				if err != nil && !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
				found = err == nil
			}
			if !purchase.StockTracked || !found || item.Stock == nil {
				return rpc.PreconditionFailed("This sale cannot go back on the shelf count: stock was not being counted when it was sold, or is not now. Void it without restocking.")
			}
			if err := q.PointsSetStock(ctx, dbq.PointsSetStockParams{ID: item.ID, Stock: *item.Stock + purchase.Quantity, UpdatedAt: rpc.Now()}); err != nil {
				return err
			}
		}

		purchase, err = q.PointsVoidPurchase(ctx, dbq.PointsVoidPurchaseParams{
			ID: purchase.ID, VoidedAt: rpc.Now(), VoidedByID: &actor, VoidReason: &reason, Restocked: m.Restock,
		})
		changed = true
		return err
	})
	if err != nil {
		return nil, err
	}

	if changed {
		s.record(ctx, audit.Entry{UserID: actor, Action: "points.store.voidPurchase", ResourceID: m.PurchaseId, Severity: dbq.SecuritySeverityWarn, Metadata: map[string]any{
			"hackathonId": m.HackathonId, "participantId": purchase.ParticipantID, "itemName": purchase.ItemName, "total": purchase.Total,
			"restocked": m.Restock, "reason": reason,
		}})
	}
	return connect.NewResponse(&queryv1.PointsServiceStoreVoidPurchaseResponse{Purchase: purchaseMessage(purchase), AlreadyVoided: !changed}), nil
}

// StorePurchases is the sales, newest first, for the whole store or one buyer.
func (s *Service) StorePurchases(ctx context.Context, req *connect.Request[queryv1.PointsServiceStorePurchasesRequest]) (*connect.Response[queryv1.PointsServiceStorePurchasesResponse], error) {
	m := req.Msg
	if err := s.desk.RequireHackathonScanner(ctx, m.HackathonId); err != nil {
		return nil, err
	}
	limit, offset := int32(50), int32(0)
	if m.Limit != nil {
		limit = *m.Limit
	}
	if m.Offset != nil {
		offset = *m.Offset
	}
	q := dbq.New(s.db)
	rows, err := q.PointsPurchases(ctx, dbq.PointsPurchasesParams{HackathonID: m.HackathonId, ParticipantID: m.ParticipantId, RowLimit: limit, RowOffset: offset})
	if err != nil {
		return nil, err
	}
	matching, err := q.PointsPurchaseCount(ctx, dbq.PointsPurchaseCountParams{HackathonID: m.HackathonId, ParticipantID: m.ParticipantId})
	if err != nil {
		return nil, err
	}
	sales := make([]*queryv1.PointsServiceSale, len(rows))
	for i, r := range rows {
		sales[i] = &queryv1.PointsServiceSale{
			Id: r.ID, ParticipantId: r.ParticipantID, ParticipantName: r.ParticipantName, ItemId: r.ItemID, ItemName: r.ItemName,
			UnitPrice: r.UnitPrice, Quantity: r.Quantity, Total: r.Total, StockTracked: r.StockTracked, CreatedAt: rpc.TS(r.CreatedAt),
			VoidedAt: rpc.TSPtr(r.VoidedAt), VoidReason: r.VoidReason, Restocked: r.Restocked, ActorName: r.ActorName,
			CanRestock: r.VoidedAt == nil && r.StockTracked && r.ItemStock != nil,
		}
		if rpc.IsBugTester(ctx) {
			sales[i].ParticipantName = cmp.Or(rpc.HideAddress(sales[i].ParticipantName), unnamed)
		}
	}
	return connect.NewResponse(&queryv1.PointsServiceStorePurchasesResponse{Purchases: sales, Matching: matching}), nil
}
