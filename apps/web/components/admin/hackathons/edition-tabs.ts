/**
 * The edition page's tabs and where an address lands in them.
 *
 * The page has seven tabs. Three of them hold more than one view (Check-in,
 * People, Points and store), and the view is part of the address: a pasted link
 * lands where the sender was. The address is the URL hash, and every hash the
 * page ever used still resolves, so old bookmarks and the schedule links on the
 * hackathons list keep working.
 */

export const TABS = [
  { id: "applications", label: "Applications" },
  { id: "check-in", label: "Check-in" },
  { id: "schedule", label: "Schedule" },
  { id: "announcements", label: "Announcements" },
  { id: "people", label: "People" },
  { id: "points", label: "Points and store" },
  { id: "stats", label: "Stats" },
] as const;

export type TabId = (typeof TABS)[number]["id"];

/** The views inside a tab that has more than one. */
export const VIEWS = {
  "check-in": [
    { hash: "scanner", label: "Hackers" },
    { hash: "staff-check-in", label: "Judges and volunteers" },
  ],
  people: [
    { hash: "judges", label: "Judges" },
    { hash: "volunteers", label: "Volunteers" },
  ],
  points: [
    { hash: "points", label: "Points" },
    { hash: "store", label: "Store" },
  ],
} as const;

export type ViewHash = (typeof VIEWS)[keyof typeof VIEWS][number]["hash"];

export type EditionView = {
  tab: TabId;
  /** The hash of the view inside the tab, for a tab that has several. */
  view: ViewHash | null;
};

const DEFAULT_VIEW: Record<keyof typeof VIEWS, ViewHash> = {
  "check-in": "scanner",
  people: "judges",
  points: "points",
};

// Hashes the page answered to before it had seven tabs, and the names the tabs
// have now. A view's own hash is its tab's address too.
const HASHES: Record<string, EditionView> = {
  applications: { tab: "applications", view: null },
  attendees: { tab: "applications", view: null },
  schedule: { tab: "schedule", view: null },
  events: { tab: "schedule", view: null },
  announcements: { tab: "announcements", view: null },
  email: { tab: "announcements", view: null },
  stats: { tab: "stats", view: null },
  analytics: { tab: "stats", view: null },
  "check-in": { tab: "check-in", view: DEFAULT_VIEW["check-in"] },
  scanner: { tab: "check-in", view: "scanner" },
  "staff-check-in": { tab: "check-in", view: "staff-check-in" },
  people: { tab: "people", view: DEFAULT_VIEW.people },
  judges: { tab: "people", view: "judges" },
  volunteers: { tab: "people", view: "volunteers" },
  points: { tab: "points", view: "points" },
  store: { tab: "points", view: "store" },
};

/** Where a URL hash (with or without the "#") lands. Unknown means Applications. */
export function resolveView(hash: string): EditionView {
  const key = hash.replace(/^#/, "");
  const found = Object.hasOwn(HASHES, key) ? HASHES[key] : undefined;
  return found ?? { tab: "applications", view: null };
}
