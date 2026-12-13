// Package membership holds the membership rules: what a payment buys, how a
// grant extends a term, and how a paid, unlinked payment is claimed. It is the
// one copy of them, shared by the sign-in claim, the Stripe webhook and the
// staff tools.
package membership

import (
	"encoding/json"
	"fmt"
)

// Membership pricing, in cents, which is what Stripe takes. One place, because
// these numbers once lived inline in the checkout and in three pieces of UI copy,
// and drifted: hosted checkout charged $25 for the membership the modal priced
// at $15.
const (
	MembershipCents         = 2500
	SemesterMembershipCents = 1500
	// BootcampAddonCents is charged on top of either plan, since the bootcamp
	// runs for a semester either way.
	BootcampAddonCents = 1000
	// MaxMembershipChargeCents bounds what is treated as a membership charge: it
	// sits above the most expensive thing sold and nowhere near an invoice, so the
	// webhook and the reconcile path can ignore unrelated Stripe activity.
	MaxMembershipChargeCents = 10000
)

// BootcampAddonType marks a payment that bought the bootcamp alone. Nine paths
// grant memberships from a stored payment, and without this each reads a paid $10
// row as a bought year, so the marker travels on the payment.
const BootcampAddonType = "bootcamp_addon"

// Plan is how long a membership was bought for. A year and a semester are the
// same membership with the same access, and only the expiry differs.
type Plan string

const (
	Annual   Plan = "annual"
	Semester Plan = "semester"
)

// PriceForCents is what a plan costs, with the bootcamp add-on or without.
func PriceForCents(withBootcamp bool, plan Plan) int32 {
	cents := int32(MembershipCents)
	if plan == Semester {
		cents = SemesterMembershipCents
	}
	if withBootcamp {
		cents += BootcampAddonCents
	}
	return cents
}

// FormatCents is "$25.00", for UI copy and Stripe product descriptions.
func FormatCents(cents int32) string {
	return fmt.Sprintf("$%d.%02d", cents/100, cents%100)
}

// Entitlement is what a payment bought, once it is known.
type Entitlement struct {
	Plan      Plan
	Bootcamp  bool
	AddOnOnly bool
}

// EntitlementForCents is what an amount buys, or nil if it buys nothing. It is
// consulted only for a payment that did not come from the portal, such as a
// Stripe payment link or a Dashboard charge, which carries no metadata. Those
// were once granted a full year because an absent plan reads as annual, so a $1
// link bought a membership. The amount is exact rather than "at least": a member
// who pays the wrong amount should be looked at by a person. A semester plus the
// add-on costs the same as a year (1500 + 1000 = 2500), so an outside payment of
// that amount is read as the year, which cannot short-change someone who did buy
// the other.
func EntitlementForCents(cents *int32) *Entitlement {
	if cents == nil {
		return nil
	}
	switch *cents {
	case MembershipCents:
		return &Entitlement{Plan: Annual}
	case SemesterMembershipCents:
		return &Entitlement{Plan: Semester}
	case MembershipCents + BootcampAddonCents:
		return &Entitlement{Plan: Annual, Bootcamp: true}
	case BootcampAddonCents:
		// Buys the semester's bootcamp and nothing else. AddOnOnly is what stops $10
		// from minting a membership year.
		return &Entitlement{Plan: Annual, Bootcamp: true, AddOnOnly: true}
	}
	return nil
}

// EntitlementForPayment is what a stored or just-completed payment bought, judged
// by what was charged. Metadata alone is not enough: a payment link or Dashboard
// charge records "{}" or arbitrary metadata, and a missing plan used to read as a
// full year whatever the amount. Metadata that names a plan must match the
// catalog price for that plan and add-on exactly; metadata that names none falls
// back to the price table. Anything else buys nothing and is left for staff.
func EntitlementForPayment(metadata *string, amountTotal *int32) *Entitlement {
	if amountTotal == nil {
		return nil
	}
	amount := *amountTotal
	if metaField(metadata, "type") == BootcampAddonType {
		if amount == BootcampAddonCents {
			return &Entitlement{Plan: Annual, Bootcamp: true, AddOnOnly: true}
		}
		return nil
	}
	if plan := Plan(metaField(metadata, "plan")); plan == Annual || plan == Semester {
		bootcamp := metaField(metadata, "bootcamp") == "true"
		if amount == PriceForCents(bootcamp, plan) {
			return &Entitlement{Plan: plan, Bootcamp: bootcamp}
		}
		return nil
	}
	return EntitlementForCents(amountTotal)
}

// metaField is the string a payment's JSON metadata holds under key. The
// metadata is free-form text written by whichever path recorded the payment, and
// older rows predate the fields read out of it, so metadata that is absent, is
// not an object, or holds something other than a string under key reads as "".
func metaField(metadata *string, key string) string {
	if metadata == nil {
		return ""
	}
	var fields map[string]any
	if json.Unmarshal([]byte(*metadata), &fields) != nil {
		return ""
	}
	value, _ := fields[key].(string)
	return value
}
