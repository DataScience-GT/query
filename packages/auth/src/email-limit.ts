import { backendUrl } from "@query/contract/backend";

import { authService } from "./backend";

/** Both calls sit on a request somebody is waiting for. */
const TIMEOUT_MS = 1_500;

/**
 * Whether the mail account refused a send in the last hour. False when Go cannot
 * say, so the sign-in page offers the code.
 */
export async function emailSignInLimited(): Promise<boolean> {
  if (!backendUrl()) return false;
  try {
    const { limited } = await authService().getEmailLimit(
      {},
      { timeoutMs: TIMEOUT_MS },
    );
    return limited;
  } catch {
    return false;
  }
}

/** Tells Go the mail account refused a sign-in email. A failure is dropped. */
export async function recordEmailLimit(): Promise<void> {
  if (!backendUrl()) return;
  try {
    await authService().markEmailLimited({}, { timeoutMs: TIMEOUT_MS });
  } catch {
    // This visitor is told anyway.
  }
}
