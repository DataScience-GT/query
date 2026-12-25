/**
 * The Hacklytics globe. Server-safe and decorative; size and place it with
 * `className` (the design draws it 560px wide on a desktop, 320px on a phone).
 */
export function Globe({
  className = "",
  sizes = "(min-width: 48rem) 560px, 320px",
}: {
  className?: string;
  sizes?: string;
}) {
  return (
    <img
      src="/hero-globe-807.webp"
      srcSet="/hero-globe-480.webp 480w, /hero-globe-807.webp 807w"
      sizes={sizes}
      width={807}
      height={705}
      alt=""
      aria-hidden="true"
      decoding="async"
      className={`pointer-events-none h-auto ${className}`}
    />
  );
}
