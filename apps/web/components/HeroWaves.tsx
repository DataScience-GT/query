"use client";

import type { Ref } from "react";
import { useEffect, useRef } from "react";
import { VERIFIED_MEMBERS_LABEL } from "@query/core";

/** The waves at one hero size, in the pixels of its drawing. */
interface Shape {
  width: number;
  height: number;
  /** Where the photo behind the waves starts. */
  photo: number;
  lines: number;
  base: number;
  rise: number;
  swell: number;
  ripple: number;
  /** Depth of the teal band on the left, and how much it grows rightwards. */
  gap: number;
  drop: number;
  spread: number;
  flare: number;
  /** The x range the member count sits over. */
  count: [number, number];
}

const WIDE: Shape = {
  width: 1280,
  height: 1130,
  photo: 830,
  lines: 22,
  base: 858,
  rise: 190,
  swell: 34,
  ripple: 16,
  gap: 24,
  drop: 176,
  spread: 22,
  flare: 46,
  count: [1040, 1232],
};

const NARROW: Shape = {
  width: 390,
  height: 900,
  photo: 710,
  lines: 12,
  base: 690,
  rise: 64,
  swell: 14,
  ripple: 0,
  gap: 32,
  drop: 112,
  spread: 15,
  flare: 20,
  count: [300, 370],
};

/** The frame the server draws. */
const STILL = 0.6;

const crest = (s: Shape, x: number, t: number) => {
  const k = x / s.width;
  return (
    s.base -
    s.rise * k ** 1.5 +
    s.swell * Math.sin(6.2 * k + t) +
    s.ripple * Math.sin(11 * k + 1.4 * t)
  );
};

const points = (s: Shape, y: (x: number, k: number) => number) =>
  Array.from({ length: 65 }, (_, i) => {
    const x = (s.width * i) / 64;
    return `${x.toFixed(1)} ${y(x, i / 64).toFixed(1)}`;
  });

/** Path data for one frame: the cover over the photo, the lines, the teal band. */
function wavePaths(s: Shape, t: number) {
  const shore = (x: number, k: number) =>
    crest(s, x, t + 0.5) + s.gap + s.drop * k ** 1.3;
  const back = (lift: number) =>
    points(s, (x, k) => shore(x, k) - lift)
      .reverse()
      .join("L");
  const lines = Array.from({ length: s.lines }, (_, i) => {
    const u = s.lines - i;
    return `M${points(
      s,
      (x, k) =>
        crest(s, x, t - u * 0.055) -
        u * (3 + s.spread * k ** 2.2) -
        k ** 3 * s.flare * Math.sin(15 * k + 1.2 * t + 0.24 * u),
    ).join("L")}`;
  });

  return [
    // One pixel under the teal, so no seam shows where the two meet.
    `M0 ${s.photo}H${s.width}L${back(1)}Z`,
    ...lines,
    `M${points(s, (x) => crest(s, x, t)).join("L")}L${back(0)}Z`,
  ];
}

/** The count rides just under the lowest point of the crest above it. */
function countTop(s: Shape, t: number) {
  const [from, to] = s.count;
  let low = 0;
  for (let x = from; x <= to; x += 8) low = Math.max(low, crest(s, x, t));
  return Math.round(low + 16);
}

function Scene({
  shape,
  className,
  ref,
}: {
  shape: Shape;
  className: string;
  ref?: Ref<HTMLDivElement>;
}) {
  const paths = wavePaths(shape, STILL);
  const last = paths.length - 1;

  return (
    <div
      ref={ref}
      className={`pointer-events-none absolute inset-x-0 bottom-0 ${className}`}
    >
      <svg
        aria-hidden="true"
        viewBox={`0 0 ${shape.width} ${shape.height}`}
        preserveAspectRatio="none"
        className="absolute inset-0 h-full w-full"
      >
        {paths.map((d, i) =>
          i === 0 || i === last ? (
            <path key={i} d={d} fill={i === 0 ? "#050505" : "#00A8A8"} />
          ) : (
            <path
              key={i}
              d={d}
              fill="none"
              stroke="#00A8A8"
              strokeWidth={1 + (i - 1) * 0.05}
              opacity={0.1 + (0.75 * (i - 1)) / shape.lines}
              vectorEffect="non-scaling-stroke"
            />
          ),
        )}
      </svg>
      <p
        className="absolute right-5 text-right text-[#050505] nav:right-12"
        style={{ top: countTop(shape, STILL) }}
      >
        <span className="block text-[52px] leading-[0.9] font-black tracking-[-0.06em] nav:text-[80px]">
          {VERIFIED_MEMBERS_LABEL}
        </span>
        <span className="block text-sm font-semibold nav:text-lg">
          verified members
        </span>
      </p>
    </div>
  );
}

/**
 * The home hero's waves and member count, drawn over the photo. The server
 * draws a complete still frame; from 1000px wide they then move.
 */
export default function HeroWaves() {
  const wide = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const svg = wide.current?.querySelector("svg");
    const count = wide.current?.querySelector("p");
    if (!svg || !count) return;
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;

    const paths = svg.querySelectorAll("path");
    const rest = countTop(WIDE, STILL);
    let frame = 0;
    let began = 0;
    let onScreen = false;

    const draw = (now: number) => {
      began ||= now;
      // The swing is limited so the member count never touches the photo.
      const t = STILL + 0.45 * Math.sin((now - began) / 3800);
      wavePaths(WIDE, t).forEach((d, i) => paths[i]?.setAttribute("d", d));
      count.style.transform = `translateY(${countTop(WIDE, t) - rest}px)`;
      frame = requestAnimationFrame(draw);
    };
    const run = () => {
      cancelAnimationFrame(frame);
      if (onScreen && !document.hidden) frame = requestAnimationFrame(draw);
    };

    // Also never fires for the hidden wide drawing on a phone.
    const observer = new IntersectionObserver(([entry]) => {
      onScreen = entry?.isIntersecting ?? false;
      run();
    });
    observer.observe(svg);
    document.addEventListener("visibilitychange", run);
    return () => {
      cancelAnimationFrame(frame);
      observer.disconnect();
      document.removeEventListener("visibilitychange", run);
    };
  }, []);

  return (
    <>
      <Scene shape={NARROW} className="h-[900px] nav:hidden" />
      <Scene
        ref={wide}
        shape={WIDE}
        className="hidden h-[1130px] nav:block"
      />
    </>
  );
}
