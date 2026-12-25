/**
 * Class strings for the member portal's look, so every page
 * draws buttons, fields and headings the same way. Colours come from the
 * tokens in portal.css; nothing here hardcodes a hue.
 *
 * - Headlines are bold Geist with tight tracking, as on the public site.
 * - One accent: the next action, and "you are here". Not decoration.
 * - Group with space and hairline rules first. A bordered box is for an object
 *   you could hold (a pass, a listing), never for a section.
 */

/** Page headline. One per page, sentence case. */
export const pageTitle =
  "font-[family-name:var(--font-display)] text-[40px] md:text-[56px] font-bold leading-[1.02] tracking-tighter text-[var(--text-primary)] text-balance";

/** Admin page headline: pageTitle's tone at a size that leaves room for tables. */
export const adminTitle =
  "font-[family-name:var(--font-display)] text-[32px] md:text-[40px] font-bold leading-[1.05] tracking-tighter text-[var(--text-primary)] text-balance";

/** The dek under a page headline. */
export const pageDek =
  "mt-3 max-w-2xl text-[17px] leading-relaxed text-[var(--text-muted)]";

/** Small line above a headline: a date, a place, a status. At most one per page. */
export const kicker = "text-[13px] font-semibold text-accent";

/** Section heading inside a page. */
export const sectionTitle =
  "font-[family-name:var(--font-display)] text-[28px] font-bold leading-tight tracking-tighter text-[var(--text-primary)]";

/** Smaller heading for an item in a list or a column. */
export const itemTitle =
  "font-[family-name:var(--font-display)] text-[22px] font-bold leading-snug tracking-tight text-[var(--text-primary)]";

/** Quiet label above a group or column. Sentence case, not caps. */
export const label = "text-[13px] font-medium text-[var(--text-subtle)]";

export const body = "text-[15px] leading-relaxed text-[var(--text-muted)]";
export const meta = "text-[13px] text-[var(--text-subtle)]";

/** A horizontal hairline that starts a section. */
export const sectionRule = "border-t border-[var(--border-subtle)] pt-6";

/** Two-pixel ink rule, used once per page under the masthead line. */
export const mastRule = "border-b-2 border-[var(--text-primary)] pb-2.5";

const btnBase =
  "portal-btn inline-flex max-md:min-h-11 items-center justify-center gap-2 rounded-[var(--radius-sm)] text-sm font-semibold transition-colors disabled:opacity-50 disabled:cursor-not-allowed focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

const pillBase =
  "inline-flex min-h-12 items-center justify-center gap-2.5 whitespace-nowrap rounded-full px-[22px] text-base font-semibold transition-colors disabled:opacity-50 disabled:cursor-not-allowed focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

/** The member pages' round buttons. `pillPrimary` is the one thing to do next. */
export const pillPrimary = `${pillBase} portal-pill bg-accent text-[var(--text-on-accent)] hover:bg-[var(--accent-hover)]`;
export const pillQuiet = `${pillBase} bg-[var(--bg-button)] text-[var(--text-primary)] hover:bg-[var(--bg-button-hover)]`;

/** The one thing to do next. At most one per view. */
export const btnPrimary = `${btnBase} px-5 py-2.5 bg-accent text-[var(--text-on-accent)] hover:bg-[var(--accent-hover)]`;

/** Ink button: a strong action that is not the accent's job. */
export const btnInk = `${btnBase} px-5 py-2.5 bg-[var(--text-primary)] text-[var(--bg-primary)] hover:opacity-90`;

/** Secondary action. */
export const btnSecondary = `${btnBase} portal-btn-quiet px-4 py-2.5 border border-[var(--border-medium)] text-[var(--text-primary)] hover:border-[var(--border-hover)] hover:bg-[var(--bg-secondary)]`;

/** Inline text action, underlined in the accent like a newspaper link. */
export const textLink =
  "inline-flex items-center gap-1 text-sm font-semibold text-[var(--text-primary)] underline decoration-accent decoration-2 underline-offset-[5px] hover:decoration-[var(--text-primary)] transition-colors";

/** Destructive, used away from the primary action. */
export const btnDanger = `${btnBase} px-4 py-2.5 border border-[var(--danger)]/40 text-[var(--danger)] hover:bg-[var(--danger-glow)]`;

