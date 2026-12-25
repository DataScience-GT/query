import type { HackathonNextStep } from "@/lib/hackathon-next-step";
import type { ReactNode } from "react";
import Link from "next/link";

import { body, btnPrimary, label, object } from "@query/ui/classes";

// The Discord step is an OAuth redirect, not a page: a plain anchor.
export function StepLink({
  step,
  className,
  icon,
}: {
  step: HackathonNextStep;
  className: string;
  icon?: ReactNode;
}) {
  return step.step === "discord" ? (
    <a href={step.href} className={className}>
      {icon}
      {step.label}
    </a>
  ) : (
    <Link href={step.href} className={className}>
      {icon}
      {step.label}
    </Link>
  );
}

/**
 * The top of a registered hacker's edition page: the one thing to do next, as
 * the page's one filled button, with the check-in pass beside it (under it on
 * a phone) when there is one. With nothing to act on and no pass to hold it is
 * a plain line, or nothing where the status chip already says everything.
 */
export function NextStepPanel({
  step,
  pass,
  className = "",
}: {
  step: HackathonNextStep;
  /** The `PassPreview` for an accepted hacker. */
  pass?: ReactNode;
  className?: string;
}) {
  const passive = !!step.passive;
  const line = passive ? step.label : step.detail;
  const note = passive ? step.detail : undefined;
  if (passive && !pass) {
    const text = [line, note].filter(Boolean).join(". ");
    return text ? <p className={`${body} ${className}`}>{text}</p> : null;
  }
  return (
    <section
      aria-label={passive ? "Your status" : "Next step"}
      className={`${object} p-5 sm:p-6 ${className}`}
    >
      <div className="flex flex-col gap-6 sm:flex-row sm:items-center sm:justify-between sm:gap-10">
        <div className="min-w-0 sm:max-w-lg">
          {!passive && <p className={label}>Next step</p>}
          {line && (
            <p className="mt-1 text-[17px] leading-snug font-semibold text-[var(--text-primary)]">
              {line}
            </p>
          )}
          {note && <p className={`mt-1 ${body}`}>{note}</p>}
          {!passive && (
            <StepLink
              step={step}
              className={`mt-5 min-h-11 w-full sm:w-auto ${btnPrimary}`}
            />
          )}
        </div>
        {pass}
      </div>
    </section>
  );
}

/**
 * The same step as a full-width primary button, for a panel whose one filled
 * action is the next step. A passive step has no action, so it draws nothing.
 */
export function NextStepButton({
  step,
  className = "",
}: {
  step: HackathonNextStep;
  className?: string;
}) {
  if (step.passive) return null;
  return (
    <StepLink
      step={step}
      className={`min-h-11 w-full ${btnPrimary} ${className}`}
    />
  );
}
