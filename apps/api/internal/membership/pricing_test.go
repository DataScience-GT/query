// ports: packages/db/src/services/pricing.test.ts
package membership

import "testing"

// pay is EntitlementForPayment on an amount and metadata, either of which may be
// absent.
func pay(amount *int32, metadata string) *Entitlement {
	var meta *string
	if metadata != "" {
		meta = &metadata
	}
	return EntitlementForPayment(meta, amount)
}

//go:fix inline
func cents(n int32) *int32 { return new(n) }

func TestEntitlementForPaymentBuysNothing(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		amount   *int32
		metadata string
	}{
		{"one dollar, no metadata", new(int32(100)), ""},
		{"one dollar, empty object", new(int32(100)), `{}`},
		{"one dollar stamped annual", new(int32(100)), `{"plan":"annual"}`},
		{"ten dollars stamped annual", new(int32(1000)), `{"plan":"annual"}`},
		{"fifteen dollars stamped annual", new(int32(1500)), `{"plan":"annual"}`},
		{"twenty-five dollars stamped semester", new(int32(2500)), `{"plan":"semester"}`},
		{"twenty-five dollars with bootcamp stamped annual", new(int32(2500)), `{"plan":"annual","bootcamp":"true"}`},
		{"fifteen dollars with bootcamp stamped semester", new(int32(1500)), `{"plan":"semester","bootcamp":"true"}`},
		{"an amount in no catalog row", new(int32(1700)), ""},
		{"no amount", nil, `{"plan":"annual"}`},
	} {
		if got := pay(c.amount, c.metadata); got != nil {
			t.Errorf("%s: bought %+v, want nothing", c.name, *got)
		}
	}
}

func TestEntitlementForPaymentHonoursStatedPlansAtTheExactCatalogPrice(t *testing.T) {
	t.Parallel()
	if got := pay(new(int32(2500)), `{"plan":"annual"}`); got == nil || *got != (Entitlement{Plan: Annual}) {
		t.Errorf("annual = %+v", got)
	}
	if got := pay(new(int32(1500)), `{"plan":"semester"}`); got == nil || got.Plan != Semester {
		t.Errorf("semester = %+v", got)
	}
	if got := pay(new(int32(3500)), `{"plan":"annual","bootcamp":"true"}`); got == nil || !got.Bootcamp {
		t.Errorf("annual with bootcamp = %+v", got)
	}
	if got := pay(new(int32(2500)), `{"plan":"semester","bootcamp":"true"}`); got == nil || got.Plan != Semester {
		t.Errorf("semester with bootcamp = %+v", got)
	}
}

func TestEntitlementForPaymentReadsAnUnlabelledPaymentByItsAmountAlone(t *testing.T) {
	t.Parallel()
	if got := pay(new(int32(2500)), ""); got == nil || got.Plan != Annual {
		t.Errorf("$25 = %+v", got)
	}
	if got := pay(new(int32(1500)), ""); got == nil || got.Plan != Semester {
		t.Errorf("$15 = %+v", got)
	}
	if got := pay(new(int32(1000)), ""); got == nil || !got.AddOnOnly {
		t.Errorf("$10 = %+v", got)
	}
}

func TestEntitlementForPaymentAcceptsTheAddOnMarkerOnlyAtTheAddOnPrice(t *testing.T) {
	t.Parallel()
	if got := pay(new(int32(1000)), `{"type":"bootcamp_addon"}`); got == nil || !got.AddOnOnly {
		t.Errorf("$10 add-on = %+v", got)
	}
	if got := pay(new(int32(2500)), `{"type":"bootcamp_addon"}`); got != nil {
		t.Errorf("$25 add-on = %+v, want nothing", *got)
	}
}

func TestEntitlementForPaymentTreatsUnreadableMetadataAsAbsent(t *testing.T) {
	t.Parallel()
	if got := pay(new(int32(2500)), "{nope"); got == nil || got.Plan != Annual {
		t.Errorf("got %+v", got)
	}
}

// ports: none, new in the Go backend (the price arithmetic has no TS test)
func TestPriceForCentsAndFormatCents(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		bootcamp bool
		plan     Plan
		want     int32
		text     string
	}{
		{false, Annual, 2500, "$25.00"},
		{false, Semester, 1500, "$15.00"},
		{true, Annual, 3500, "$35.00"},
		{true, Semester, 2500, "$25.00"},
	} {
		if got := PriceForCents(c.bootcamp, c.plan); got != c.want || FormatCents(got) != c.text {
			t.Errorf("PriceForCents(%v, %s) = %d, %s", c.bootcamp, c.plan, got, FormatCents(got))
		}
	}
	if FormatCents(1999) != "$19.99" || FormatCents(5) != "$0.05" {
		t.Errorf("FormatCents(1999) = %s, FormatCents(5) = %s", FormatCents(1999), FormatCents(5))
	}
}
