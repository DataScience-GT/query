"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  MenuItem,
  rowButton,
  RowMenu,
} from "@/components/admin/hackathons/RowMenu";
import { READ_ONLY_TITLE } from "@/lib/use-portal-context";

import { btnPrimary, status as statusDot } from "@query/ui/classes";

import type { CheckInStatus, ClubEvent, EventAction } from "./club-events";
import { eventActions, STATUS_LABEL } from "./club-events";

/** What the buttons of an event do. The page owns the dialogs and mutations. */
export type EventHandlers = {
  readOnly: boolean;
  /** True while the QR for this event is being drawn. */
  qrBusy: (event: ClubEvent) => boolean;
  onQR: (event: ClubEvent) => void;
  onToggle: (event: ClubEvent, enabled: boolean) => void;
  onEdit: (event: ClubEvent) => void;
  onDelete: (event: ClubEvent) => void;
};

export const eventHref = (event: Pick<ClubEvent, "id">) =>
  `/admin?event=${event.id}`;

/** One word for the door: a dot and the label, never a filled pill. */
export function CheckInStatusLabel({ status }: { status: CheckInStatus }) {
  return (
    <span className={statusDot(status === "open" ? "success" : "neutral")}>
      {STATUS_LABEL[status]}
    </span>
  );
}

/**
 * The actions of one event: its next step as a button, the rest under "More".
 * `block` is for the featured card and the detail page, where the next step is
 * the page's one filled button; `row` is for a table row, where it is quiet.
 */
export function EventActionButtons({
  event,
  status,
  handlers,
  menuId,
  variant,
  attendanceHere = false,
}: {
  event: ClubEvent;
  status: CheckInStatus;
  handlers: EventHandlers;
  /** Unique on the page: the More button finds its menu by it. */
  menuId: string;
  variant: "row" | "block";
  attendanceHere?: boolean;
}) {
  const router = useRouter();
  const { primary, menu } = eventActions(status, { attendanceHere });
  const { readOnly } = handlers;
  const lockTitle = readOnly ? READ_ONLY_TITLE : undefined;
  const buttonClass =
    variant === "block"
      ? `${btnPrimary} min-h-11 whitespace-nowrap`
      : rowButton;

  const labelFor = (action: EventAction) => {
    switch (action) {
      case "qr":
        return handlers.qrBusy(event) ? "Generating…" : "Show QR code";
      case "open":
        return "Open check-in";
      case "close":
        return "Close check-in";
      case "attendance":
        return "Attendance";
      case "edit":
        return "Edit event";
      case "delete":
        return "Delete event";
    }
  };

  const run = (action: EventAction) => {
    switch (action) {
      case "qr":
        return handlers.onQR(event);
      case "open":
        return handlers.onToggle(event, true);
      case "close":
        return handlers.onToggle(event, false);
      case "attendance":
        return router.push(eventHref(event));
      case "edit":
        return handlers.onEdit(event);
      case "delete":
        return handlers.onDelete(event);
    }
  };

  // Showing a code or reading a list changes nothing, so a read-only tester
  // may; everything else saves.
  const locked = (action: EventAction) =>
    readOnly && action !== "qr" && action !== "attendance";

  return (
    <>
      {primary &&
        (primary === "attendance" ? (
          <Link href={eventHref(event)} className={buttonClass}>
            {labelFor(primary)}
          </Link>
        ) : (
          <button
            type="button"
            onClick={() => run(primary)}
            disabled={
              locked(primary) || (primary === "qr" && handlers.qrBusy(event))
            }
            title={locked(primary) ? lockTitle : undefined}
            className={buttonClass}
          >
            {labelFor(primary)}
          </button>
        ))}
      <RowMenu id={menuId} label={`More actions for ${event.title}`}>
        {menu.map((action) => (
          <MenuItem
            key={action}
            onSelect={() => run(action)}
            disabled={locked(action)}
            title={locked(action) ? lockTitle : undefined}
            danger={action === "delete"}
          >
            {labelFor(action)}
          </MenuItem>
        ))}
      </RowMenu>
    </>
  );
}
