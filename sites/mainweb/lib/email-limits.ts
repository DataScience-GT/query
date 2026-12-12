// How many people one mass send may reach from the attendees table. Mirrors
// the backend's cap (sites/backend), which rejects a larger chunk. Two
// ceilings sit behind it: the mail account's daily quota (consumer Gmail,
// ~500/day, shared with sign-in codes) and Cloud Run's 300s kill. Raise it
// once the provider leaves Gmail.
export const MASS_EMAIL_BATCH = 200;
