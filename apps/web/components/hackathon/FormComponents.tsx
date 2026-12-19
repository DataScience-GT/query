"use client";

import type { ReactNode } from "react";
import { StickyActions } from "@/components/portal/StickyActions";
import { AlertCircle } from "lucide-react";

import { Alert } from "@query/ui/Alert";
import { btnPrimary, btnSecondary, itemTitle } from "@query/ui/classes";

export function StepContainer({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) {
  return (
    <div className="space-y-5">
      <h4 className={itemTitle}>{title}</h4>
      {children}
    </div>
  );
}

export function FormErrorAlert({ message }: { message: string }) {
  if (!message) return null;
  return (
    <Alert rule className="mt-6 flex items-start gap-2.5 py-1">
      <AlertCircle
        size={16}
        strokeWidth={1.75}
        className="mt-0.5 shrink-0 text-[var(--danger)]"
        aria-hidden="true"
      />
      {message}
    </Alert>
  );
}

interface FormNavigationProps {
  step: number;
  totalSteps: number;
  onBack: () => void;
  onNext: () => void;
  onSubmit: () => void;
  onCancel: () => void;
  isSubmitting: boolean;
  /** The last step's button, when it does not submit a new application. */
  submitLabel?: string;
}

export function FormNavigation({
  step,
  totalSteps,
  onBack,
  onNext,
  onSubmit,
  onCancel,
  isSubmitting,
  submitLabel = "Submit application",
}: FormNavigationProps) {
  const isLastStep = step >= totalSteps - 1;
  // On a phone the row sticks to the bottom of the screen, so Continue is one
  // thumb press away however long the step is. It must be a direct child of
  // the form's tall container to have room to stick.
  return (
    <StickyActions className="mt-8">
      {step > 0 && (
        <button
          onClick={onBack}
          type="button"
          className={`${btnSecondary} min-h-11 shrink-0`}
        >
          Back
        </button>
      )}
      {!isLastStep ? (
        <button
          onClick={onNext}
          type="button"
          className={`${btnPrimary} min-h-11 flex-1 md:flex-none`}
        >
          Continue
        </button>
      ) : (
        <button
          onClick={onSubmit}
          type="button"
          disabled={isSubmitting}
          className={`${btnPrimary} min-h-11 flex-1 md:flex-none`}
        >
          {isSubmitting ? "Submitting…" : submitLabel}
        </button>
      )}
      <button
        onClick={onCancel}
        type="button"
        className="min-h-11 shrink-0 px-2 text-sm font-semibold text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)] md:ml-auto"
      >
        Cancel
      </button>
    </StickyActions>
  );
}
