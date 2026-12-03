/**
 * "Sending 200 of 500" with a bar, for the admin sends that take minutes. The
 * count is how many recipients the server has finished with, so it only moves
 * forward when a batch comes back. Until the first one does, the bar pulses so
 * a send that has not reported yet does not look stuck.
 */
export function SendProgress({
  done,
  total,
}: {
  done: number;
  total: number;
}) {
  const share = total > 0 ? Math.min(1, done / total) : 0;
  return (
    <div role="status" className="max-w-md">
      <p className="text-[15px] tabular-nums text-[var(--text-primary)]">
        Sending {done} of {total}
      </p>
      <div
        role="progressbar"
        aria-label="Sending"
        aria-valuemin={0}
        aria-valuemax={total}
        aria-valuenow={done}
        className={`mt-2 h-1.5 overflow-hidden rounded-[var(--radius-sm)] bg-[var(--border-subtle)] ${done === 0 ? "animate-pulse" : ""}`}
      >
        <div
          className="h-full bg-accent transition-[width] duration-300"
          style={{ width: `${share * 100}%` }}
        />
      </div>
    </div>
  );
}
