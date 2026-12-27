import React from "react";
import type { ComponentType } from "react";
import type { EventConfig } from "../config";
import Rich from "./Rich";

/**
 * What the event is, right under the hero. `Art` draws the picture beside the
 * words; its box is marked `data-bloom-watch` so a site script can start the
 * art the first time it is in view, and sets `--bed` so art can double its
 * scale from md.
 */
export default function AboutSection({
  event,
  Art,
}: {
  event: EventConfig;
  Art?: ComponentType;
}) {
  const [lead, ...rest] = event.about.body;

  return (
    <section id="about" className="section-anchor relative">
      <div className="wrap py-12 md:py-24">
        <div className="grid grid-cols-1 lg:grid-cols-[1fr_26rem] gap-x-16 gap-y-10 lg:items-end">
          <div>
            <h2 className="section-title text-balance">{event.about.heading}</h2>
            <p className="font-sans text-[17px] md:text-[19px] text-ink leading-[1.55] max-w-[60ch] mt-6 md:mt-8">
              <Rich value={lead} />
            </p>
            {rest.map((paragraph, i) => (
              <p
                key={i}
                className="font-sans text-[17px] md:text-[19px] text-ink-2 leading-[1.55] max-w-[60ch] mt-4"
              >
                <Rich value={paragraph} />
              </p>
            ))}
          </div>

          {Art && (
            <div
              aria-hidden="true"
              data-bloom="off"
              data-bloom-watch=""
              className="flex items-end justify-center lg:justify-end gap-6 border-b border-sage [--bed:1] md:[--bed:2] [--step:400ms]"
            >
              <Art />
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
