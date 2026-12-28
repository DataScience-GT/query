import { useEffect, useState } from "react";
import type { RefObject } from "react";
import { useTheme } from "next-themes";

/** Canvas cannot read a CSS variable, so the tokens are resolved here. */
interface ChartTokens {
  accent: string;
  muted: string;
  ink: string;
  subtle: string;
  grid: string;
  card: string;
  font: string;
}

function readTokens(element: HTMLElement): ChartTokens {
  const root = getComputedStyle(document.documentElement);
  const read = (name: string) => root.getPropertyValue(name).trim();
  return {
    accent: read("--accent"),
    muted: read("--text-muted"),
    ink: read("--text-primary"),
    subtle: read("--text-subtle"),
    grid: read("--border-subtle"),
    card: read("--bg-card"),
    font: getComputedStyle(element).fontFamily,
  };
}

/** The theme's tokens as literal values, with the font of `ref`'s element. */
export function useChartTokens(ref: RefObject<HTMLElement | null>) {
  const { resolvedTheme } = useTheme();
  const [tokens, setTokens] = useState<ChartTokens | null>(null);

  // next-themes swaps the class on <html> in its own effect, which runs after
  // this one, so the tokens are read a frame later when the new theme is live.
  useEffect(() => {
    const frame = requestAnimationFrame(() => {
      if (ref.current) setTokens(readTokens(ref.current));
    });
    return () => cancelAnimationFrame(frame);
  }, [ref, resolvedTheme]);

  return tokens;
}

/** The tooltip and scales every portal chart shares. */
export function chartOptions(tokens: ChartTokens, maxTicks: number) {
  const font = { family: tokens.font, size: 12 };
  return {
    responsive: true,
    maintainAspectRatio: false,
    plugins: {
      // A legend is HTML above its chart, never drawn on the canvas.
      legend: { display: false },
      tooltip: {
        backgroundColor: tokens.card,
        borderColor: tokens.grid,
        borderWidth: 1,
        cornerRadius: 4,
        titleColor: tokens.ink,
        bodyColor: tokens.muted,
        titleFont: { ...font, weight: 600 },
        bodyFont: font,
        padding: 10,
      },
    },
    scales: {
      x: {
        grid: { display: false },
        border: { color: tokens.grid },
        // Flat labels that skip a tick rather than rotate into each other.
        ticks: {
          color: tokens.subtle,
          font,
          maxRotation: 0,
          autoSkip: true,
          maxTicksLimit: maxTicks,
        },
      },
      y: {
        beginAtZero: true,
        grid: { color: tokens.grid },
        border: { display: false },
        ticks: { color: tokens.subtle, font, precision: 0 },
      },
    },
  };
}
