import type { CSSProperties } from "react";
import { spriteUri } from "@/components/hackathon/bloom-flowers";

import { BLOOM_TINTS } from "@query/core";

// The event site's four bed flowers (apps/hacklytics-2027 pixel/sprites.ts).
// p petal outline, P petal, c highlight, Y centre, g stem, G leaf.
const SPRITES = {
  daisy: [
    "....ppp....",
    "...pPPPp...",
    "..pPcccPp..",
    "..pPcYcPp..",
    "..pPcccPp..",
    "...pPPPp...",
    "....ppp....",
    ".....g.....",
    ".....g.....",
    "..GG.g.....",
    ".G..Gg.....",
    ".....g.GG..",
    ".....gG..G.",
    ".....g.....",
    ".....g.....",
    "....ggg....",
  ],
  tulip: [
    "..p.p.p..",
    ".pPpPpPp.",
    ".pPPcPPp.",
    ".pPPcPPp.",
    "..pPcPp..",
    "...ppp...",
    "....g....",
    "....g....",
    "..GGg....",
    ".G..g....",
    "....gGG..",
    "....g..G.",
    "....g....",
    "....g....",
    "...ggg...",
  ],
  bloom: [
    "....ppp....",
    "..ppPPPpp..",
    ".pPPPPPPPp.",
    ".pPPcYcPPp.",
    "pPPcYYYcPPp",
    ".pPPcYcPPp.",
    ".pPPPPPPPp.",
    "..ppPPPpp..",
    "....ppp....",
    ".....g.....",
    "..GG.g.....",
    ".G..Gg.GG..",
    ".....gG..G.",
    ".....g.....",
    "....ggg....",
  ],
  bud: [
    "..ppp..",
    ".pPPPp.",
    ".pPcPp.",
    "..ppp..",
    "...g...",
    "..Gg...",
    "...gG..",
    "...g...",
    "..ggg..",
  ],
};

type Plant = [
  sprite: keyof typeof SPRITES,
  /** Screen pixels per sprite pixel from `md` up; a phone draws 3. */
  scale: number,
  tint: keyof typeof BLOOM_TINTS,
  flip?: true,
];

const FULL: Plant[] = [
  ["bud", 5, "rose", true],
  ["daisy", 4, "tulip"],
  ["tulip", 6, "orchid", true],
  ["bloom", 4, "sunflower", true],
  ["daisy", 6, "lotus"],
  ["tulip", 4, "cherry_blossom"],
  ["tulip", 6, "lily", true],
  ["daisy", 5, "rose"],
  ["bud", 6, "tulip"],
  ["daisy", 5, "orchid", true],
  ["tulip", 4, "sunflower"],
  ["bloom", 5, "lotus"],
  ["daisy", 4, "cherry_blossom", true],
  ["tulip", 5, "lily", true],
  ["tulip", 4, "rose"],
  ["daisy", 6, "tulip", true],
  ["bud", 4, "orchid", true],
  ["daisy", 6, "sunflower"],
  ["tulip", 4, "lotus"],
  ["bloom", 6, "cherry_blossom", true],
];

/** `hero` keeps the right of the bed clear for the globe. */
const HERO_LEFT: Plant[] = [
  ["tulip", 4, "cherry_blossom"],
  ["daisy", 6, "lily", true],
  ["bud", 5, "rose"],
  ["daisy", 6, "tulip"],
  ["tulip", 5, "orchid", true],
  ["bloom", 4, "sunflower"],
  ["daisy", 5, "lotus"],
  ["tulip", 4, "cherry_blossom", true],
  ["tulip", 5, "lily", true],
  ["daisy", 4, "rose"],
  ["bud", 6, "tulip", true],
  ["daisy", 4, "orchid", true],
];
const CARD: Plant[] = [
  ["daisy", 4, "tulip"],
  ["bud", 4, "rose"],
  ["daisy", 4, "lotus"],
  ["tulip", 4, "orchid", true],
  ["bloom", 4, "sunflower"],
];
const HERO_RIGHT: Plant[] = [
  ["bud", 4, "orchid"],
  ["daisy", 5, "sunflower"],
];

// The event site's shading (pixel/tints.ts): outline, highlight and centre all
// come from the petal colour.
function palette(tint: keyof typeof BLOOM_TINTS) {
  const petal = BLOOM_TINTS[tint];
  const mix = (to: number, amount: number) =>
    `#${[1, 3, 5]
      .map((i) => {
        const from = parseInt(petal.slice(i, i + 2), 16);
        return Math.round(from + (to - from) * amount)
          .toString(16)
          .padStart(2, "0");
      })
      .join("")}`;
  return {
    g: "#5f8f67",
    G: "#96bf98",
    P: petal,
    p: mix(0, 0.28),
    c: mix(255, 0.55),
    Y: tint === "sunflower" ? "#5a3a1a" : mix(255, 0.8),
  };
}

function Flower({
  plant: [sprite, scale, tint, flip],
  className,
}: {
  plant: Plant;
  /** Which widths show it. */
  className: string;
}) {
  const map = SPRITES[sprite];
  const columns = map[0]?.length ?? 0;
  return (
    <img
      src={spriteUri(map, palette(tint))}
      alt=""
      width={columns * scale}
      height={map.length * scale}
      className={`h-auto w-[var(--phone)] shrink-0 [image-rendering:pixelated] md:w-[var(--wide)] ${className}`}
      style={
        {
          "--phone": `${columns * 3}px`,
          "--wide": `${columns * scale}px`,
          transform: flip ? "scaleX(-1)" : undefined,
        } as CSSProperties
      }
    />
  );
}

/**
 * A row of pixel flowers standing on sage soil. Server-safe and decorative;
 * place it with `className` (usually across the bottom of a bloom block).
 * Narrower screens show fewer plants. `full` runs edge to edge; `hero` leaves
 * room for the globe on the right; `card` is five plants on a card's left.
 */
export function FlowerBed({
  variant = "full",
  className = "",
}: {
  variant?: "full" | "hero" | "card";
  className?: string;
}) {
  return (
    <div
      aria-hidden="true"
      className={`pointer-events-none overflow-hidden border-b-[16px] border-[#96bf98] ${className}`}
    >
      {variant === "card" ? (
        <div className="flex w-full max-w-[300px] items-end justify-between px-5">
          {CARD.map((plant, i) => (
            <Flower key={i} plant={plant} className="" />
          ))}
        </div>
      ) : variant === "full" ? (
        <div className="flex items-end justify-between px-4 md:px-8">
          {FULL.map((plant, i) => (
            <Flower
              key={i}
              plant={plant}
              className={
                i % 4 === 0
                  ? ""
                  : i % 2 === 0
                    ? "hidden md:block"
                    : "hidden lg:block"
              }
            />
          ))}
        </div>
      ) : (
        <div className="flex items-end justify-between px-7">
          <div className="flex w-[60%] items-end justify-between">
            {HERO_LEFT.map((plant, i) => (
              <Flower
                key={i}
                plant={plant}
                className={
                  i === 0
                    ? ""
                    : i % 2 === 0
                      ? "hidden md:block"
                      : "hidden lg:block"
                }
              />
            ))}
          </div>
          <div className="flex items-end gap-6">
            {HERO_RIGHT.map((plant, i) => (
              <Flower
                key={i}
                plant={plant}
                className={i === 0 ? "hidden md:block" : ""}
              />
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
