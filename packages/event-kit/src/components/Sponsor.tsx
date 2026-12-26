import type { ComponentType } from "react";
import React from "react";

import type { EventConfig, Sponsor } from "../config";
import Rich from "./Rich";

function SponsorMark({ sponsor: s }: { sponsor: Sponsor }) {
  const card =
    "flex h-36 md:h-48 w-full items-center justify-center rounded-lg border border-line px-6 " +
    // Logos are drawn for a light ground, so they sit on --logo-tile in either theme.
    (s.logo
      ? "bg-logo-tile"
      : "bg-raised text-center font-sans text-[22px] text-ink [overflow-wrap:anywhere]");
  const mark = s.logo ? (
    <img
      src={s.logo}
      alt={s.name}
      className="h-24 w-full max-w-[17rem] min-w-0 object-contain md:h-28"
    />
  ) : (
    s.name
  );
  if (!s.url) return <span className={card}>{mark}</span>;
  return (
    <a href={s.url} target="_blank" rel="noopener noreferrer" className={card}>
      {mark}
    </a>
  );
}

/** `Plot` is the picture above the logos, drawn inside a box that sets `--bed`, the art's scale. */
export default function SponsorsSection({
  event,
  Plot,
}: {
  event: EventConfig;
  Plot?: ComponentType;
}) {
  const [lead, ...rest] = event.sponsors.body;
  const { tiers } = event.sponsors;
  return (
    <section id="sponsors" className="section-anchor relative">
      <div className="wrap py-12 md:py-24">
        <h2 className="section-title">Sponsors</h2>
        {Plot && (
          <div
            aria-hidden="true"
            className="border-sage mt-8 flex h-20 items-end justify-around border-b [--bed:1] sm:h-36 sm:[--bed:2]"
          >
            <Plot />
          </div>
        )}

        {tiers.map((tier) => (
          <div key={tier.name} className="mt-6 md:mt-8">
            {/* One tier needs no heading on screen: the section's title is it. */}
            <h3
              className={
                tiers.length > 1
                  ? "font-display text-ink mb-4 -ml-[0.125em] text-[16px]"
                  : "sr-only"
              }
            >
              {tier.name}
            </h3>
            <ul className="grid grid-cols-1 gap-4 sm:grid-cols-[repeat(auto-fit,minmax(15rem,1fr))] md:gap-6">
              {tier.sponsors.map((s) => (
                <li key={s.name} className="min-w-0">
                  <SponsorMark sponsor={s} />
                </li>
              ))}
            </ul>
          </div>
        ))}

        <div className="mt-8 font-sans text-[17px] leading-[1.55] md:mt-10 md:text-[19px]">
          <p className="text-ink max-w-[55ch]">
            <Rich value={lead} />
          </p>
          {rest.map((paragraph, i) => (
            <p key={i} className="text-ink-2 mt-2 max-w-[55ch]">
              <Rich value={paragraph} />
            </p>
          ))}
        </div>
      </div>
    </section>
  );
}
