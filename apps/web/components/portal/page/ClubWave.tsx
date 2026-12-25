/**
 * The club's wave: thin teal lines fanning out from one stroke. Server-safe and
 * decorative. It draws behind the page (`-z-10`), against the nearest
 * positioned ancestor, which is the top of the page unless a page adds one.
 *
 * - `club`, `bootcamp`, `projects`, `subteams`, `settings`: behind that page's
 *   title, on the right; a small corner fan on a phone.
 * - `home`: the full-width sweep behind Home's next event. On a phone it is an
 *   in-flow block that bleeds to the screen edges, so place it under the
 *   buttons; from `md` it takes no room, so leave about 180px below them.
 * - `card`: along the bottom of a card, from `md`. The card is the positioned
 *   ancestor and clips it.
 * - `more`: the corner fan alone, at any width.
 *
 * Hidden inside `.portal-bloom`: the two looks never mix.
 */

/** A crop of the title wave: how far down it sits and how wide it fans. */
const TITLE = {
  club: { offset: 0, spread: 1, corner: 84, cornerSpread: 0.94 },
  bootcamp: { offset: 6, spread: 0.68, corner: 78, cornerSpread: 0.57 },
  projects: { offset: 20, spread: 1.1, corner: 72, cornerSpread: 0.76 },
  subteams: { offset: -30, spread: 0.84, corner: 90, cornerSpread: 0.85 },
  settings: { offset: -20, spread: 0.4, corner: 70, cornerSpread: 0.4 },
};

export type ClubWaveCrop = keyof typeof TITLE | "home" | "more" | "card";

type Family = {
  width: number;
  height: number;
  /** The first line's y at each point of the curve. */
  base: number[];
  /** How far each point climbs from one line to the next. */
  step: number[];
  lines: number;
  /** Opacity of the last line; the first is 0.75. */
  fade: number;
  stroke: number;
  /** The curve's x positions, filled in with the y values. */
  curve: (y: string[]) => string;
};

const wide = (y: string[]) =>
  `M0 ${y[0]}C200 ${y[1]} 360 ${y[2]} 560 ${y[3]}S900 ${y[4]} 1280 ${y[5]}`;
const DESK_BASE = [355, 362, 348, 322, 284, 302];
const DESK_STEP = [1.6, 1.8, 2.07, 3, 7.67, 12.77];

const title = (offset: number, spread: number): Family => ({
  width: 1280,
  height: 352,
  base: DESK_BASE.map((y) => y + offset),
  step: DESK_STEP.map((s) => s * spread),
  lines: 16,
  fade: 0.19,
  stroke: 1.3,
  curve: wide,
});

const corner = (start: number, spread: number): Family => ({
  width: 240,
  height: 96,
  base: [start, start + 4, start, start - 14],
  step: [0, 0, 3.3 * spread, 7.33 * spread],
  lines: 10,
  fade: 0.26,
  stroke: 1.1,
  curve: (y) => `M0 ${y[0]}C70 ${y[1]} 130 ${y[2]} 240 ${y[3]}`,
});

const HOME_WIDE: Family = {
  width: 1280,
  height: 640,
  base: DESK_BASE.map((y) => y + 250),
  step: DESK_STEP.map((s) => s * 1.1),
  lines: 18,
  fade: 0.18,
  stroke: 1.4,
  curve: wide,
};

const HOME_PHONE: Family = {
  width: 390,
  height: 220,
  base: [196, 208, 190, 150],
  step: [3.08, 4.31, 7.08, 10.77],
  lines: 14,
  fade: 0.17,
  stroke: 1.2,
  curve: (y) => `M0 ${y[0]}C110 ${y[1]} 230 ${y[2]} 390 ${y[3]}`,
};

const CARD: Family = {
  width: 582,
  height: 144,
  base: [124, 100, 88, 114],
  step: [3.5, 6, 8.5, 12.5],
  lines: 10,
  fade: 0.2,
  stroke: 1.2,
  curve: (y) => `M0 ${y[0]}C150 ${y[1]} 350 ${y[2]} 582 ${y[3]}`,
};

function Wave({ family, className }: { family: Family; className: string }) {
  const { width, height, base, step, lines, fade, stroke, curve } = family;
  return (
    <svg
      viewBox={`0 0 ${width} ${height}`}
      preserveAspectRatio="none"
      fill="none"
      stroke="#00A8A8"
      strokeWidth={stroke}
      aria-hidden="true"
      className={`portal-wave pointer-events-none ${className}`}
    >
      {Array.from({ length: lines }, (_, i) => (
        <path
          key={i}
          d={curve(base.map((y, p) => (y - (step[p] ?? 0) * i).toFixed(1)))}
          opacity={(0.75 - ((0.75 - fade) * i) / (lines - 1)).toFixed(2)}
          vectorEffect="non-scaling-stroke"
        />
      ))}
    </svg>
  );
}

const cornerAt = "absolute top-0 right-0 -z-10 h-24 w-60";
const cornerFade =
  "[mask-image:linear-gradient(to_right,transparent_10%,#000_75%)]";

export function ClubWave({ crop = "club" }: { crop?: ClubWaveCrop }) {
  if (crop === "card") {
    return (
      <Wave
        family={CARD}
        className="absolute inset-x-0 bottom-0 hidden h-36 w-full md:block"
      />
    );
  }
  if (crop === "more") {
    return (
      <Wave family={corner(88, 1)} className={`${cornerAt} ${cornerFade}`} />
    );
  }
  if (crop === "home") {
    return (
      <>
        <Wave
          family={HOME_WIDE}
          className="absolute inset-x-0 top-0 -z-10 hidden h-[640px] w-full md:block"
        />
        <Wave
          family={HOME_PHONE}
          className="-mx-5 block h-[220px] w-[calc(100%+2.5rem)] sm:-mx-8 sm:w-[calc(100%+4rem)] md:hidden"
        />
      </>
    );
  }
  const { offset, spread, corner: start, cornerSpread } = TITLE[crop];
  return (
    <>
      <Wave
        family={title(offset, spread)}
        className="absolute inset-x-0 top-0 -z-10 hidden h-[352px] w-full [mask-image:linear-gradient(to_right,transparent_45%,#000_80%)] md:block"
      />
      <Wave
        family={corner(start, cornerSpread)}
        className={`${cornerAt} ${cornerFade} md:hidden`}
      />
    </>
  );
}
