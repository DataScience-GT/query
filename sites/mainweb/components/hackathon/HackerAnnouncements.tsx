"use client";

import { venueFormat } from "@/lib/venue-time";
import { useState } from "react";
import {
  body as bodyText,
  itemTitle,
  meta,
  textLink,
} from "@query/ui/classes";
import { useQuery } from "@connectrpc/connect-query";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import type { Timestamp } from "@bufbuild/protobuf/wkt";

// Longer than this, or past three lines, and the body starts collapsed behind
// "Show more". Shorter ones have nothing to reveal.
const COLLAPSE_AFTER_CHARS = 200;
const COLLAPSE_AFTER_LINES = 3;


// The link is typed in by an organiser and rendered in a hacker's browser, so
// only a real web address becomes an href. `javascript:` passes URL parsing.
const safeHref = (value: string) => {
  try {
    const url = new URL(value);
    return url.protocol === "https:" || url.protocol === "http:"
      ? url.toString()
      : null;
  } catch {
    return null;
  }
};

function Announcement({
  announcement,
}: {
  announcement: {
    id: string;
    heading: string;
    body: string;
    cta?: { label: string; url: string };
    sentAt?: Timestamp;
  };
}) {
  const [open, setOpen] = useState(false);

  const collapsible =
    announcement.body.length > COLLAPSE_AFTER_CHARS ||
    announcement.body.split("\n").length > COLLAPSE_AFTER_LINES;
  const href = announcement.cta ? safeHref(announcement.cta.url) : null;

  return (
    <article className="py-4">
      <p className={meta}>
        {announcement.sentAt &&
          venueFormat(announcement.sentAt, { month: "short", day: "numeric" })}
      </p>
      <h3 className="mt-1 text-[17px] font-semibold text-[var(--text-primary)]">
        {announcement.heading}
      </h3>
      <p
        className={`mt-2 whitespace-pre-line ${bodyText} ${
          collapsible && !open ? "line-clamp-3" : ""
        }`}
      >
        {announcement.body}
      </p>
      {(collapsible || (announcement.cta && href)) && (
        <div className="mt-3 flex flex-wrap items-center gap-x-5 gap-y-2">
          {collapsible && (
            <button
              type="button"
              onClick={() => setOpen((prev) => !prev)}
              aria-expanded={open}
              className="inline-flex items-center text-sm font-semibold text-[var(--text-muted)] hover:text-[var(--text-primary)] transition-colors"
            >
              {open ? "Show less" : "Show more"}
            </button>
          )}
          {announcement.cta && href && (
            <a
              href={href}
              target="_blank"
              rel="noopener noreferrer"
              className={textLink}
            >
              {announcement.cta.label}
            </a>
          )}
        </div>
      )}
    </article>
  );
}

/**
 * The latest announcements organisers sent to this hacker, newest first. Reads
 * the audience each one was frozen to when it was composed, so it shows only
 * what was addressed to them. Renders nothing while loading, on error, and
 * when there is nothing to show, so it can sit on a page without a placeholder.
 */
export function HackerAnnouncements({ hackathonId }: { hackathonId: string }) {
  const { data: announcements } = useQuery(
    HackathonContentService.method.listForMe,
    {
      hackathonId,
    },
  );

  if (!announcements || announcements.items.length === 0) return null;

  return (
    <section
      aria-labelledby="hacker-announcements-title"
      className="mt-8 max-w-xl"
    >
      <h2 id="hacker-announcements-title" className={itemTitle}>
        Announcements
      </h2>
      <div className="mt-2 divide-y divide-[var(--border-subtle)]">
        {announcements.items.map((announcement) => (
          <Announcement key={announcement.id} announcement={announcement} />
        ))}
      </div>
    </section>
  );
}
