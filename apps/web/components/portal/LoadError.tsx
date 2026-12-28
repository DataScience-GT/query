import { Alert } from "@query/ui/Alert";
import { btnSecondary } from "@query/ui/classes";

/** A read that failed, shown in place of what it would have filled. */
export function LoadError({
  message,
  onRetry,
  className = "",
}: {
  message: string;
  onRetry: () => void;
  className?: string;
}) {
  return (
    <div className={`flex flex-col items-start gap-4 ${className}`}>
      <Alert>{message}</Alert>
      <button type="button" onClick={onRetry} className={btnSecondary}>
        Try again
      </button>
    </div>
  );
}
