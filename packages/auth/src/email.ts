import nodemailer from "nodemailer";
import type { Transporter } from "nodemailer";
import {
  HACKLYTICS_URL,
  NOREPLY_EMAIL,
  ORG_NAME_SPOKEN,
  ORG_SHORT,
  SITE_ORIGIN,
  VENUE_TZ,
} from "@query/core";

// Owns the pooled SMTP connection for the process. `pool: true` only does
// anything if the transporter outlives the message — built per call, every
// recipient paid a fresh TCP + TLS + AUTH handshake, which is the difference
// between a mass send finishing and timing out. Built on first send, so
// importing never requires SMTP config.
export class Mailer {
  private transporter: Transporter | null = null;

  private connection(): Transporter {
    if (!this.transporter) {
      this.transporter = nodemailer.createTransport({
        host: process.env.EMAIL_SERVER_HOST,
        port: Number(process.env.EMAIL_SERVER_PORT || "587"),
        auth: {
          user: process.env.EMAIL_SERVER_USER,
          pass: process.env.EMAIL_SERVER_PASSWORD,
        },
        pool: true,
        // Deliberately env-tunable. A consumer Gmail account tolerates far less than
        // a bulk provider, and the same code serves both: point EMAIL_SERVER_* at
        // Mailgun/SendGrid/SES and raise these, config only.
        maxConnections: Number(process.env.EMAIL_MAX_CONNECTIONS || "5"),
        maxMessages: Number(process.env.EMAIL_MAX_MESSAGES || "100"),
      });
    }
    return this.transporter;
  }

  // The one send path. Templates describe a message; this puts it on the wire,
  // so the shell, the from address and the text alternative cannot drift.
  async send({
    email,
    subject,
    heading,
    paragraphs,
    ctaLabel,
    ctaUrl,
    theme,
  }: TransactionalEmail) {
    const bodyHtml = paragraphs
      .map(
        (paragraph) =>
          `<p style="margin: 0 0 16px 0;">${escapeHtml(paragraph).replace(/\n/g, "<br />")}</p>`,
      )
      .join("");

    // Text alternative, not an afterthought: a Gmail clipping or a plain-text
    // client otherwise shows a blank message, and the CTA is the whole point.
    const text = [
      ...paragraphs,
      ctaUrl ? `${ctaLabel ?? "Open"}: ${ctaUrl}` : "",
    ]
      .filter(Boolean)
      .join("\n\n");

    await this.connection().sendMail({
      from: process.env.EMAIL_FROM || NOREPLY_EMAIL,
      to: email,
      subject,
      text,
      html:
        theme === "hacklytics"
          ? renderHacklyticsShell({ heading, bodyHtml, ctaLabel, ctaUrl })
          : renderShell({ heading, bodyHtml, ctaLabel, ctaUrl }),
    });
  }
}

/** One per process, so the pool is shared by every template below. */
export const mailer = new Mailer();

const escapeHtml = (value: string) =>
  value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#039;");

