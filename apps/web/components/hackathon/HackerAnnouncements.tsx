"use client";

import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { useState } from "react";
import { Panel, panelAction } from "@/components/portal/page/Panel";
import { eventDayPoll } from "@/lib/event-days";
import { venueFormat } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";

import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { body as bodyText, meta, textLink } from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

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
              className="inline-flex min-h-11 items-center text-sm font-semibold text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)]"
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

/** How many show before "View all". */
const LATEST_SHOWN = 3;

/**
 * The announcements organisers sent to this hacker, newest first, as a panel:
 * the latest three, the rest behind "View all". Reads the audience each one
 * was frozen to when it was composed, so it shows only what was addressed to
 * them.
 */
export function HackerAnnouncements({ hackathonId }: { hackathonId: string }) {
  // The schedule says which days are event days; the overview reads it anyway.
  const schedule = useQuery(HackathonCheckInService.method.getEvents, {
    hackathonId,
  });
  const { data: announcements, isLoading } = useQuery(
    HackathonContentService.method.listForMe,
    { hackathonId },
    { refetchInterval: () => eventDayPoll(schedule.data?.items) },
  );
  const [all, setAll] = useState(false);

  const items = announcements?.items ?? [];
  const shown = all ? items : items.slice(0, LATEST_SHOWN);

  return (
    <Panel
      id="overview-announcements"
      title="Announcements"
      action={
        items.length > LATEST_SHOWN ? (
          <button
            type="button"
            onClick={() => setAll((prev) => !prev)}
            aria-expanded={all}
            className={panelAction}
          >
            {all ? "Show fewer" : "View all"}
          </button>
        ) : undefined
      }
    >
      {isLoading ? (
        <Skeleton className="h-10 w-full" />
      ) : items.length === 0 ? (
        <p className={bodyText}>No announcements yet.</p>
      ) : (
        <div className="-my-4 divide-y divide-[var(--border-subtle)]">
          {shown.map((announcement) => (
            <Announcement key={announcement.id} announcement={announcement} />
          ))}
        </div>
      )}
    </Panel>
  );
}
