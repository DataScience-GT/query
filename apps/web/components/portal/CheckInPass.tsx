import { QRFrame } from "@/components/portal/page/QRFrame";
import { QRCodeSVG } from "qrcode.react";

/**
 * The QR a judge or volunteer shows at the registration desk, so staff can
 * scan them in. It never changes, so a screenshot works. QR only: no code is
 * printed beside it.
 */
export function CheckInPass({
  value,
  label,
}: {
  value: string;
  /** What the code is, for a screen reader. */
  label: string;
}) {
  return (
    <div role="img" aria-label={label} className="w-fit max-w-full">
      <QRFrame>
        <QRCodeSVG
          value={value}
          size={240}
          level="M"
          fgColor="#000000"
          bgColor="#ffffff"
          className="block h-auto max-w-full"
        />
      </QRFrame>
    </div>
  );
}
