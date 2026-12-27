/**
 * Past club events the portal has no check-ins for, from the club's Instagram
 * posts. /events lists them with the ones in the database.
 */
export const PAST_EVENTS = [
  {
    title: "Recruiting strategy session with MLT",
    description: "Resume feedback and career advice from MLT.",
    location: "Howey L2",
    eventDate: new Date("2026-10-22T18:30:00-04:00"),
  },
  {
    title: "Vals AI: how AI models are tested",
    description:
      "People working in AI, finance, cybersecurity and engineering on evaluating models.",
    location: "Klaus 1443",
    eventDate: new Date("2026-09-17T18:30:00-04:00"),
  },
  {
    title: "Grok Bot Build Night",
    description: "Two hours of building AI bots together.",
    location: "MRDC 3403",
    eventDate: new Date("2026-09-16T18:00:00-04:00"),
  },
  {
    title: "Foundation models with Professor Vishwanath",
    description: "How foundation models are trained, and the open problems.",
    location: "Scheller 203",
    eventDate: new Date("2026-09-03T18:30:00-04:00"),
  },
].map((event) => ({
  ...event,
  id: event.eventDate.toISOString(),
  maxCheckIns: null,
  currentCheckIns: 0,
}));
