import { QRCodeSVG } from "qrcode.react";

/**
 * The QR a judge or volunteer shows at the registration desk, so staff can
 * scan them in. It never changes, so a screenshot works.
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
    // Literal white: must match the QR bgColor below in both themes.
    <div
      role="img"
      aria-label={label}
      className="mx-auto w-full max-w-[272px] rounded-[var(--radius-sm)] bg-[#ffffff] p-4"
    >
      <QRCodeSVG
        value={value}
        size={240}
        level="M"
        fgColor="#000000"
        bgColor="#ffffff"
        className="block h-auto w-full"
      />
    </div>
  );
}
