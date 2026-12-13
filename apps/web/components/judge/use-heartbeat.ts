"use client";

import { useEffect } from "react";
import { useQuery } from "@connectrpc/connect-query";
import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";

/**
 * Keeps beating in a hidden tab: a judge reading Devpost in another tab is
 * still in the room, and 10 quiet minutes would get their presentations moved.
 * Window focus is handled by `beatOnReturn`, so react-query's own is off.
 */
export const HEARTBEAT_POLL = {
  refetchInterval: 60_000,
  refetchIntervalInBackground: true,
  refetchOnWindowFocus: false,
  staleTime: 0,
  retry: false,
} as const;

/** Calls `beat` as soon as the tab is shown again or the window regains focus. */
export function beatOnReturn(
  doc: Pick<
    Document,
    "addEventListener" | "removeEventListener" | "visibilityState"
  >,
  win: Pick<Window, "addEventListener" | "removeEventListener">,
  beat: () => void,
) {
  const onVisible = () => {
    if (doc.visibilityState === "visible") beat();
  };
  doc.addEventListener("visibilitychange", onVisible);
  win.addEventListener("focus", beat);
  return () => {
    doc.removeEventListener("visibilitychange", onVisible);
    win.removeEventListener("focus", beat);
  };
}

/**
 * Tells organisers the judge is still in their room. Off while `enabled` is
 * false (a judge who is not checked in has no seat), including the beat on
 * return, which a manual refetch would otherwise send anyway.
 */
export function useHeartbeat(hackathonId: string, enabled = true) {
  const { refetch } = useQuery(
    JudgingDeskService.method.heartbeat,
    { hackathonId },
    { enabled, ...HEARTBEAT_POLL },
  );
  useEffect(
    () =>
      enabled
        ? beatOnReturn(document, window, () => void refetch())
        : undefined,
    [enabled, refetch],
  );
}
