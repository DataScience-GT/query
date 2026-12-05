/**
 * Who a scanned pass is for. A pass is a JSON payload carrying the edition and
 * one id, which is why a screenshot of it works: hackers, judges and volunteers
 * each carry their own `type`, and this is the one place that tells them apart.
 */
export type Pass =
  | { kind: "hacker"; participantId: string }
  | { kind: "judge"; judgeId: string }
  | { kind: "volunteer"; applicationId: string };

type Payload = Record<string, unknown> | null;

/** The id each pass type carries, or null when the payload lacks it. */
const READERS: Record<string, (payload: Record<string, unknown>) => Pass | null> =
  {
    CHECK_IN: (p) =>
      typeof p.participantId === "string"
        ? { kind: "hacker", participantId: p.participantId }
        : null,
    JUDGE_CHECK_IN: (p) =>
      typeof p.judgeId === "string" ? { kind: "judge", judgeId: p.judgeId } : null,
    VOLUNTEER_CHECK_IN: (p) =>
      typeof p.applicationId === "string"
        ? { kind: "volunteer", applicationId: p.applicationId }
        : null,
  };

const NOT_A_PASS = "That is not a hackathon pass. Scan the QR on their pass.";

/** The QR a judge shows at the registration desk. */
export const judgePassPayload = (hackathonId: string, judgeId: string) =>
  JSON.stringify({ type: "JUDGE_CHECK_IN", hackathonId, judgeId });

/** The QR a volunteer shows at the registration desk. */
export const volunteerPassPayload = (
  hackathonId: string,
  applicationId: string,
) => JSON.stringify({ type: "VOLUNTEER_CHECK_IN", hackathonId, applicationId });

/**
 * The pass in a scanned code. Returns a sentence for the person at the table
 * when the code is not a pass for this edition.
 */
export function parsePass(
  raw: string,
  hackathonId: string,
): Pass | { error: string } {
  let payload: Payload;
  try {
    payload = JSON.parse(raw) as Payload;
  } catch {
    return { error: NOT_A_PASS };
  }

  const type = payload?.type;
  const read =
    typeof type === "string" && Object.hasOwn(READERS, type)
      ? READERS[type]
      : null;
  const pass = payload && read ? read(payload) : null;
  if (!payload || !pass || typeof payload.hackathonId !== "string") {
    return { error: NOT_A_PASS };
  }

  if (payload.hackathonId !== hackathonId) {
    return { error: "That pass is for a different hackathon." };
  }

  return pass;
}

/**
 * The participant on a scanned event pass, for the tools that only take a
 * hacker's (the store table).
 */
export function readPass(
  raw: string,
  hackathonId: string,
): { participantId: string } | { error: string } {
  const pass = parsePass(raw, hackathonId);
  if ("error" in pass) return pass;
  if (pass.kind !== "hacker") {
    return { error: "That is a judge or volunteer pass. Scan a hacker's event pass." };
  }
  return { participantId: pass.participantId };
}
