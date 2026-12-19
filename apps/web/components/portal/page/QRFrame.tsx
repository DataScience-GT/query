import type { ReactNode } from "react";

const PADDING = {
  sm: "p-3",
  md: "p-4",
  // A projected code scales with the screen, so its quiet zone does too.
  lg: "p-[clamp(0.75rem,1.5vw,1.5rem)]",
} as const;

/**
 * The white tile every QR code sits on. Literal white, in both themes: a code
 * on a dark ground does not scan. Pass the `QRCodeSVG` as the child with
 * `fgColor="#000000"` and `bgColor="#ffffff"`. `size` is the quiet zone around
 * the code, not the code's own size. The tile hugs the code; `fit={false}` lets
 * it fill its parent instead (pair it with `max-w-*`). `className` is for
 * layout (`mx-auto`, `shrink-0`).
 */
export function QRFrame({
  children,
  size = "md",
  fit = true,
  className = "",
}: {
  children: ReactNode;
  size?: keyof typeof PADDING;
  fit?: boolean;
  className?: string;
}) {
  return (
    <div
      className={`${fit ? "w-fit " : ""}rounded-[var(--radius-sm)] bg-[#ffffff] ${PADDING[size]} ${className}`}
    >
      {children}
    </div>
  );
}
