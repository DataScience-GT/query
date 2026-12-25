import type { ComponentProps } from "react";

/** A rounded block one step above the page ground, with no border. */
export function RaisedCard({
  className = "",
  ...props
}: ComponentProps<"section">) {
  return (
    <section
      {...props}
      className={`rounded-[20px] bg-[var(--bg-raised)] px-5 py-[22px] md:rounded-[24px] md:p-[30px] ${className}`}
    />
  );
}