export const fieldLabel =
  "block text-[13px] font-medium text-[var(--text-secondary)] mb-1.5";

export const input =
  "w-full rounded-[var(--radius-sm)] border border-[var(--border-medium)] bg-[var(--bg-input)] px-3.5 py-2.5 text-[15px] text-[var(--text-primary)] placeholder:text-[var(--text-subtle)] focus:border-accent focus:outline-none focus:ring-2 focus:ring-[var(--accent-dim)] disabled:opacity-60 transition-colors";

export const fieldHint = "mt-1.5 text-[13px] text-[var(--text-subtle)]";

/** An object you could pick up: a pass, a listing. Not for sections. */
export const object =
  "portal-object rounded-[var(--radius-md)] border border-[var(--border-subtle)] bg-[var(--bg-card)]";

/** Underline tabs. The selected one gets ink and the accent rule. */
export const tabList =
  "flex gap-6 border-b border-[var(--border-subtle)] overflow-x-auto overflow-y-hidden [scrollbar-width:none]";
// shrink-0: on touch screens every button gets a 44px min-width, which
// replaces the flex default and let a strip of tabs squeeze into each other.
export const tab = (selected: boolean) =>
  `-mb-px shrink-0 whitespace-nowrap border-b-2 py-3 text-sm transition-colors ${
    selected
      ? "border-accent font-semibold text-[var(--text-primary)]"
      : "border-transparent text-[var(--text-muted)] hover:text-[var(--text-primary)]"
  }`;

/** Filter chips. */
export const chip = (selected: boolean) =>
  `rounded-full border px-3 py-1 text-[13px] transition-colors ${
    selected
      ? "border-[var(--text-primary)] bg-[var(--text-primary)] text-[var(--bg-primary)] font-semibold"
      : "border-[var(--border-medium)] text-[var(--text-muted)] hover:text-[var(--text-primary)] hover:border-[var(--border-hover)]"
  }`;

/** Status text with a dot. Tone picks the colour; never a filled pill. */
export type Tone = "accent" | "success" | "warning" | "danger" | "neutral";
const toneColor: Record<Tone, string> = {
  accent: "text-accent",
  success: "text-[var(--success)]",
  warning: "text-[var(--warning)]",
  danger: "text-[var(--danger)]",
  neutral: "text-[var(--text-subtle)]",
};
export const status = (tone: Tone) =>
  `inline-flex items-center gap-1.5 text-[13px] font-semibold ${toneColor[tone]} before:content-[''] before:h-1.5 before:w-1.5 before:rounded-full before:bg-current`;

/**
 * Tables, as the admin pages draw them: hairlines, no box, a quiet header row.
 * Wrap the table in `tableWrap` so a wide one scrolls instead of squeezing, and
 * give it a floor with `min-w-[640px]` next to `table` when it has many columns.
 *
 *   <div className={tableWrap}>
 *     <table className={table}>
 *       <thead className="border-b border-[var(--border-subtle)]">
 *         <tr><th scope="col" className={th}>Name</th></tr>
 *       </thead>
 *       <tbody>
 *         <tr className={tableRow}><td className={td}>Ada</td></tr>
 *       </tbody>
 *     </table>
 *   </div>
 */
export const tableWrap =
  "overflow-x-auto border-y border-[var(--border-subtle)]";
export const table = "w-full border-collapse text-left text-[15px]";
/** Column header cell. Add `text-right` or `text-center` to match the column. */
export const th = "px-4 py-3 text-[13px] font-medium text-[var(--text-subtle)]";
export const td = "px-4 py-3";
/** Body row: a hairline under it, none under the last, a quiet hover. */
export const tableRow =
  "border-b border-[var(--border-subtle)] last:border-b-0 transition-colors hover:bg-[var(--bg-secondary)]";

/** Page container for member pages. Its left edge is the top bar's. */
export const page =
  "mx-auto w-full max-w-7xl px-5 sm:px-8 md:px-12 pt-6 pb-10 md:pt-14 md:pb-20";

/** Admin page container. Every admin page shares one width so the left edge holds between pages. */
export const adminPage =
  "mx-auto w-full max-w-7xl px-5 sm:px-8 md:px-12 pt-6 pb-10 md:pt-10 md:pb-14";
