import { HACKLYTICS_URL } from "@query/core";

// Same instant as `registration.closes` in apps/hacklytics-2027/src/event.config.ts.
const CLOSES = Date.parse("2027-01-20T23:59:00-05:00");

export const applicationsOpen = () => Date.now() < CLOSES;

export default function DeadlineBar() {
  if (!applicationsOpen()) return null;

  return (
    <div className="bg-dsgt-teal flex min-h-11 flex-wrap items-center justify-center gap-x-2.5 px-3 text-center text-[14px] leading-6 font-medium text-[#050505] nav:min-h-[46px] nav:gap-x-7 nav:text-[15px]">
      <span className="sm:hidden">
        Hacklytics applications close January 20
      </span>
      <span className="max-sm:hidden">
        Hacklytics 2027 applications close January 20 at 11:59 PM EST
      </span>
      <a
        href={HACKLYTICS_URL}
        target="_blank"
        rel="noopener noreferrer"
        // The site's teal focus ring would vanish on the teal bar.
        className="inline-flex min-h-11 min-w-11 items-center justify-center font-bold underline underline-offset-4 focus-visible:outline-[#050505]!"
      >
        Register
      </a>
    </div>
  );
}
