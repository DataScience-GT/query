import { JOIN_HREF } from "@/lib/club-projects";

import { HACKLYTICS_URL } from "@query/core";

/** The public site's pages, as the header, the phone menu and the footer list them. */
export const PUBLIC_PAGES = [
  { name: "Bootcamp", to: "/bootcamp" },
  { name: "Projects", to: "/projects" },
  { name: "Events", to: "/events" },
  { name: "Hacklytics", to: HACKLYTICS_URL },
  { name: "Team", to: "/team" },
  { name: "History", to: "/history" },
  { name: "Status", to: "/status" },
];

export const PORTAL_PAGE = { name: "Portal", to: "/login" };

/** The portal pages that "Join" and "Apply" links point at. */
export const PORTAL_INVITES = ["/club/bootcamp", JOIN_HREF];
