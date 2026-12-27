"use client";

import { useState, useEffect, useRef } from "react";
import { useSession, signIn } from "next-auth/react";
import { useRouter } from "next/navigation";
import {
  emailSignInProblem,
  isEmailLimited,
  linkOnlySent,
  linkSentMessage,
} from "@/lib/email-sign-in";
import { Alert } from "@query/ui/Alert";
import { useEmailLimitDialog } from "@query/ui/EmailLimitDialog";
import {
  body,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  meta,
} from "@query/ui/classes";

/**
 * The sign-in buttons and the email-code form, the only part of the login page
 * that needs the browser. The page around it renders on the server, which also
 * sends a signed-in visitor straight on. This island only has to notice a
 * session that appears while the page is open, such as a sign-in finished in
 * another tab.
 */
export default function LoginActions({
  callbackUrl,
  discord,
  inAppBrowser,
  emailLimited = false,
}: {
  callbackUrl: string | null;
  /** Whether the server registered the Discord provider (packages/auth). */
  discord: boolean;
  inAppBrowser: boolean;
  /**
   * The mail account is out of quota, so no code can be sent. A promise when
   * the answer may come after the buttons.
   */
  emailLimited?: boolean | Promise<boolean>;
}) {
  const { status } = useSession();
  const router = useRouter();
  const [showEmailInput, setShowEmailInput] = useState(false);
  const [email, setEmail] = useState("");
  const [emailSending, setEmailSending] = useState(false);
  const [emailSent, setEmailSent] = useState(false);
  const [emailError, setEmailError] = useState("");
  const [emailNotice, setEmailNotice] = useState("");
  const emailInputRef = useRef<HTMLInputElement>(null);
  const emailLimit = useEmailLimitDialog();
  const [sawLimit, setSawLimit] = useState(false);
  const limited = emailLimited === true || sawLimit;

  // A redirect to this page, such as /docs sending a signed-out visitor here,
  // arrives with the fragment of the page it left. It goes back on the
  // destination, or sign-in would land on the top of /docs, not #api.
  const destination = () =>
    callbackUrl && !callbackUrl.includes("#")
      ? callbackUrl + window.location.hash
      : callbackUrl;

  const isRedirecting = status === "authenticated";

  useEffect(() => {
    if (typeof emailLimited === "boolean") return;
    let open = true;
    emailLimited.then(
      (yes) => {
        if (open && yes) setSawLimit(true);
      },
      () => undefined,
    );
    return () => {
      open = false;
    };
  }, [emailLimited]);

  useEffect(() => {
    // The server owns where a signed-in visitor goes (the callback, else the
    // role's home), so ask it again now that there is a session.
    if (isRedirecting) router.refresh();
  }, [isRedirecting, router]);

  const handleEmailLogin = async () => {
    // The button stays enabled, so an empty field says what is missing instead
    // of showing a greyed-out control with no reason.
    if (!email) {
      setEmailError("Enter your email address.");
      emailInputRef.current?.focus();
      return;
    }
    setEmailSending(true);
    try {
      // redirect:false resolves with a result instead of throwing, so a failed
      // send has to be read off the result or every failure looks like a send.
      const res = await signIn("nodemailer", {
        email,
        callbackUrl: destination() ?? "/dashboard",
        redirect: false,
      });

      // The club's mail account is out of quota: nothing is wrong with the
      // address, so no error under the field, just when to come back.
      if (isEmailLimited(res)) {
        setEmailSending(false);
        setSawLimit(true);
        emailLimit.show();
        return;
      }

      const problem = emailSignInProblem(res, { discord, inAppBrowser });
      if (problem) {
        setEmailSending(false);
        setEmailError(problem);
        return;
      }

      if (linkOnlySent(res)) {
        // A link went out, not a code: nothing to type on /verify.
        setEmailSending(false);
        setEmailSent(true);
        setEmailNotice(linkSentMessage(email));
        return;
      }

      setEmailSent(true);
      // The destination has to ride along to /verify. The code flow finishes on
      // that screen, not through NextAuth's own redirect, so dropping it here
      // is what sent everybody to /dashboard no matter where they came from.
      const to = destination();
      const next = to
        ? `&callbackUrl=${encodeURIComponent(to)}`
        : "";
      router.push(`/verify?email=${encodeURIComponent(email)}${next}`);
    } catch {
      setEmailSending(false);
      setEmailError("We couldn't send the code. Try again.");
    }
  };

  const handleSignIn = () => {
    signIn("google", { callbackUrl: destination() ?? "/dashboard" });
  };

  const handleDiscordSignIn = () => {
    signIn("discord", { callbackUrl: destination() ?? "/dashboard" });
  };

  const busy = emailSending || isRedirecting;

  const pausedMessage = !inAppBrowser
    ? `Email codes are paused right now. Sign in with ${discord ? "Google or Discord" : "Google"}, or try again later.`
    : discord
      ? "Email codes are paused right now. Sign in with Discord, or try again later. For Google, open this page in Safari or Chrome."
      : "Email codes are paused right now. Open this page in Safari or Chrome to sign in with Google, or try again later.";

  // Google does not run in an in-app browser, so Discord is named alone there.
  const otherMethods = !discord
    ? "Google"
    : inAppBrowser
      ? "Discord"
      : "Google or Discord";

  // Shown first in an in-app browser, where Google cannot work, and in place of
  // the "Email me a code" button once that is pressed everywhere else.
  const emailForm = (
    <div className={inAppBrowser ? undefined : "pt-3"}>
      <label htmlFor="login-email" className={fieldLabel}>
        Email
      </label>
      <div className="flex flex-col sm:flex-row gap-3">
        <input
          ref={emailInputRef}
          id="login-email"
          type="email"
          autoComplete="email"
          spellCheck={false}
          value={email}
          onChange={(e) => {
            setEmail(e.target.value);
            setEmailError("");
          }}
          onKeyDown={(e) => e.key === "Enter" && handleEmailLogin()}
          placeholder="you@school.edu"
          aria-label="Email address"
          disabled={emailSending || emailSent || isRedirecting}
          className={`min-w-0 flex-1 ${input}`}
        />
        <button
          onClick={handleEmailLogin}
          disabled={emailSending || emailSent || isRedirecting}
          className={`min-h-11 ${btnPrimary}`}
        >
          {emailSent ? "Sent" : emailSending ? "Sending…" : "Send code"}
        </button>
      </div>
      {emailError && (
        <Alert size={13} className="mt-2">
          {emailError}
        </Alert>
      )}
      {emailNotice && (
        <p role="status" className={`mt-2 ${meta}`}>
          {emailNotice}
        </p>
      )}
    </div>
  );

  return (
    <div
      role="group"
      aria-label="Sign in"
      className="w-full max-w-md lg:justify-self-end lg:border-l lg:border-[var(--border-subtle)] lg:pl-12"
    >
      {emailLimit.dialog}
      {isRedirecting && (
        <p role="status" className={`mb-5 ${body}`}>
          You&apos;re signed in. Taking you to the portal…
        </p>
      )}
      {(inAppBrowser || limited) && !isRedirecting && (
        <p
          role="note"
          className="mb-5 text-[15px] leading-relaxed text-[var(--text-primary)]"
        >
          {limited
            ? pausedMessage
            : "Google sign-in is blocked in this app's browser. Get a code by email, or open this page in Safari or Chrome."}
        </p>
      )}

      <div className="space-y-3">
        {inAppBrowser && !limited && emailForm}

        {!inAppBrowser && (
          <button
            type="button"
            onClick={handleSignIn}
            disabled={busy}
            className={`min-h-11 w-full ${showEmailInput ? btnSecondary : btnPrimary}`}
          >
            {isRedirecting ? "Signed in" : "Continue with Google"}
          </button>
        )}

        {discord && (
          <button
            type="button"
            onClick={handleDiscordSignIn}
            disabled={busy}
            className={`min-h-11 w-full ${btnSecondary}`}
          >
            <svg
              aria-hidden="true"
              viewBox="0 0 24 24"
              className="w-4 h-4 fill-current"
            >
              <path d="M20.317 4.3698a19.7913 19.7913 0 0 0-4.8851-1.5152.0741.0741 0 0 0-.0785.0371c-.211.3753-.4447.8648-.6083 1.2495-1.8447-.2762-3.68-.2762-5.4868 0-.1636-.3933-.4058-.8742-.6177-1.2495a.077.077 0 0 0-.0785-.037 19.7363 19.7363 0 0 0-4.8852 1.515.0699.0699 0 0 0-.0321.0277C.5334 9.0458-.319 13.5799.0992 18.0578a.0824.0824 0 0 0 .0312.0561c2.0528 1.5076 4.0413 2.4228 5.9929 3.0294a.0777.0777 0 0 0 .0842-.0276c.4616-.6304.8731-1.2952 1.226-1.9942a.076.076 0 0 0-.0416-.1057c-.6528-.2476-1.2743-.5495-1.8722-.8923a.077.077 0 0 1-.0076-.1277c.1258-.0943.2517-.1923.3718-.2914a.0743.0743 0 0 1 .0776-.0105c3.9278 1.7933 8.18 1.7933 12.0614 0a.0739.0739 0 0 1 .0785.0095c.1202.099.246.1981.3728.2924a.077.077 0 0 1-.0066.1276 12.2986 12.2986 0 0 1-1.873.8914.0766.0766 0 0 0-.0407.1067c.3604.698.7719 1.3628 1.225 1.9932a.076.076 0 0 0 .0842.0286c1.961-.6067 3.9495-1.5219 6.0023-3.0294a.077.077 0 0 0 .0313-.0552c.5004-5.177-.8382-9.6739-3.5485-13.6604a.061.061 0 0 0-.0312-.0286ZM8.02 15.3312c-1.1825 0-2.1569-1.0857-2.1569-2.419 0-1.3332.9555-2.4189 2.157-2.4189 1.2108 0 2.1757 1.0952 2.1568 2.419 0 1.3332-.9555 2.4189-2.1569 2.4189Zm7.9748 0c-1.1825 0-2.1569-1.0857-2.1569-2.419 0-1.3332.9554-2.4189 2.1569-2.4189 1.2108 0 2.1757 1.0952 2.1568 2.419 0 1.3332-.946 2.4189-2.1568 2.4189Z" />
            </svg>
            Continue with Discord
          </button>
        )}

        {!inAppBrowser &&
          !limited &&
          (showEmailInput ? (
            emailForm
          ) : (
            <button
              onClick={() => {
                setShowEmailInput(true);
              }}
              disabled={busy}
              className={`min-h-11 w-full ${btnSecondary}`}
            >
              Email me a code
            </button>
          ))}
      </div>

      {/* GitHub sign-in was removed. Accounts link by verified email, so the
          same address through any method reaches the same account. */}
      <p className={`mt-5 ${meta}`}>
        Used GitHub before? GitHub sign-in is gone. Sign in with{" "}
        {limited
          ? otherMethods
          : `${discord ? "Google, Discord" : "Google"} or an email code`}{" "}
        using the same email, and you&apos;ll land in the same account.
      </p>
    </div>
  );
}
