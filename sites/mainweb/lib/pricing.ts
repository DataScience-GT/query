// Membership pricing for the UI. The backend holds the authoritative copy
// (sites/backend) and checks amounts on the claim paths; these only label and
// display. Cents, because that is what Stripe takes.
export const MEMBERSHIP_CENTS = 2500;

/** The same membership, bought for one semester instead of a year. */
export const SEMESTER_MEMBERSHIP_CENTS = 1500;

// Charged on top of the membership, not instead of it.
export const BOOTCAMP_ADDON_CENTS = 1000;

/** How long a membership was bought for. */
export type MembershipPlan = "annual" | "semester";

export const priceForCents = (
  withBootcamp: boolean,
  plan: MembershipPlan = "annual",
) =>
  (plan === "semester" ? SEMESTER_MEMBERSHIP_CENTS : MEMBERSHIP_CENTS) +
  (withBootcamp ? BOOTCAMP_ADDON_CENTS : 0);

/** "$25.00" for UI copy. */
export const formatCents = (cents: number) => `$${(cents / 100).toFixed(2)}`;
