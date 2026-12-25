export type ClubProjectStatus = "active" | "revived" | "needs_lead" | "past";

export interface ClubProjectCard {
  id: string;
  slug: string;
  name: string;
  status: ClubProjectStatus;
  leadName: string | null;
  summary: string;
  tech: string[];
  repoUrl: string | null;
  joinUrl: string | null;
  capacityNote: string | null;
  term: string | null;
  initiativeId: string | null;
  sortOrder: number;
}

export const STATUS_LABELS: Record<ClubProjectStatus, string> = {
  active: "Active",
  revived: "Reviving",
  needs_lead: "Needs a lead",
  past: "Past",
};

const isCurrent = (project: { status: ClubProjectStatus }) =>
  project.status !== "past";

export const byDisplayOrder = (a: ClubProjectCard, b: ClubProjectCard) =>
  a.sortOrder - b.sortOrder || a.name.localeCompare(b.name);

export const groupClubProjects = (projects: ClubProjectCard[]) => ({
  current: projects.filter(isCurrent).sort(byDisplayOrder),
  past: projects.filter((p) => !isCurrent(p)).sort(byDisplayOrder),
});

// Applying and proposing to lead happen in the portal.
export const JOIN_HREF = "/initiatives";

// Google Forms are never a way in: those projects go to the portal too.
const GOOGLE_FORM_HOSTS = new Set([
  "forms.gle",
  "docs.google.com",
  "forms.google.com",
  "goo.gl",
]);

/**
 * The URL parsed, if it is https, or null. Link to its `href`, so the link is
 * exactly the URL checked here.
 */
export const httpsUrl = (url: string | null | undefined) => {
  if (!url || !URL.canParse(url)) return null;
  const parsed = new URL(url);
  return parsed.protocol === "https:" ? parsed : null;
};

/** A project's own sign-up page, such as ARC's, or null. */
const ownSignUp = (url: string | null) => {
  const parsed = httpsUrl(url);
  if (!parsed) return null;
  const host = parsed.hostname.replace(/\.$/, "");
  return GOOGLE_FORM_HOSTS.has(host) ? null : parsed.href;
};

// A project with an initiative is applied to in the portal, and leading one
// is proposed there. One that recruits on its own site (ARC) links there;
// everything else goes to the portal.
export const joinHref = (project: ClubProjectCard) =>
  project.initiativeId || project.status === "needs_lead"
    ? JOIN_HREF
    : (ownSignUp(project.joinUrl) ?? JOIN_HREF);

export const joinLabel = (project: ClubProjectCard) => {
  if (project.status === "needs_lead") return "Lead this project";
  return "Apply to join";
};
