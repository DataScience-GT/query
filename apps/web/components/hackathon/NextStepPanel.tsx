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
 * a sentence and the page's one filled button, with the check-in pass beside
 * it (under it on a phone) when there is one. A step with nothing to act on
 * (waiting on a decision, waitlisted, event over) is a status instead: no
 * button, so nothing looks clickable that is not.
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
  return (
    <section
      aria-label={passive ? "Your status" : "Next step"}
      className={`${object} p-5 sm:p-6 ${className}`}
    >
      <div className="flex flex-col gap-6 sm:flex-row sm:items-center sm:justify-between sm:gap-10">
        <div className="min-w-0 sm:max-w-lg">
          <p className={label}>{passive ? "Your status" : "Next step"}</p>
          {(passive || step.detail) && (
            <p className="mt-1 text-[17px] leading-snug font-semibold text-[var(--text-primary)]">
              {passive ? step.label : step.detail}
            </p>
          )}
          {passive && step.detail && (
            <p className={`mt-1 ${body}`}>{step.detail}</p>
          )}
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