// The shared shell every transactional message uses, so an announcement looks
// like it came from the same organisation as the acceptance.
const renderShell = ({
  heading,
  bodyHtml,
  ctaLabel,
  ctaUrl,
}: {
  heading: string;
  bodyHtml: string;
  ctaLabel?: string;
  ctaUrl?: string;
}) => {
  const mainColor = "#10b981";
  const backgroundColor = "#0f172a";
  const textColor = "#f8fafc";

  const cta =
    ctaLabel && ctaUrl
      ? `<a href="${escapeHtml(ctaUrl)}" style="display: inline-block; padding: 14px 32px; background: ${mainColor}; color: #052e21; font-weight: 700; text-decoration: none; font-size: 14px; letter-spacing: 0.5px;">${escapeHtml(ctaLabel)}</a>`
      : "";

  return `
<body style="background: ${backgroundColor}; font-family: 'Segoe UI', Tahoma, Geneva, Verdana, sans-serif; padding: 20px; margin: 0;">
  <table width="100%" border="0" cellspacing="0" cellpadding="0" style="background: ${backgroundColor}; max-width: 600px; margin: auto; border-radius: 16px; overflow: hidden; box-shadow: 0 4px 30px rgba(0, 0, 0, 0.5);">
    <tr>
      <td style="background: linear-gradient(90deg, #10b981 0%, #0ea5e9 100%); height: 4px;"></td>
    </tr>
    <tr>
      <td style="padding: 40px 20px; text-align: center; background: rgba(255, 255, 255, 0.03); border: 1px solid rgba(255,255,255,0.05);">
        <div style="margin-bottom: 24px;">
          <h1 style="color: ${textColor}; font-size: 24px; font-weight: 300; letter-spacing: 1px; margin: 0;">DataScience<span style="font-weight: 600; color: ${mainColor};">GT</span></h1>
        </div>
        <h2 style="color: ${textColor}; font-size: 20px; font-weight: 400; margin-bottom: 16px;">${escapeHtml(heading)}</h2>
        <div style="color: #94a3b8; font-size: 15px; line-height: 1.6; margin-bottom: 24px; text-align: left;">${bodyHtml}</div>
        ${cta}
      </td>
    </tr>
    <tr>
      <td style="text-align: center; padding: 20px; background: #020617; color: #475569; font-size: 11px;">
        &copy; ${new Date().getFullYear()} ${ORG_NAME_SPOKEN}
      </td>
    </tr>
  </table>
</body>
  `;
};

