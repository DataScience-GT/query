import type { NextAuthConfig } from "next-auth";
import GoogleProvider from "next-auth/providers/google";
import EmailProvider from "next-auth/providers/nodemailer";
import { backendUrl } from "@query/contract/backend";
import { AuthIssueOutcome } from "@query/contract/gen/query/v1/authjs_pb";
import { NOREPLY_EMAIL } from "@query/core";
import { siteOrigin } from "@query/core/server";
import { randomInt } from "node:crypto";
import { discordProviders, hasVerifiedDiscordEmail } from "./discord";
import {
  currentClientIp,
  markCodesBusy,
  markEmailLimited,
  markLinkOnly,
} from "./sign-in-attempt";
import { isMailLimited } from "./mail-limit";
import { escapeHtml, renderShell } from "./email-shell";
import { authService, signInService } from "./backend";

// The sign-in code in the shared shell (email-shell.ts), so it looks like the
// rest of the club's mail. The code is one run of text, not a box per digit:
// it can be selected and copied whole, and no client has to honour fixed sizes.
function html(params: { code: string; host: string }) {
  const { code, host } = params;
  return renderShell({
    heading: "Your Verification Code",
    bodyHtml: `<p style="margin: 0 0 16px 0;">Enter this code on <strong>${escapeHtml(host)}</strong> to sign in. It expires in 10 minutes.</p>
            <p style="margin: 0 0 8px 0; font-family: 'Courier New', Courier, monospace; font-size: 32px; line-height: 40px; font-weight: 700; letter-spacing: 8px; color: #111827;">${escapeHtml(code)}</p>`,
    note: "If you didn't request this email, you can safely ignore it.",
  });
}

/** How long a sign-in link emailed to an address locked out of codes works. */
const LINK_MAX_AGE_SECONDS = 60 * 60;

/** The email for an address locked out of codes: Auth.js's link, no code. */
function linkHtml(params: { url: string; host: string }) {
  return renderShell({
    heading: "Use this link to sign in",
    bodyHtml: `<p style="margin: 0 0 16px 0;">Codes for this address are paused for a while after too many wrong tries, so this email has a link, not a code. It works once and expires in an hour.</p>`,
    ctaLabel: `Sign in to ${params.host}`,
    ctaUrl: params.url,
    note: "If you didn't request this email, you can safely ignore it.",
  });
}

