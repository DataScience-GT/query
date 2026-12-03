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
// The lookbehind keeps an address like 10.5.4.5 in a banner from matching.
const OUT_OF_QUOTA =
  /(?<![\d.])5\.4\.5\b|sending (?:quota|limit|rate)|too many login attempts/i;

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
  const { responseCode, response, command, message } = error as Record<
    string,
    unknown
  >;

  const text = [response, message]
    .filter((part): part is string => typeof part === "string")
    .join(" ");
  if (OUT_OF_QUOTA.test(text)) return "limited";

  const reply = Number(responseCode);
  // The server is closing the connection on us, whichever step it was at.
  if (reply === 421) return "limited";
  if (command === "RCPT TO") return "other";
  return DEFERRED_REPLIES.has(reply) ? "limited" : "other";
}

export const isMailLimited = (error: unknown) =>
  classifyMailError(error) === "limited";
