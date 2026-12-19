"use client";

import { useState } from "react";
import { judgePassPayload } from "@/components/admin/hackathons/points/pass";
import { CheckInPass } from "@/components/portal/CheckInPass";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { QRFrame } from "@/components/portal/page/QRFrame";
import { QRCodeSVG } from "qrcode.react";

import {
  body,
  btnSecondary,
  itemTitle,
  kicker,
  object,
  status,
} from "@query/ui/classes";
import { Modal } from "@query/ui/Modal";

import type { DeskContext } from "./desk";
import { deskMeta } from "./desk";

const NOT_ON_ROSTER =
  "You are not on this hackathon's judge roster. Ask an organizer to add you as a judge, then check in at the registration desk.";

/**
 * A member judge's screen until staff have seen them at the registration desk.
 * The server refuses every grade before then; this shows why, and the pass to
 * scan. The desk polls its context, so it gives way to the desk by itself.
 */
export function JudgeCheckIn({ context }: { context: DeskContext }) {
  const passId = context.checkIn?.passId ?? null;

  return (
    <>
      <PageHeader
        back={{ href: "/judge", label: "Judging" }}
        kicker={
          context.judge ? `Judging as ${context.judge.displayName}` : undefined
        }
        title={context.hackathon?.name ?? "Judging"}
      />
      <p className={status("warning")}>
        {passId ? "Not checked in yet" : "Not on the judge list"}
      </p>
      <p role="status" className={`mt-3 max-w-2xl ${body}`}>
        {passId
          ? "Show this pass at the registration desk. This page opens the desk as soon as staff check you in, so you can leave it open."
          : NOT_ON_ROSTER}
      </p>
      {passId && context.hackathon && (
        <div className="mt-8 max-w-[272px]">
          <CheckInPass
            value={judgePassPayload(context.hackathon.id, passId)}
            label="Your judge check-in pass"
          />
        </div>
      )}
    </>
  );
}

/**
 * The same pass on the judge's home page, so it is one tap from the nav and
 * ready before they reach the desk. `hackathonName` says which hackathon it
 * is for.
 */
export function JudgePassCard({
  hackathonId,
  hackathonName,
  passId,
}: {
  hackathonId: string;
  hackathonName: string;
  passId: string;
}) {
  return (
    <section aria-labelledby="judge-pass-title">
      <p className={kicker}>{hackathonName}</p>
      <h2 id="judge-pass-title" className={`mt-1 ${itemTitle}`}>
        Show this pass at the registration desk
      </h2>
      <p className={`mt-2 max-w-xl ${body}`}>
        Staff scan it when you arrive and check you in. Until then your judging
        desk stays closed.
      </p>
      <div className="mt-6 max-w-[272px]">
        <CheckInPass
          value={judgePassPayload(hackathonId, passId)}
          label="Your judge check-in pass"
        />
      </div>
    </section>
  );
}

/**
 * The pass on a checked-in judge's desk: a thumbnail and a tap target, not a
 * second big code. Tapping opens it full screen, for staff who ask to see it
 * again (a seat swap, the lunch line). QR only; no code is printed beside it.
 */
export function JudgePassRow({
  hackathonId,
  passId,
}: {
  hackathonId: string;
  passId: string;
}) {
  const [showing, setShowing] = useState(false);
  const value = judgePassPayload(hackathonId, passId);

  return (
    <>
      <button
        type="button"
        aria-haspopup="dialog"
        aria-label="Show your check-in pass full screen"
        onClick={() => setShowing(true)}
        className={`${object} focus-visible:outline-accent flex min-h-16 w-full items-center gap-4 p-3 text-left transition-colors hover:bg-[var(--bg-secondary)] focus-visible:outline-2 focus-visible:outline-offset-2`}
      >
        <QRFrame size="sm" className="shrink-0">
          <QRCodeSVG
            value={value}
            size={40}
            level="M"
            fgColor="#000000"
            bgColor="#ffffff"
            className="block h-10 w-10"
            aria-hidden="true"
          />
        </QRFrame>
        <span className="min-w-0 flex-1">
          <span className="block text-[15px] font-semibold text-[var(--text-primary)]">
            Your check-in pass
          </span>
          <span className={`block ${deskMeta}`}>
            Checked in. Tap to show it again.
          </span>
        </span>
        <span
          aria-hidden="true"
          className="shrink-0 pr-1 text-[15px] font-semibold text-[var(--text-primary)]"
        >
          Show
        </span>
      </button>

      {showing && (
        <Modal
          onClose={() => setShowing(false)}
          maxWidth="sm"
          label="Your check-in pass"
        >
          <div className="flex flex-col items-center text-center">
            <h2 className={itemTitle}>Your check-in pass</h2>
            <p className={`mt-2 ${body}`}>Hold the screen up to the scanner.</p>
            <div className="mt-5">
              <CheckInPass value={value} label="Your judge check-in pass" />
            </div>
            <button
              type="button"
              className={`${btnSecondary} mt-6 min-h-11 w-full`}
              onClick={() => setShowing(false)}
            >
              Close
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