// The Hacklytics look, for mail about a Hacklytics edition: the event site's
// dark ground, bloom pink button and pixel wordmark (sites/hacklytics2027
// globals.css tokens). Email clients load almost no web fonts, so the
// wordmark is an image and the text faces fall back to system ones. Tables
// and inline styles only; the ground is set on every cell so a client that
// drops the body background still shows it.
const renderHacklyticsShell = ({
  heading,
  bodyHtml,
  ctaLabel,
  ctaUrl,
}: {
  heading: string;
  bodyHtml: string;
  ctaLabel?: string;
  ctaUrl?: string;
}) => {
  const ground = "#0e0f13";
  const raised = "#15171d";
  const rule = "#262731";
  const ink = "#f3f5f8";
  const ink2 = "#b4bac6";
  const ink3 = "#8f96a5";
  const bloom = "#ffbfcf";
  const onBloom = "#1a0a10";
  const sans =
    "'Instrument Sans', -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif";
  const pixel = "'Silkscreen', 'Courier New', Courier, monospace";

  const cta =
    ctaLabel && ctaUrl
      ? `<table role="presentation" border="0" cellspacing="0" cellpadding="0" style="margin: 8px 0 0 0;">
          <tr>
            <td style="background: ${bloom}; border-radius: 8px;">
              <a href="${escapeHtml(ctaUrl)}" style="display: inline-block; padding: 14px 24px; font-family: ${sans}; font-size: 15px; font-weight: 600; line-height: 20px; color: ${onBloom}; text-decoration: none; border-radius: 8px;">${escapeHtml(ctaLabel)}</a>
            </td>
          </tr>
        </table>`
      : "";

  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="dark">
<meta name="supported-color-schemes" content="dark">
<link href="https://fonts.googleapis.com/css2?family=Instrument+Sans:wght@400;600&family=Silkscreen&display=swap" rel="stylesheet">
</head>
<body style="margin: 0; padding: 0; background: ${ground};">
<table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="background: ${ground};">
  <tr>
    <td align="center" style="padding: 32px 16px; background: ${ground};">
      <table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="max-width: 560px;">
        <tr>
          <td style="padding: 0 0 24px 0; background: ${ground};">
            <table role="presentation" border="0" cellspacing="0" cellpadding="0">
              <tr>
                <td style="vertical-align: middle; padding-right: 14px;">
                  <img src="${HACKLYTICS_URL}/apple-icon.png" width="44" height="44" alt="" style="display: block; border: 0; border-radius: 10px;">
                </td>
                <td style="vertical-align: middle;">
                  <a href="${HACKLYTICS_URL}" style="text-decoration: none;"><img src="${HACKLYTICS_URL}/email/hacklytics-wordmark.png" width="224" height="20" alt="Hacklytics" style="display: block; border: 0; color: ${ink}; font-family: ${pixel}; font-size: 20px;"></a>
                </td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background: ${raised}; border: 1px solid ${rule}; border-top: 3px solid ${bloom}; border-radius: 12px; padding: 36px 32px;">
            <h1 style="margin: 0 0 20px 0; font-family: ${pixel}; font-size: 26px; line-height: 32px; font-weight: 400; color: ${ink};">${escapeHtml(heading)}</h1>
            <div style="font-family: ${sans}; font-size: 16px; line-height: 26px; color: ${ink2};">${bodyHtml}</div>
            ${cta}
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 4px 0 4px; background: ${ground}; font-family: ${sans}; font-size: 12px; line-height: 18px; color: ${ink3};">
            Hacklytics is run by ${escapeHtml(ORG_NAME_SPOKEN)} (${escapeHtml(ORG_SHORT)}).
            <a href="${HACKLYTICS_URL}" style="color: ${ink3}; text-decoration: underline;">hacklytics.io</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>`;
};

const DEFAULT_HOST = SITE_ORIGIN;

// Every message this product sends, in one shape. `paragraphs` is plain text
// — always. Each is escaped and wrapped, so no template can turn a name or an
// organiser's compose box into markup in thousands of inboxes. A template
// that needs a link says so with `ctaUrl`, not by writing an anchor.
export type TransactionalEmail = {
  email: string;
  subject: string;
  heading: string;
  paragraphs: string[];
  ctaLabel?: string;
  ctaUrl?: string;
  /** "hacklytics" renders the Hacklytics look; anything else the DS@GT one. */
  theme?: "hacklytics";
};

/** Kept as the module's entry point; the templates and callers both use it. */
export async function sendTransactionalEmail(message: TransactionalEmail) {
  await mailer.send(message);
}

// One announcement to one recipient. `body` is plain text written by an
// organiser in the admin panel, split on blank lines into paragraphs.
export async function sendAnnouncementEmail({
  email,
  subject,
  heading,
  body,
  ctaLabel,
  ctaUrl,
}: {
  email: string;
  subject: string;
  heading: string;
  body: string;
  ctaLabel?: string;
  ctaUrl?: string;
}) {
  await sendTransactionalEmail({
    email,
    subject,
    heading,
    paragraphs: body.split(/\n{2,}/),
    ctaLabel,
    ctaUrl,
  });
}

// Registration has opened on an edition the recipient asked to hear about.
// The interest list exists for exactly this moment and nothing sent it.
export async function sendRegistrationOpenEmail({
  email,
  hackathonName,
  registerUrl,
}: {
  email: string;
  hackathonName: string;
  registerUrl?: string;
}) {
  await sendTransactionalEmail({
    email,
    subject: `Registration is open for ${hackathonName}`,
    heading: "Registration is open",
    paragraphs: [
      `You asked to hear when ${hackathonName} opened. It just did.`,
      "Spots are limited and applications are reviewed as they arrive, so it is worth registering early.",
    ],
    ctaLabel: "Register now",
    ctaUrl: registerUrl ?? `${DEFAULT_HOST}/hacklytics`,
  });
}

// A judge's application was approved. Between applying and approval a judge
// had no email and no status screen, while the success screen promised one.
export async function sendJudgeApprovedEmail({
  email,
  hackathonName,
  host = DEFAULT_HOST,
}: {
  email: string;
  hackathonName: string;
  host?: string;
}) {
  await sendTransactionalEmail({
    email,
    subject: `You're confirmed as a judge for ${hackathonName}`,
    heading: "You're confirmed as a judge",
    paragraphs: [
      `Your application to judge ${hackathonName} has been approved.`,
      "Judging takes place on Sunday only. You're welcome to join us earlier in the weekend, but nothing is scheduled for judges before Sunday.",
      "Joining the Hacklytics Discord is required for judges. Schedules and room changes are posted there. Use the Join the Hacklytics Discord step in the judge portal.",
      "Club judges: sign in on your phone before you scan the code at your room or table, so your scores count under your account.",
      "On the day, scan the QR code at your judging room or table to take your seat, then score each project as it presents.",
    ],
    ctaLabel: "Open the judge portal",
    ctaUrl: `${host}/judge`,
  });
}

