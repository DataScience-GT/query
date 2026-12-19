import type { FoodGroup } from "@/lib/discord-config";

import {
  BLOOM_FLOWERS,
  glowFilter,
  headRows,
  spriteUri,
  spriteWidth,
} from "./bloom-flowers";

/**
 * One food group's flower as a picture. Decorative: the group's name is always
 * written next to it. `headOnly` drops the stem for a small mark beside text.
 */
export function FlowerSprite({
  groupKey,
  scale,
  headOnly = false,
  glow = false,
  className = "",
}: {
  groupKey: FoodGroup["key"];
  scale: number;
  headOnly?: boolean;
  glow?: boolean;
  className?: string;
}) {
  const flower = BLOOM_FLOWERS[groupKey];
  const { map, colors, tint } = flower;
  const rows = headOnly ? headRows(flower) : map;
  const width = spriteWidth(rows);
  return (
    <img
      src={spriteUri(rows, colors)}
      alt=""
      aria-hidden="true"
      width={width * scale}
      height={rows.length * scale}
      className={`shrink-0 [image-rendering:pixelated] ${className}`}
      style={glow ? { filter: glowFilter(tint) } : undefined}
    />
  );
}

/**
 * "Your bloom": the accepted hacker's own flower as a small chip on the page's
 * status row. It is their group for meals and the same name as their role in
 * the Discord. Nothing without a group.
 */
export function FoodGroupBloom({
  group,
  className = "",
}: {
  group: Pick<FoodGroup, "key" | "name"> | null | undefined;
  className?: string;
}) {
  if (!group) return null;
  const { tint } = BLOOM_FLOWERS[group.key];
  return (
    <span
      data-testid="your-bloom"
      className={`inline-flex items-center gap-2 rounded-full border py-1 pr-3 pl-2 text-[13px] font-semibold text-[var(--text-primary)] ${className}`}
      style={{ borderColor: `${tint}99` }}
    >
      <FlowerSprite groupKey={group.key} scale={2} headOnly glow />
      Your bloom: {group.name}
    </span>
  );
}