export const authConfig: NextAuthConfig = {
  trustHost: true,
  providers: [
    GoogleProvider({
      clientId: process.env.GOOGLE_CLIENT_ID as string,
      clientSecret: process.env.GOOGLE_CLIENT_SECRET as string,
      allowDangerousEmailAccountLinking: true,
      // PKCE + state are the CSRF protection on the OAuth callback. Disabled
      // (`checks: []`) they combined with allowDangerousEmailAccountLinking to let
      // a forged callback attach an attacker's identity to an existing account. If
      // sign-in fails with "State cookie was missing", the cause is cookie/host
      // config (AUTH_URL must match the public origin), not this array.
      checks: ["pkce", "state"],
      authorization: {
        params: {
          prompt: "consent",
          access_type: "offline",
          response_type: "code",
        },
      },
    }),
    // Discord is optional: only registered when both client variables are set,
    // so deployments without them keep working. Signing in grants no Discord
    // roles; see discord.ts.
    ...discordProviders(),
    EmailProvider({
      server: {
        host: process.env.EMAIL_SERVER_HOST as string,
        port: Number(process.env.EMAIL_SERVER_PORT || "587"),
        auth: {
          user: process.env.EMAIL_SERVER_USER as string,
          pass: process.env.EMAIL_SERVER_PASSWORD as string,
        },
        pool: true,
      },
      from: process.env.EMAIL_FROM || NOREPLY_EMAIL,
      // Auth.js writes a link token for every request, but the email only
      // carries the link while an address is locked out of codes. One hour.
      maxAge: LINK_MAX_AGE_SECONDS,
      // 6-digit code flow: the user types the code. While wrong guesses have
      // locked the address out of codes, the email carries Auth.js's own link
      // instead, so whoever owns the inbox can still get in.
      sendVerificationRequest: async ({ identifier, provider, url }) => {
        // This 6-digit code is the sole factor for email sign-in, so it must come
        // from a CSPRNG — Math.random() is predictable from observed outputs.
        const code = randomInt(100000, 1000000).toString();
        // Set below when the address is locked out of codes.
        let linkOnly = false;

        // The caps, the lockout, the one-a-minute rule and the code's row are one
        // step in Go (AuthService.IssueCode): outstanding codes for this
        // identifier are dropped, so no one can stack up live codes to guess at,
        // and a refused cap spends nothing. Beyond a cap nothing is sent, and
        // the sign-in route is told, so the page says codes are busy instead of
        // reporting one sent. A locked address is sent the link instead of a
        // code, so a lock must not keep its owner out.
        if (backendUrl()) {
          const { outcome } = await authService().issueCode({
            identifier,
            code,
            clientIp: currentClientIp() ?? undefined,
          });
          if (outcome === AuthIssueOutcome.BUSY) {
            markCodesBusy();
            return;
          }
          // A repeat inside the minute sends nothing and keeps the code
          // already in the inbox.
          if (outcome === AuthIssueOutcome.RECENT) return;
          if (outcome === AuthIssueOutcome.LINK) linkOnly = true;
        }

        const { createTransport } = await import("nodemailer");
        const transport = createTransport(provider.server);

        const baseUrl = siteOrigin();
        const host = new URL(baseUrl).host;

        try {
          const result = await transport.sendMail({
            to: identifier,
            from: provider.from,
            ...(linkOnly
              ? {
                  subject: `Your sign-in link for ${host}`,
                  text: `Use this link to sign in to ${host}:\n\n${url}\n\nCodes for this address are paused for a while after too many wrong tries, so this email has a link, not a code. It works once and expires in an hour.\n\nIf you didn't request this, you can safely ignore this email.\n`,
                  html: linkHtml({ url, host }),
                }
              : {
                  subject: `${code} — Your sign-in code for ${host}`,
                  text: `Your sign-in code is: ${code}\n\nEnter this code on ${host} to sign in. It expires in 10 minutes.\n\nIf you didn't request this, you can safely ignore this email.\n`,
                  html: html({ code, host }),
                }),
          });

          const failed = result.rejected
            .concat(result.pending ?? [])
            .filter(Boolean);
          if (failed.length) {
            throw new Error(`Email(s) could not be sent`);
          }
        } catch (error) {
          // The row above now looks freshly issued; left in place it would make
          // the retry inside the next minute send nothing and report success.
          // (A link has no row of its own to take back.)
          if (backendUrl() && !linkOnly) {
            await authService()
              .discardCode({ identifier, code })
              .catch(() => undefined);
          }
          // Out of quota is not this address's fault. Whatever is thrown here
          // reaches the page as `error=Configuration` (Auth.js logs the message
          // and drops it), which reads as a problem with the address. So say it
          // the way the busy caps do: mark the request, return, and let the
          // route answer.
          if (isMailLimited(error)) {
            markEmailLimited();
            return;
          }
          throw new Error(
            "Failed to send verification email. Please try again later.",
            { cause: error },
          );
        }
        // Only once it is sent: a failed send is an error, not a link.
        if (linkOnly) markLinkOnly();
      },
    }),
  ],
  basePath: "/api/auth",
  pages: {
    signIn: "/login",
    error: "/auth/error",
  },
  callbacks: {
    // allowDangerousEmailAccountLinking trusts the address to be the user's own.
    // Auth.js's Google provider never checks email_verified, so an unverified
    // Google address could be linked into the member who owns it. Google must
    // say `email_verified: true`, and Discord's profile has the same hole, so it
    // must say `verified: true` and carry an email; anything else is refused before an account is created or linked.
    async signIn({ account, profile }) {
      if (account?.provider === "google" && profile?.email_verified !== true) {
        return false;
      }
      if (account?.provider === "discord" && !hasVerifiedDiscordEmail(profile)) {
        return false;
      }
      return true;
    },
    // No database work beyond what the adapter already did. With the database
    // session strategy this runs on every request, so anything queried here is
    // queried once per request per user — a judge lookup used to live here and
    // cost a second connection checkout across the whole fleet. Judge status
    // comes from user.getPortalContext (cached) and judge.isJudge.
    async session({ session, user }) {
      if (user && session.user) {
        session.user.id = user.id;
      }
      return session;
    },
    async redirect({ url, baseUrl }) {
      return url.startsWith("/")
        ? `${baseUrl}${url}`
        : new URL(url).origin === baseUrl
          ? url
          : baseUrl;
    },
  },
  events: {
    // Claim a paid-but-unlinked payment on every sign-in. Linking used to happen
    // only inside the membership page via a mutation the client fired on mount,
    // so anyone who paid and never opened that page stayed unlinked forever.
    // Sign-in is the one place every member passes through and the address here
    // is provider-verified. Failures are swallowed: a membership that cannot be
    // granted must never block the sign-in.
    async signIn({ user }) {
      if (!backendUrl() || !user?.id || !user.email) return;
      // Someone who got in this way owns the address, so guesses at its code
      // by anyone else stop counting against them. Go folds the spelling the
      // way the code route keys its rows.
      try {
        await authService().clearFailures({ email: user.email });
      } catch {
        // Nothing here may break sign-in either.
      }
      try {
        await signInService().claimPayments({ userId: user.id });
      } catch {
        // Swallowed deliberately — see above. Nothing here may break sign-in.
      }
    },
  },
  session: {
    strategy: "database",
    maxAge: 30 * 24 * 60 * 60,
    updateAge: 24 * 60 * 60,
  },
  debug: process.env.NODE_ENV === "development",
};