// An organiser added someone as a judge directly, so there was no application
// to approve. Reusing the approval copy would thank them for one they never
// made.
export async function sendJudgeAddedEmail({
  email,
  hackathonName,
  host = DEFAULT_HOST,
}: {
  email: string;
  hackathonName: string;
  host?: string;
}) {
  await sendTransactionalEmail({
    email,
    subject: `You've been added as a judge for ${hackathonName}`,
    heading: "You've been added as a judge",
    paragraphs: [
      `An organizer added you as a judge for ${hackathonName}. There is nothing to apply for or wait on.`,
      "Judging takes place on Sunday only. You're welcome to join us earlier in the weekend, but nothing is scheduled for judges before Sunday.",
      "Joining the Hacklytics Discord is required for judges. Schedules and room changes are posted there. Use the Join the Hacklytics Discord step in the judge portal.",
      "Sign in on your phone before you scan the code at your room or table, so your scores count under your account.",
      "On the day, scan the QR code at your judging room or table to take your seat, then score each project as it presents.",
    ],
    ctaLabel: "Open the judge portal",
    ctaUrl: `${host}/judge`,
  });
}

// The judging itinerary went live. Until it does, the Judging tab hides rooms
// and times, and a team had no other way to learn where to stand.
export async function sendJudgingTimesPostedEmail({
  email,
  hackathonName,
  hackathonId,
  host = DEFAULT_HOST,
}: {
  email: string;
  hackathonName: string;
  hackathonId: string;
  host?: string;
}) {
  await sendTransactionalEmail({
    email,
    subject: `Your judging times are posted for ${hackathonName}`,
    heading: "Your judging times are posted",
    paragraphs: [
      `Where and when your project presents at ${hackathonName} is now on the Judging tab.`,
      "If the tab asks you to claim your place on the project, do that first and your times appear.",
      "Check it before you head to your room or table, and be there a few minutes early.",
    ],
    ctaLabel: "See your judging times",
    ctaUrl: `${host}/hackathons/${hackathonId}?tab=JUDGING`,
  });
}

// A decision on an application to join an initiative, or on a proposal to run
// one. People applied and heard nothing: the decision was visible only to
// whoever made it, so the applicant's only option was to keep checking.
export async function sendInitiativeDecisionEmail({
  email,
  initiativeTitle,
  accepted,
  kind,
  note,
}: {
  email: string;
  initiativeTitle: string;
  accepted: boolean;
  /** "application" — joining one; "proposal" — asking to run one. */
  kind: "application" | "proposal";
  note?: string | null;
}) {
  const subject = accepted
    ? `You're in: ${initiativeTitle}`
    : `An update on ${initiativeTitle}`;

  const paragraphs = accepted
    ? kind === "proposal"
      ? [
          `Your proposal for ${initiativeTitle} was approved. You can now set it up and open it for applications.`,
        ]
      : [`You've been accepted to ${initiativeTitle}. Your leader will be in touch with what happens next.`]
    : kind === "proposal"
      ? [`Your proposal for ${initiativeTitle} was not taken forward this time.`]
      : [
          `Your application to ${initiativeTitle} was not accepted this time.`,
          "Other projects are open, and applying again later is welcome.",
        ];

  if (note) paragraphs.push(note);

  await sendTransactionalEmail({
    email,
    subject,
    heading: accepted ? "Good news" : "An update",
    paragraphs,
    ctaLabel: accepted && kind === "proposal" ? "Open your project" : "See projects",
    ctaUrl:
      accepted && kind === "proposal"
        ? `${DEFAULT_HOST}/lead`
        : `${DEFAULT_HOST}/initiatives`,
  });
}

