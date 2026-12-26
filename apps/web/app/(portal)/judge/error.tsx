"use client";

import { PortalError } from "@/components/portal/PortalError";

export default function JudgeError(props: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  return (
    <PortalError
      {...props}
      title="The desk did not load"
      hint="Check your connection and try again. Submitted evaluations are safe."
    />
  );
}
