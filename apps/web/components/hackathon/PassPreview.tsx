import Link from "next/link";
import { QRFrame } from "@/components/portal/page/QRFrame";
import { QRCodeSVG } from "qrcode.react";

/** What the door scanner reads from a hacker's pass. The one place it is built. */
export function checkInQrValue(hackathonId: string, participantId: string) {
  return JSON.stringify({
    type: "CHECK_IN",
    hackathonId,
    participantId,
  });
}

/**
 * The check-in pass, small: the QR on its white tile with the hacker's name
 * under it, linking to the full pass. A reminder that it is ready, not the pass
 * itself; the QR and the name are all it shows.
 */
export function PassPreview({
  value,
  name,
  href,
}: {
  value: string;
  name?: string | null;
  href: string;
}) {
  return (
    <Link
      href={href}
      aria-label="Open your check-in pass"
      className="focus-visible:outline-accent mx-auto flex w-fit shrink-0 flex-col items-center gap-2 rounded-[var(--radius-sm)] focus-visible:outline-2 focus-visible:outline-offset-4 sm:mx-0"
    >
      <QRFrame size="sm" className="shrink-0">
        <QRCodeSVG
          value={value}
          size={120}
          level="M"
          fgColor="#000000"
          bgColor="#ffffff"
          className="block h-[120px] w-[120px]"
        />
      </QRFrame>
      {name && (
        <span className="max-w-[156px] truncate text-[13px] text-[var(--text-secondary)]">
          {name}
        </span>
      )}
    </Link>
  );
}
