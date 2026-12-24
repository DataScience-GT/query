// What a failed send says about the sends queued behind it.
//
// "limited": the sending account itself is out of quota or throttled. Every
// further send in the run fails the same way until the provider lifts it, so a
// mass send stops here and a retry later picks up the people not yet mailed.
// "other": this message failed on its own (a bad address, a full mailbox, a
// dropped connection), and the next one may well go through.
export type MailFailure = "limited" | "other";

// The reply codes nodemailer reports as `responseCode` that mean the server is
// not taking mail from us right now: 421 service closing, 450 and 451 deferred,
// 452 out of resources, 454 temporary authentication failure. The last is what
// Gmail answers a login with after "Too many login attempts".
const DEFERRED_REPLIES = new Set([421, 450, 451, 452, 454]);

// Wording that says it is our account, whatever the code. Gmail answers the
// daily quota with `550 5.4.5 Daily user sending quota exceeded`; a bare 550
// is also "no such user", so the enhanced status or the text has to say so.
// The status has to be a word of its own, or follow the reply code of a longer
// reply (550-5.4.5): an address in a banner or echoed back by the server, such
// as <5.4.5@a..com> or a@b-5.4.5, must not match.
const OUT_OF_QUOTA =
  /(?<!\S)(?:\d{3}-)?5\.4\.5(?!\S)|sending (?:quota|limit|rate)|too many login attempts/i;
const DAILY_QUOTA =
  /(?<!\S)(?:\d{3}-)?5\.4\.5(?!\S)|daily (?:user )?sending (?:quota|limit)/i;

/** The server's text and the error's message, as far as the error has them. */
function textOf(error: unknown): string {
  if (typeof error !== "object" || error === null) return "";
  const { response, message } = error as Record<string, unknown>;
  return [response, message]
    .filter((part): part is string => typeof part === "string")
    .join(" ");
}

/**
 * Whether a send failed because the account is out of quota or rate limited.
 *
 * Reads the fields nodemailer puts on an SMTP failure: `responseCode` (the
 * numeric reply), `response` (the server's text), `command` (the step that was
 * refused: AUTH, MAIL FROM, RCPT TO, DATA) and `message`. A failure at RCPT TO
 * is about one recipient, such as "452 4.2.2 over quota" for a full mailbox, so
 * only the wording about our own quota counts there.
 */
export function classifyMailError(error: unknown): MailFailure {
  if (typeof error !== "object" || error === null) return "other";
  const { responseCode, command } = error as Record<string, unknown>;

  if (OUT_OF_QUOTA.test(textOf(error))) return "limited";

  const reply = Number(responseCode);
  // The server is closing the connection on us, whichever step it was at.
  if (reply === 421) return "limited";
  if (command === "RCPT TO") return "other";
  return DEFERRED_REPLIES.has(reply) ? "limited" : "other";
}

/**
 * Whether a failed send says the day's quota is spent, which lasts far longer
 * than the other refusals `isMailLimited` reports.
 */
export const isDailyQuota = (error: unknown) => DAILY_QUOTA.test(textOf(error));

export const isMailLimited = (error: unknown) =>
  classifyMailError(error) === "limited";
