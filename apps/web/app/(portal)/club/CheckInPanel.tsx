"use client";

import { useState } from "react";
import { cardTitle } from "@/components/portal/ClubHeader";
import { useEventCheckIn } from "@/components/portal/EventCheckIn";
import { MemberPassCard } from "@/components/portal/MemberPassCard";
import { QrCode, ScanLine } from "lucide-react";

import { pillPrimary, pillQuiet } from "@query/ui/classes";

/**
 * Club check-in, anchored at /club#checkin. QR only. Check-in is the job at the
 * door: with a pass to show, "Show pass" is the teal button and "Scan code"
 * sits under it; with no pass, scanning is the only way in and it takes the
 * teal. A card from `lg`, bare buttons below. A hackathon QR is refused by the
 * scanner.
 */
export function CheckInPanel({ hasPass }: { hasPass: boolean }) {
  const checkIn = useEventCheckIn();
  const [showPass, setShowPass] = useState(false);

  return (
    <section
      id="checkin"
      aria-labelledby="checkin-title"
      className="-mt-4 scroll-mt-6 lg:col-start-2 lg:row-start-1 lg:mt-0 lg:rounded-[24px] lg:bg-[var(--bg-raised)] lg:p-[30px]"
    >
      {checkIn.modals}
      {showPass && <MemberPassCard onClose={() => setShowPass(false)} />}

      <h2 id="checkin-title" className={`sr-only lg:not-sr-only ${cardTitle}`}>
        Check in
      </h2>
      <div className="flex flex-col gap-2.5 lg:mt-5">
        {hasPass && (
          <button
            type="button"
            onClick={() => setShowPass(true)}
            className={`h-[58px] w-full ${pillPrimary}`}
          >
            <QrCode aria-hidden="true" strokeWidth={1.8} className="h-6 w-6" />
            Show pass
          </button>
        )}
        <button
          type="button"
          onClick={checkIn.openScanner}
          disabled={checkIn.scannerOpen}
          className={`h-[58px] w-full ${hasPass ? pillQuiet : pillPrimary}`}
        >
          <ScanLine aria-hidden="true" strokeWidth={1.8} className="h-6 w-6" />
          Scan code
        </button>
      </div>
    </section>
  );
}
