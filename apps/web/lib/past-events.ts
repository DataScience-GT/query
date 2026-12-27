type PastEvent = [
  date: string,
  title: string,
  location: string | null,
  description?: string,
];

/**
 * Picked past club events the portal has no check-ins for, from the club's
 * Georgia Tech Engage listing and Instagram: a mix of talks, workshops, career
 * nights and showcases. /events lists them with the ones in the database.
 */
const EVENTS: PastEvent[] = [
  [
    "2026-10-22",
    "Recruiting strategy session with MLT",
    "Howey L2",
    "Resume feedback and career advice.",
  ],
  ["2026-09-17", "Vals AI: how AI models are tested", "Klaus 1443"],
  ["2026-09-16", "Grok Bot Build Night", "MRDC 3403"],
  [
    "2026-09-03",
    "Foundation models with Professor Vishwanath",
    "Scheller 203",
    "How they are trained, and the open problems.",
  ],
  ["2026-04-20", "Spring project showcase", "Howey L4"],
  [
    "2026-02-12",
    "ML fashion workshop",
    "Scheller 101",
    "A crash course on image recognition.",
  ],
  ["2025-10-16", "Resume workshop with Microsoft employees", "Klaus 1443"],
  ["2025-08-28", "Databricks night", null],
  [
    "2023-10-19",
    "AWS machine learning lab",
    "Boggs B9",
    "A hands-on lab, then time with Amazon engineers.",
  ],
  ["2019-11-04", "Fireside chat with P&G's chief data officer", "Skiles 168"],
];

export const PAST_EVENTS = EVENTS.map(
  ([date, title, location, description = null]) => ({
    id: date,
    title,
    description,
    location,
    // Noon UTC is the same day in Atlanta. No start time is shown.
    eventDate: new Date(`${date}T12:00:00Z`),
    maxCheckIns: null,
    currentCheckIns: 0,
  }),
);
