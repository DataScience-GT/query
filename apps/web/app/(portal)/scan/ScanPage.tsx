"use client";

import type { KeyboardEvent } from "react";
import { useState } from "react";
import dynamic from "next/dynamic";
import { DiscordCard } from "@/components/hackathon/DiscordCard";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { ScanAccess } from "@/components/portal/ScanAccess";
import { usePortalContext } from "@/lib/use-portal-context";
import { useQuery } from "@connectrpc/connect-query";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { fieldLabel, input, meta, page, tab, tabList } from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

// Only scanners use the desk, so the page ships without it. The chunk starts
// loading as soon as this file runs in the browser, alongside the hackathon
// list the desk waits on: a visitor who is not a scanner costs one small
// download and is turned away by ScanAccess.
const loadScannerTab = () =>
  import("@/components/admin/hackathons/ScannerTab").then((m) => m.ScannerTab);
if (typeof window !== "undefined") void loadScannerTab();

const ScannerTab = dynamic(loadScannerTab, {
  loading: () => <p className={meta}>Loading scanner…</p>,
});
// Judges and volunteers check in at their own desk, opened from the tabs below.
const StaffCheckInTab = dynamic(
  () =>
    import("@/components/admin/hackathons/StaffCheckInTab").then(
      (m) => m.StaffCheckInTab,
    ),
  { loading: () => <p className={meta}>Loading scanner…</p> },
);

type Desk = "hackers" | "staff";

// One desk for hackers into an event, one for judges and volunteers into the
// hackathon. The words are the ones the people at the door use.
const DESKS: readonly { id: Desk; label: string }[] = [
  { id: "hackers", label: "Hackers" },
  { id: "staff", label: "Judges and volunteers" },
];

/**
 * Hackathon check-in: hackers into an event, and judges and volunteers into the
 * hackathon.
 *
 * Club meetings are a different system with a different door scanner. Volunteers
 * are not admins, so this stays outside /admin.
 */
export default function ScanPage() {
  const { data: portalContext } = usePortalContext();
  const isScanner = !!portalContext?.isScanner;
  // null until the volunteer picks one, so a single live edition can stand in.
  const [pickedId, setPickedId] = useState<string | null>(null);
  const [desk, setDesk] = useState<Desk>("hackers");

  const { data, isLoading } = useQuery(
    HackathonService.method.list,
    {},
    { enabled: isScanner },
  );
  const hackathons = data?.items;

  // The desk is for the edition running now. With exactly one, there is
  // nothing to choose.
  const live = hackathons?.filter((h) => h.status === "in_progress") ?? [];
  const onlyLive = live.length === 1 ? live[0] : undefined;
  const hackathonId = pickedId ?? onlyLive?.id ?? "";
  const edition = hackathons?.find((h) => h.id === hackathonId);
  // A lone live edition is already chosen; the list only matters when there is
  // a choice to make. Admins reach other editions from the Scanner tab.
  const showPicker = !isLoading && (!onlyLive || pickedId !== null);

  // Arrow keys move between the two desks, as a tablist should.
  const onTabKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const at = DESKS.findIndex((d) => d.id === desk);
    const next =
      e.key === "ArrowRight"
        ? (at + 1) % DESKS.length
        : e.key === "ArrowLeft"
          ? (at - 1 + DESKS.length) % DESKS.length
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? DESKS.length - 1
              : -1;
    if (next < 0) return;
    e.preventDefault();
    setDesk(DESKS[next].id);
    document.getElementById(`scan-tab-${DESKS[next].id}`)?.focus();
  };

  return (
    <ScanAccess>
      <main className={page}>
        <PageHeader
          kicker={edition?.name}
          title="Check-in desk"
          dek="Hackathon check-in for hackers, judges and volunteers. Pick the hackathon, then scan passes or look people up by name."
        />

        <div className="max-w-md">
          {/* The card shows itself only to volunteers. It can render an empty
              box, so the wrapper opens only when the box has something in it. */}
          <div className="mb-6 hidden has-[>div>*]:block">
            <DiscordCard />
          </div>

          {showPicker && (
            <div>
              <label htmlFor="scan-hackathon" className={fieldLabel}>
                Hackathon
              </label>
              <select
                id="scan-hackathon"
                value={hackathonId}
                onChange={(e) => setPickedId(e.target.value)}
                className={`min-h-11 ${input}`}
              >
                <option value="">Select a hackathon…</option>
                {hackathons?.map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.name}
                  </option>
                ))}
              </select>
            </div>
          )}

          {hackathonId && (
            <div
              role="tablist"
              aria-label="Check-in desk"
              onKeyDown={onTabKeyDown}
              className={`mt-6 ${tabList}`}
            >
              {DESKS.map(({ id, label }) => (
                <button
                  key={id}
                  type="button"
                  role="tab"
                  id={`scan-tab-${id}`}
                  aria-selected={desk === id}
                  aria-controls="scan-panel"
                  tabIndex={desk === id ? 0 : -1}
                  onClick={() => setDesk(id)}
                  className={`min-h-11 ${tab(desk === id)}`}
                >
                  {label}
                </button>
              ))}
            </div>
          )}

          <div
            id="scan-panel"
            role={hackathonId ? "tabpanel" : undefined}
            aria-labelledby={hackathonId ? `scan-tab-${desk}` : undefined}
            className="mt-6"
          >
            {hackathonId ? (
              // An event picked for one edition means nothing in another.
              desk === "hackers" ? (
                <ScannerTab key={hackathonId} hackathonId={hackathonId} />
              ) : (
                <StaffCheckInTab key={hackathonId} hackathonId={hackathonId} />
              )
            ) : isLoading ? (
              <p className={meta}>Loading hackathons…</p>
            ) : (hackathons?.length ?? 0) === 0 ? (
              <EmptyState title="No hackathons yet">
                There is nothing to check people in to. Ask an organizer to
                create the hackathon, then come back here.
              </EmptyState>
            ) : (
              <EmptyState title="Choose a hackathon">
                Pick one in the list above to start checking people in.
              </EmptyState>
            )}
          </div>
        </div>
      </main>
    </ScanAccess>
  );
}
