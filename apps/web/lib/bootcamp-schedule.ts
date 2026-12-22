/**
 * The bootcamp syllabus shown on the public marketing page. The portal lists
 * real scheduled workshops from the database instead, so nothing here reaches
 * a signed-in member.
 */

type BootcampWeek = {
  week: number;
  title: string;
  /** Optional: a week may be published as a title alone. */
  desc?: string;
  /** The notebook for this week, if it has its own link. */
  deepnoteUrl?: string;
};

/** The Deepnote workspace every session works out of. */
export const BOOTCAMP_WORKSPACE_URL: string | null = null;

export const BOOTCAMP_CURRICULUM: BootcampWeek[] = [
  { week: 1, title: "Core libraries and data wrangling" },
  { week: 2, title: "Linear regression" },
  { week: 3, title: "Logistic regression" },
  { week: 4, title: "Decision trees and ensemble methods" },
  { week: 5, title: "Clustering" },
  { week: 6, title: "Deep learning" },
  { week: 7, title: "Creative projects" },
  { week: 8, title: "Creative projects" },
  { week: 9, title: "Creative projects" },
];
