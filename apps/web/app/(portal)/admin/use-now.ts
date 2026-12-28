import { useMemo, useState, useSyncExternalStore } from "react";

// The clock to the minute. React reads the snapshot more than once per render
// and needs the same answer each time, so it is not Date.now() itself.
export const currentMinute = () => Math.floor(Date.now() / 60_000) * 60_000;

export function subscribeMinute(onChange: () => void) {
  const id = setInterval(onChange, 60_000);
  return () => clearInterval(id);
}

/**
 * The current time, moving on every minute, for a screen that says whether an
 * event is today, open or over and may stay open all day.
 *
 * Until the clock is subscribed (the server render and hydration) it is
 * `serverNow` when the page passes the server's clock, else the moment the
 * component mounted. A page whose server render already shows time-sorted data
 * must pass `serverNow`, or the server and the hydrating client read two clocks.
 */
export function useNow(serverNow?: number): Date {
  const [mountedAt] = useState(() => serverNow ?? Date.now());
  const minute = useSyncExternalStore<number | null>(
    subscribeMinute,
    currentMinute,
    () => null,
  );
  const ms = minute ?? mountedAt;
  return useMemo(() => new Date(ms), [ms]);
}
