import type { VolunteerAnswers, VolunteerStatus } from "@/lib/db-constants";
import type { ReactNode } from "react";
import Link from "next/link";
import { volunteerPassPayload } from "@/components/admin/hackathons/points/pass";
import { CheckInPass } from "@/components/portal/CheckInPass";
import { isInPerson } from "@/lib/db-constants";
import { isHacklyticsName } from "@/lib/hackathon-slug";

import type { Tone } from "@query/ui/classes";
import {
  body,
  btnPrimary,
  btnSecondary,
  itemTitle,
  sectionRule,
  status,
  textLink,
} from "@query/ui/classes";

import { VolunteerSummary } from "./VolunteerSummary";

type Props = {
  hackathon: { id: string; name: string; startDate: Date | string };
  application: {
    id: string;
    status: VolunteerStatus;
    /** Null for someone added at the desk, who was asked nothing. */
    answers: VolunteerAnswers | null;
    /** When organizers checked them in at the registration desk, or null. */
    checkedInAt: Date | null;
  };
  /** Whether the edition still takes new applications (for applying again). */
  accepting: boolean;
  /** Whether a pending application can still be corrected. */
  canEdit: boolean;
  /** The event page. */
  eventHref: string;
  /** The Discord step, shown to an approved volunteer. */
  discordCard?: ReactNode;
  contactEmail: string;
  busy: boolean;
  onEdit: () => void;
  onWithdraw: () => void;
  onApplyAgain: () => void;
};

const BADGE: Record<VolunteerStatus, { tone: Tone; label: string }> = {
  pending: { tone: "warning", label: "Pending" },
  approved: { tone: "success", label: "Confirmed" },
  declined: { tone: "neutral", label: "Not placed" },
  withdrawn: { tone: "neutral", label: "Withdrawn" },
};

/** Where an application stands, and what the person can do about it. */
export function VolunteerStatusView({
  hackathon,
  application,
  accepting,
  canEdit,
  eventHref,
  discordCard,
  contactEmail,
  busy,
  onEdit,
  onWithdraw,
  onApplyAgain,
}: Props) {
  const { status: current, answers } = application;
  const badge = BADGE[current] ?? { ...BADGE.withdrawn, label: current };
  const discord = isHacklyticsName(hackathon.name)
    ? "the Hacklytics Discord"
    : "the event Discord";
  const contact = (
    <a href={`mailto:${contactEmail}`} className={textLink}>
      {contactEmail}
    </a>
  );

  return (
    <section className={`max-w-3xl ${sectionRule}`}>
      <p className={status(badge.tone)}>{badge.label}</p>

      {current === "pending" && (
        <>
          <p className={`mt-3 max-w-xl ${body}`}>
            We email you when it&apos;s decided.
          </p>
          {!canEdit && <p className={`mt-2 ${body}`}>Editing is closed.</p>}
        </>
      )}

      {current === "approved" && (
        <>
          <p className={`mt-3 max-w-xl ${body}`}>
            Join {discord}. Required for volunteers.
          </p>
          <p className={`mt-2 ${body}`}>Plans changed? Withdraw.</p>
          {/* The desk only adds people in person. */}
          {(!answers || isInPerson(answers)) && (
            <div className="mt-6 max-w-md">
              {application.checkedInAt ? (
                <p className={status("success")}>Checked in</p>
              ) : (
                <>
                  <h3 className={itemTitle}>Not checked in</h3>
                  <p className={`mt-2 ${body}`}>
                    Show this pass at the registration desk.
                  </p>
                  <div className="mt-4">
                    <CheckInPass
                      value={volunteerPassPayload(hackathon.id, application.id)}
                      label="Your volunteer check-in pass"
                    />
                  </div>
                </>
              )}
            </div>
          )}
          {discordCard && (
            <div className="mt-6 hidden has-[>div>*]:block">{discordCard}</div>
          )}
          <Link href={eventHref} className={`mt-6 ${btnSecondary} min-h-11`}>
            Event page
          </Link>
        </>
      )}

      {current === "declined" && (
        <p className={`mt-3 max-w-xl ${body}`}>Questions? Email {contact}.</p>
      )}

      {current === "withdrawn" && !accepting && (
        <p className={`mt-3 max-w-xl ${body}`}>
          Applications closed. Questions? Email {contact}.
        </p>
      )}

      {current !== "declined" && answers && (
        <div className="mt-8">
          <VolunteerSummary answers={answers} startDate={hackathon.startDate} />
        </div>
      )}

      <div className="mt-8 flex flex-wrap gap-3">
        {current === "pending" && canEdit && (
          <button
            type="button"
            onClick={onEdit}
            disabled={busy}
            className={`${btnSecondary} min-h-11`}
          >
            Edit answers
          </button>
        )}
        {(current === "pending" || current === "approved") && (
          <button
            type="button"
            onClick={onWithdraw}
            disabled={busy}
            className={`${btnSecondary} min-h-11`}
          >
            {busy ? "Withdrawing…" : "Withdraw"}
          </button>
        )}
        {current === "withdrawn" && accepting && (
          <button
            type="button"
            onClick={onApplyAgain}
            className={`${btnPrimary} min-h-11`}
          >
            Apply again
          </button>
        )}
      </div>
    </section>
  );
}
