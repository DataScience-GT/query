import type { Metadata } from "next";
import PublicPage from "@/components/PublicPage";
import { Block } from "@/components/PublicPage/parts";
import {
  DayTable,
  HoursTable,
  LatencyChart,
  RequestsChart,
  RequestsLegend,
  UptimeLegend,
  UptimeStrip,
} from "@/components/status/charts";
import { BUCKET_MS, uptimePercent } from "@/lib/status";
import type { Level } from "@/lib/status";
import {
  externalState,
  foldProbe,
  probeDays,
  uptimeWindows,
} from "@/lib/uptime";
import { CircleCheck, CircleX, TriangleAlert } from "lucide-react";
import AutoRefresh from "./AutoRefresh";
import { loadStatus } from "./load";
import { loadUptime } from "./uptime";

const DESCRIPTION =
  "Live uptime and response times for the DS@GT website, read from real traffic and an outside check.";

export const metadata: Metadata = {
  title: "Status",
  description: DESCRIPTION,
  alternates: { canonical: "/status" },
  openGraph: { title: "Status | DS@GT", description: DESCRIPTION },
};

/**
 * Uptime and latency from real traffic.
 *
 * Read on the server from Go, on every request: a prerender at build has no
 * way to reach Go and would show Down until the first revalidation. Go caches
 * the summary, so this is cheap. A backend that cannot be reached renders a Down
 * headline and empty charts instead of failing the page.
 * Aggregates only; nothing here is about a person.
 */
export const dynamic = "force-dynamic";

const LEVELS: Record<
  Level,
  { label: string; color: string; Icon: typeof CircleCheck }
> = {
  operational: { label: "Operational", color: "#00a8a8", Icon: CircleCheck },
  degraded: { label: "Degraded", color: "#d1d5db", Icon: TriangleAlert },
  down: { label: "Down", color: "#f87171", Icon: CircleX },
};

const pct = (value: number | null) =>
  value === null ? "No data" : `${value.toFixed(value >= 99.995 ? 0 : 2)}%`;

const sinceLabel = (day: string) =>
  new Date(`${day}T00:00:00Z`).toLocaleDateString("en-US", {
    month: "short",
    day: "numeric",
    year: "numeric",
    timeZone: "UTC",
  });

/** Set smaller than the other pages' headings, to share a row with the figures. */
function Heading({ children }: { children: string }) {
  return (
    // At the phone size the other headings' -0.03em joins l and a.
    <span className="block text-[clamp(2.25rem,9vw,2.75rem)] max-sm:tracking-[-0.02em]">
      {children}
    </span>
  );
}

/** The big uptime percentages, one per window. */
function Figures({ items }: { items: [number | null, string][] }) {
  return (
    <div className="flex flex-wrap items-end gap-x-8 gap-y-4 md:gap-x-12">
      {items.map(([value, name]) => (
        <p key={name}>
          <span className="block text-[clamp(2.25rem,5vw,4rem)] leading-none font-black tracking-tighter text-white">
            {pct(value)}
          </span>
          <span className="mt-1 block text-[15px] text-neutral-400">
            {name}
          </span>
        </p>
      ))}
    </div>
  );
}

/** The dates under each end of an uptime strip. */
const stripAxis = (
  <div className="mt-2.5 flex justify-between text-sm text-neutral-400">
    <span>90 days ago</span>
    <span>Today</span>
  </div>
);

export default async function StatusPage() {
  const [data, uptime] = await Promise.all([loadStatus(), loadUptime()]);
  const outside = uptime ? externalState(uptime, data.generatedAt) : null;
  const { level, reason } = foldProbe(data.summary, outside);
  const { label, color, Icon } = LEVELS[level];
  const lastT = data.generatedAt - (data.generatedAt % BUCKET_MS);
  const uptime90 = uptimePercent(data.days);
  const uptime30 = uptimePercent(data.days.slice(-30));
  const firstDay = data.days.find((d) => d.minutesWithData > 0)?.day;
  const windows = uptime ? uptimeWindows(uptime, data.generatedAt) : null;

  return (
    <PublicPage
      title="System status"
      lede="Uptime and response times for this site, read from real traffic."
      action={
        <div aria-live="polite" className="space-y-3">
          <p className="flex items-center gap-3 text-[21px] font-semibold text-white">
            <Icon
              strokeWidth={2.25}
              className="size-5 shrink-0"
              style={{ color }}
              aria-hidden
            />
            {label}
          </p>
          {level !== "operational" && (
            <p className="text-neutral-300">{reason}</p>
          )}
        </div>
      }
    >
      <AutoRefresh />
      {/* The first section sits closer to the title than the shared spacing. */}
      <div className="nav:-mt-16">
        <Block
          id="uptime-heading"
          title={<Heading>Uptime, last 90 days</Heading>}
          aside={
            <Figures
              items={[
                [
                  uptime90,
                  firstDay
                    ? `90 days, since ${sinceLabel(firstDay)}`
                    : "90 days",
                ],
                [uptime30, "30 days"],
              ]}
            />
          }
        >
          <UptimeStrip days={data.days} />
          {stripAxis}
          <div className="mt-4">
            <UptimeLegend />
          </div>
          <DayTable days={data.days} />
        </Block>
      </div>

      {uptime && windows && (
        <Block
          id="outside-heading"
          title={<Heading>Outside check, last 90 days</Heading>}
          aside={
            <Figures
              items={[
                [windows.d90, "90 days"],
                [windows.d30, "30 days"],
                [windows.h24, "24 hours"],
              ]}
            />
          }
        >
          <UptimeStrip days={probeDays(uptime, data.generatedAt)} probe />
          {stripAxis}
        </Block>
      )}

      <Block
        id="latency-heading"
        title={<Heading>Response time, last 24 hours</Heading>}
      >
        <LatencyChart hours={data.hours} lastT={lastT} />
      </Block>

      <Block
        id="traffic-heading"
        title={<Heading>Requests and errors, last 24 hours</Heading>}
      >
        <RequestsChart hours={data.hours} lastT={lastT} />
        <div className="mt-3">
          <RequestsLegend />
        </div>
        <HoursTable hours={data.hours} lastT={lastT} />
      </Block>

      {!data.historyOk && (
        <Block>
          <p className="max-w-2xl border-t border-[#ADE1E5]/15 pt-6 text-sm leading-relaxed text-neutral-400">
            The history could not be read just now, so the charts are empty.
            This is a limit of the status page and says nothing about earlier
            uptime.
          </p>
        </Block>
      )}
    </PublicPage>
  );
}
