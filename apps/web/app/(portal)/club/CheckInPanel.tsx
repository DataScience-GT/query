"use client";

import { useState } from "react";
import { useEventCheckIn } from "@/components/portal/EventCheckIn";
import { MemberPassCard } from "@/components/portal/MemberPassCard";
import { Panel } from "@/components/portal/page/Panel";
import { IdCard, ScanLine } from "lucide-react";

import { btnPrimary, btnSecondary } from "@query/ui/classes";

/**
 * Club check-in, anchored at /club#checkin. QR only. Check-in is the job at the
 * door, so it is the strongest thing in the panel: when there is a pass to show,
 * "Show my pass" is the teal button and "Scan event code" sits beside it; with
 * no pass, scanning is the only way in and it takes the teal. On a phone the
 * buttons stack at full width and 48px tall. A hackathon QR is refused by the
 * scanner.
 */
export function CheckInPanel({ hasPass }: { hasPass: boolean }) {
  const checkIn = useEventCheckIn();
  const [showPass, setShowPass] = useState(false);

  const scanButton = (
    <button
      type="button"
      onClick={checkIn.openScanner}
      disabled={checkIn.scannerOpen}
      className={`h-12 w-full ${hasPass ? btnSecondary : `${btnPrimary} sm:w-auto sm:px-8`}`}
    >
      <ScanLine aria-hidden="true" strokeWidth={1.75} className="h-4 w-4" />
      Scan event code
    </button>
  );

  return (
    <Panel id="checkin" title="Check in">
      {checkIn.modals}
      {showPass && <MemberPassCard onClose={() => setShowPass(false)} />}

      {hasPass ? (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <button
            type="button"
            onClick={() => setShowPass(true)}
            className={`h-12 w-full ${btnPrimary}`}
          >
            <IdCard aria-hidden="true" strokeWidth={1.75} className="h-4 w-4" />
            Show my pass
          </button>
          {scanButton}
        </div>
      ) : (
        scanButton
      )}
    </Panel>
  );
}