// An application to join a subteam: received, accepted or turned down. The
// receipt exists because an application nobody acknowledges reads as lost.
export async function sendSubteamApplicationEmail({
  email,
  subteamName,
  outcome,
  note,
}: {
  email: string;
  subteamName: string;
  outcome: "received" | "accepted" | "rejected";
  note?: string | null;
}) {
  const subject =
    outcome === "received"
      ? `We got your application to ${subteamName}`
      : outcome === "accepted"
        ? `You're in: ${subteamName}`
        : `An update on ${subteamName}`;

  const paragraphs =
    outcome === "received"
      ? [
          `Your application to ${subteamName} is in. An organizer will review it and you will hear back by email.`,
          "You can check its status, or withdraw it while it is waiting, from the subteams page.",
        ]
      : outcome === "accepted"
        ? [
            `You've been accepted to ${subteamName}. An organizer will be in touch with what happens next.`,
          ]
        : [
            `Your application to ${subteamName} was not accepted this time.`,
            "Applying again later is welcome.",
          ];

  if (note) paragraphs.push(note);

  await sendTransactionalEmail({
    email,
    subject,
    heading:
      outcome === "received"
        ? "Application received"
        : outcome === "accepted"
          ? "Good news"
          : "An update",
    paragraphs,
    ctaLabel: "See subteams",
    ctaUrl: `${DEFAULT_HOST}/subteams`,
  });
}

/** Results are published and public. */
export async function sendResultsPublishedEmail({
  email,
  hackathonName,
  resultsUrl,
  host = DEFAULT_HOST,
}: {
  email: string;
  hackathonName: string;
  resultsUrl?: string;
  host?: string;
}) {
  await sendTransactionalEmail({
    email,
    subject: `${hackathonName} results are live`,
    heading: "Results are live",
    paragraphs: [
      `The judging for ${hackathonName} is finished and the results are published.`,
      "Thank you for building with us.",
    ],
    ctaLabel: "See the results",
    ctaUrl: resultsUrl ?? `${host}/hackathons`,
  });
}

// A link that attaches a judged project to the recipient's portal account.
// Devpost lists the address someone signed up there with, which is often not
// the one they sign in with here, so matching on email alone strands them.
export async function sendJudgingClaimEmail({
  email,
  hackathonName,
  projectTitle,
  claimUrl,
  invitedBy,
}: {
  email: string;
  hackathonName: string;
  projectTitle: string;
  claimUrl: string;
  /** The teammate who added them, when Devpost did not list them. */
  invitedBy?: string | null;
}) {
  await sendTransactionalEmail({
    email,
    subject: `Claim your place on ${projectTitle}`,
    heading: "Claim your project",
    paragraphs: [
      invitedBy
        ? `${invitedBy} added you to ${projectTitle} for judging at ${hackathonName}.`
        : `${projectTitle} is entered for judging at ${hackathonName}, and you are listed on its team.`,
      "Open the link while signed in to the portal account you checked in with. Where and when you present, and your feedback, then appear on the Judging tab.",
      "The link works once and stops working when the event ends.",
    ],
    ctaLabel: "Claim your place",
    ctaUrl: claimUrl,
  });
}

// Sent once, three days after somebody last touched an application they never
// submitted. The only message here that nobody asked for, so it is short, says
// plainly that nothing is lost, and tells them they can ignore it.
export async function sendApplicationReminderEmail({
  email,
  hackathonName,
  hackathonUrl,
  deadline,
}: {
  email: string;
  hackathonName: string;
  /** The edition's page in the portal, where the form reopens on their draft. */
  hackathonUrl: string;
  /** When applications close, if the edition has a deadline. */
  deadline?: Date | null;
}) {
  const hacklytics = /^hacklytics/i.test(hackathonName);
  await sendTransactionalEmail({
    email,
    subject: hacklytics
      ? "Finish your Hacklytics application"
      : `Finish your ${hackathonName} application`,
    heading: "Finish your application",
    paragraphs: [
      `You started your ${hackathonName} application but haven't sent it yet. Your answers are saved, so you can pick up where you left off.`,
      ...(deadline
        ? [
            `Applications close ${new Intl.DateTimeFormat("en-US", {
              timeZone: VENUE_TZ,
              month: "long",
              day: "numeric",
            }).format(deadline)}.`,
          ]
        : []),
      "If you've changed your mind, ignore this email. We won't send another reminder.",
      hacklytics ? "Hacklytics team" : "DS@GT",
    ],
    ctaLabel: "Finish your application",
    ctaUrl: hackathonUrl,
    theme: hacklytics ? "hacklytics" : undefined,
  });
}

