import React from "react";
import type { ComponentType } from "react";
import type { EventConfig, Sponsor } from "../config";
import Rich from "./Rich";

function SponsorMark({ sponsor: s }: { sponsor: Sponsor }) {
  // Logos are drawn for a light ground, so they sit on a --logo-tile card in either theme.
  const mark = s.logo ? (
    <img src={s.logo} alt={s.name} className="h-24 md:h-28 w-full max-w-[17rem] object-contain" />
  ) : (
    s.name
  );
  const card = s.logo
    ? "flex h-36 md:h-48 w-full items-center justify-center rounded-lg border border-line bg-logo-tile px-6"
    : "font-sans text-[17px] text-ink";
  if (!s.url) return <span className={card}>{mark}</span>;
  return (
    <a
      href={s.url}
      target="_blank"
      rel="noopener noreferrer"
      className={s.logo ? card : `${card} text-link`}
    >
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
            className="flex h-20 sm:h-36 items-end justify-around border-b border-sage mt-8 [--bed:1] sm:[--bed:2]"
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
                  ? "font-display -ml-[0.125em] mb-4 text-[16px] text-ink"
                  : "sr-only"
              }
            >
              {tier.name}
            </h3>
            <ul className="grid grid-cols-1 sm:grid-cols-[repeat(auto-fit,minmax(15rem,1fr))] gap-4 md:gap-6">
              {tier.sponsors.map((s) => (
                <li key={s.name}>
                  <SponsorMark sponsor={s} />
                </li>
              ))}
            </ul>
          </div>
        ))}

        <div className="mt-8 md:mt-10 font-sans text-[17px] md:text-[19px] leading-[1.55]">
          <p className="text-ink max-w-[55ch]">
            <Rich value={lead} />
          </p>
          {rest.map((paragraph, i) => (
            <p key={i} className="text-ink-2 max-w-[55ch] mt-2">
              <Rich value={paragraph} />
            </p>
          ))}
        </div>
      </div>
    </section>
  );
}
