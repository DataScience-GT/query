import type { ReactNode } from "react";
import type { StaticImageData } from "next/image";
import DeadlineBar from "@/components/DeadlineBar";
import Footer from "@/components/Footer";
import Navbar from "@/components/Navbar";
import Photo from "@/components/Photo";

interface PublicPageProps {
  title: string;
  lede?: ReactNode;
  /** A link or button under the lede. */
  action?: ReactNode;
  /** `className` is for object-position and height overrides. */
  photo?: { src: StaticImageData; alt: string; className?: string };
  children: ReactNode;
}

// At each point of the curve: the height of the teal band's top edge, in the
// band's own units (1280 by 120), and how far above it the highest contour runs.
const EDGE = [
  [85, 48],
  [92, 54],
  [78, 62],
  [52, 90],
  [14, 230],
  [32, 383],
] as const;

/** The line `rise` of the way from the teal band's top to the highest contour. */
const contour = (rise: number) => {
  const [a, b, c, d, e, f] = EDGE.map(([top, most]) =>
    (top - rise * most).toFixed(1),
  );
  return `M0 ${a}C200 ${b} 360 ${c} 560 ${d}S900 ${e} 1280 ${f}`;
};
const contours = (fan: number) =>
  Array.from({ length: 16 }, (_, i) => contour((fan * i) / 15));
const TEAL_TOP = contour(0);

// Phones get a shorter fan, which stays clear of the text above.
const FANS = [
  { show: "nav:hidden", lines: contours(0.3) },
  { show: "max-nav:hidden", lines: contours(1) },
];

function Contours() {
  return FANS.map(({ show, lines }) => (
    <g
      key={show}
      className={show}
      fill="none"
      stroke="#00A8A8"
      strokeWidth="1.4"
    >
      {lines.map((d, i) => (
        <path
          key={d}
          d={d}
          opacity={0.75 - i * 0.042}
          vectorEffect="non-scaling-stroke"
        />
      ))}
    </g>
  ));
}

/** A photo under a teal wave. */
function PhotoBand({
  src,
  alt,
  className = "",
}: NonNullable<PublicPageProps["photo"]>) {
  return (
    <div className="relative -mt-[30px] flow-root">
      <Photo
        src={src}
        alt={alt}
        className={`block h-[280px] w-full object-cover sm:h-[360px] nav:h-[480px] ${className}`}
        sizes="100vw"
        placeholder="blur"
      />
      {/* One drawing for the lines and the band, so they meet at every width. */}
      <svg
        aria-hidden="true"
        viewBox="0 0 1280 120"
        preserveAspectRatio="none"
        className="absolute inset-x-0 top-0 h-[70px] w-full overflow-visible sm:h-[90px] nav:h-[120px]"
      >
        {/* Hides the photo above the band. */}
        <path
          fill="#050505"
          d="M0 -1H1280V86C880 40 700 60 520 86C340 112 160 118 0 99Z"
        />
        <Contours />
        <path
          fill="#00A8A8"
          d={`${TEAL_TOP}V87C880 41 700 61 520 87C340 113 160 119 0 100Z`}
        />
      </svg>
    </div>
  );
}

/**
 * The frame every public page shares: deadline bar, nav, title over the contour
 * lines, an optional photo, the sections, and the footer.
 */
export default function PublicPage({
  title,
  lede,
  action,
  photo,
  children,
}: PublicPageProps) {
  return (
    <div className="selection:bg-dsgt-teal/30 relative min-h-screen overflow-x-clip bg-[#050505] font-sans text-neutral-400">
      <DeadlineBar />
      <Navbar />
      <main>
        <header
          className={`relative -mt-[68px] pt-[104px] nav:-mt-[92px] nav:min-h-[470px] nav:pt-[158px] ${
            photo ? "pb-20 nav:pb-6" : "pb-28 nav:pb-24"
          }`}
        >
          {/* With no photo to meet, the lines end 24px above the content. */}
          {!photo && (
            <svg
              aria-hidden="true"
              viewBox="0 0 1280 88"
              preserveAspectRatio="none"
              className="absolute inset-x-0 bottom-6 h-[51px] w-full overflow-visible sm:h-[66px] nav:h-[88px]"
            >
              <Contours />
            </svg>
          )}
          <div className="relative z-10 mx-auto max-w-7xl px-5 sm:px-8 nav:px-12">
            {/* No kerning: at this weight it runs r into y. */}
            <h1 className="text-[clamp(4rem,11.25vw,9rem)] leading-[0.88] font-black tracking-[-0.04em] text-balance text-white [font-kerning:none]">
              {title}
            </h1>
            {lede && (
              <p className="mt-6 max-w-[560px] text-[17px] leading-normal text-neutral-300 nav:text-[19px]">
                {lede}
              </p>
            )}
            {action && <div className="mt-[22px]">{action}</div>}
          </div>
        </header>
        {photo && <PhotoBand {...photo} />}
        {children}
      </main>
      <Footer />
    </div>
  );
}