export async function sendAcceptanceEmail({
  email,
  hackathonName,
  host = DEFAULT_HOST,
}: {
  email: string;
  hackathonName: string;
  host?: string;
}) {
  await sendTransactionalEmail({
    email,
    subject: `You're accepted to ${hackathonName}!`,
    heading: "You're accepted!",
    paragraphs: [
      `Congratulations! You have been accepted to participate in ${hackathonName}.`,
      "Head over to the Hackathon Hub to view the event details, find a team, and get ready to build.",
      "Confirm you're coming in the Hackathon Hub, then join the Hacklytics Discord to get your flower role.",
    ],
    ctaLabel: "Go to Hackathon Hub",
    ctaUrl: `${host}/hackathons`,
    // A Hacklytics edition gets the event's own look; any other hackathon
    // keeps the DS@GT one.
    theme: /^hacklytics/i.test(hackathonName) ? "hacklytics" : undefined,
  });
}

// A volunteer application was approved. Calm and specific: what is confirmed,
// what their way of helping means, what to do next, and where to change plans.
// Approving does not give check-in scanner access, so the mail does not
// promise it.
export async function sendVolunteerApprovedEmail({
  email,
  hackathonName,
  mode,
  volunteerUrl,
}: {
  email: string;
  hackathonName: string;
  /** How they offered to help. */
  mode: "in_person" | "online" | "both";
  /** The edition's volunteer page in the portal. */
  volunteerUrl: string;
}) {
  const hacklytics = /^hacklytics/i.test(hackathonName);
  const discord = hacklytics ? "Hacklytics" : "event";
  const inPerson =
    "Shifts and venue details are shared in the " + discord + " Discord before the weekend.";
  const mentoring =
    "The mentor channels in the " + discord + " Discord are where hackers' questions come in.";
  const meaning = {
    in_person: "You'll help in person at the venue. " + inPerson,
    online:
      "You'll help as an online mentor, answering hackers' questions from wherever you are. " +
      mentoring,
    both:
      "You'll help both ways: in person at the venue and as an online mentor. " +
      inPerson +
      " " +
      mentoring,
  }[mode];
  await sendTransactionalEmail({
    email,
    subject: `You're confirmed as a ${hacklytics ? "Hacklytics" : hackathonName} volunteer`,
    heading: `You're confirmed as a ${hacklytics ? "Hacklytics" : hackathonName} volunteer`,
    paragraphs: [
      `An organizer approved your application to volunteer at ${hackathonName}. Thank you for giving the weekend your time.`,
      meaning,
      `Next, join the ${discord} Discord. It is required for volunteers.`,
      "Your application stays in the portal with the times you offered. If your plans change, withdraw there so organizers can plan around you.",
      hacklytics ? "Hacklytics team" : "DS@GT",
    ],
    ctaLabel: "Open your volunteer page",
    ctaUrl: volunteerUrl,
    theme: hacklytics ? "hacklytics" : undefined,
  });
}

// A volunteer application was declined. Short, and without a reason: the
// roster follows the roles and times the event needs, which is not a verdict
// on the person.
export async function sendVolunteerDeclinedEmail({
  email,
  hackathonName,
}: {
  email: string;
  hackathonName: string;
}) {
  const hacklytics = /^hacklytics/i.test(hackathonName);
  await sendTransactionalEmail({
    email,
    subject: `Your ${hacklytics ? "Hacklytics" : hackathonName} volunteer application`,
    heading: "About your volunteer application",
    paragraphs: [
      `Thank you for offering to volunteer at ${hackathonName}. We can't place you this time.`,
      "Shifts follow the roles and times the weekend needs, so a decline says little about you.",
      hacklytics ? "Hacklytics team" : "DS@GT",
    ],
    theme: hacklytics ? "hacklytics" : undefined,
  });
}
