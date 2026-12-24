import { backendUrl } from "@query/contract/backend";

import { authService } from "./backend";

/** Both calls sit on a request somebody is waiting for. */
const TIMEOUT_MS = 1_500;

/**
 * Whether no email code can be sent right now. False when Go cannot say in time,
 * so the sign-in page offers the code.
 */
export async function emailSignInLimited(): Promise<boolean> {
  if (!backendUrl()) return false;
  // The call's own timeout does not cover fetching the identity token.
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<false>((resolve) => {
    timer = setTimeout(resolve, TIMEOUT_MS, false);
  });
  try {
    const read = authService()
      .getEmailLimit({}, { timeoutMs: TIMEOUT_MS })
      .then(({ limited }) => limited);
    return await Promise.race([read, late]);
  } catch {
    return false;
  } finally {
    clearTimeout(timer);
  }
}

/** Tells Go the mail account refused a sign-in email. A failure is dropped. */
export async function recordEmailLimit(daily: boolean): Promise<void> {
  if (!backendUrl()) return;
  try {
    await authService().markEmailLimited({ daily }, { timeoutMs: TIMEOUT_MS });
  } catch {
    // This visitor is told anyway.
  }
}
