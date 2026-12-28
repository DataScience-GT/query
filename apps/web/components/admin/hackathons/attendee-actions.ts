import type { ParticipantStatus } from "@/lib/db-constants";

/**
 * What an organizer can do to one application, by where it stands. Each row
 * gets one next step as a button and the rest in a "More" menu, so the buttons
 * stop changing place from row to row.
 *
 * The words are the badge's: Under review, Accepted, Not accepted, Checked in
 * (plus Waitlisted). A verb names what the click leads to.
 */
export type RowActionId =
  | "accept"
  | "email"
  | "accept-quiet"
  | "check-in"
  | "undo-check-in"
  | "reconsider"
  | "revoke"
  | "waitlist"
  | "decline";

export type RowAction = {
  id: RowActionId;
  label: string;
  /** What the click does, for the tooltip. */
  hint: string;
};

const ACTIONS: Record<RowActionId, RowAction> = {
  accept: {
    id: "accept",
    label: "Accept and email",
    hint: "Accept and send the acceptance email. It cannot be unsent.",
  },
  email: {
    id: "email",
    label: "Email acceptance",
    hint: "Send the acceptance email this person has not had yet.",
  },
  "accept-quiet": {
    id: "accept-quiet",
    label: "Accept without email",
    hint: "Sets the status only. No email is sent.",
  },
  "check-in": {
    id: "check-in",
    label: "Check in",
    hint: "Check in by hand, without a scan.",
  },
  "undo-check-in": {
    id: "undo-check-in",
    label: "Undo check-in",
    hint: "Back to Accepted.",
  },
  reconsider: {
    id: "reconsider",
    label: "Reconsider",
    hint: "Back to Under review.",
  },
  revoke: {
    id: "revoke",
    label: "Revoke acceptance",
    hint: "Back to Under review. An email already sent stays sent.",
  },
  waitlist: {
    id: "waitlist",
    label: "Mark as waitlisted",
    hint: "Sets the status only. No email is sent.",
  },
  decline: {
    id: "decline",
    label: "Mark as not accepted",
    hint: "Also removes them from their team. No email is sent.",
  },
};

/** The status a status-only action moves the application to. */
export const ACTION_STATUS: Partial<Record<RowActionId, ParticipantStatus>> = {
  "accept-quiet": "approved",
  "check-in": "checked_in",
  "undo-check-in": "approved",
  reconsider: "pending",
  revoke: "pending",
  waitlist: "waitlisted",
  decline: "rejected",
};

const pick = (...ids: RowActionId[]) => ids.map((id) => ACTIONS[id]);

/**
 * The button and the menu for one application. `emailed` is whether its
 * acceptance email has gone out: an accepted application that has not been
 * mailed still has that to do, and once it has, the door is next. The door
 * only opens while the edition is live (`checkInOpen`); before that, checking
 * somebody in by hand stays in the menu instead of being a one-click button.
 */
export function rowActions(
  status: string,
  emailed: boolean,
  checkInOpen: boolean,
): { primary: RowAction | null; more: RowAction[] } {
  switch (status) {
    case "pending":
      return {
        primary: ACTIONS.accept,
        more: pick("accept-quiet", "waitlist", "decline"),
      };
    case "waitlisted":
      return { primary: ACTIONS.accept, more: pick("accept-quiet", "decline") };
    case "approved":
      if (!emailed) {
        return {
          primary: ACTIONS.email,
          more: pick("check-in", "revoke", "waitlist", "decline"),
        };
      }
      return checkInOpen
        ? {
            primary: ACTIONS["check-in"],
            more: pick("revoke", "waitlist", "decline"),
          }
        : {
            primary: null,
            more: pick("check-in", "revoke", "waitlist", "decline"),
          };
    case "rejected":
      return {
        primary: ACTIONS.reconsider,
        more: pick("accept", "accept-quiet", "waitlist"),
      };
    case "checked_in":
      return {
        primary: null,
        more: pick("undo-check-in", "waitlist", "decline"),
      };
    default:
      return { primary: null, more: [] };
  }
}
