import { useMemo, useState, useSyncExternalStore } from "react";

// The clock to the minute. React reads the snapshot more than once per render
// and needs the same answer each time, so it is not Date.now() itself.
const currentMinute = () => Math.floor(Date.now() / 60_000) * 60_000;

function subscribeMinute(onChange: () => void) {
  const id = setInterval(onChange, 60_000);
  return () => clearInterval(id);
}

/**
 * The current time, moving on every minute, for a screen that says whether an
 * event is today, open or over and may stay open all day.
 *
 * Until the clock is subscribed (the server render and hydration) it is the
 * moment the component mounted, so the first client render agrees with the
 * server's instead of reading a second clock.
 */
export function useNow(): Date {
  const [mountedAt] = useState(() => Date.now());
  const minute = useSyncExternalStore<number | null>(
    subscribeMinute,
    currentMinute,
    () => null,
  );
  const ms = minute ?? mountedAt;
  return useMemo(() => new Date(ms), [ms]);
}
