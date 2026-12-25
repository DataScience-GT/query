import type { ReactNode } from "react";
import Link from "next/link";
import { formatDateRange } from "@/components/hackathon/date-range";
import { ClubWave } from "@/components/portal/page/ClubWave";
import { FlowerBed } from "@/components/portal/page/FlowerBed";
import { Globe } from "@/components/portal/page/Globe";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { RaisedCard } from "@/components/portal/page/RaisedCard";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { monthDay } from "@/lib/venue-time";

import { page, pillPrimary } from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

import type { HomeEdition } from "./HackathonHome";
import { offeredEditions } from "./HackathonHome";
import { JoinClubButton } from "./JoinClubButton";

const action = `${pillPrimary} relative z-10 mt-auto w-full md:min-h-16 md:w-fit md:px-8 md:text-[19px]`;

const cardHead =
  "relative z-10 text-5xl leading-[0.88] font-extrabold tracking-[-0.042em] text-[var(--text-primary)] md:text-[76px]";

/**
 * Home for somebody with neither side yet: join the club, or register for a
 * hackathon. The menu holds only Home until they do one.
 */
export function JoinHome({
  editions,
  loading,
  now,
}: {
  editions: HomeEdition[];
  /** The list of editions is still being read. */
  loading?: boolean;
  now: Date;
}) {
  const offered = offeredEditions(editions, now);

  return (
    <main className={page}>
      <PageHeader title="Join" />
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2 md:gap-5">
        <RaisedCard className="relative isolate flex min-h-52 flex-col items-start gap-4 overflow-hidden md:min-h-[480px] md:!p-9">
          <h2 className={cardHead}>The club</h2>
          <p className="relative z-10 text-[var(--text-secondary)] md:text-lg">
            Free membership
          </p>
          <JoinClubButton label="Join the club" className={action} />
          <ClubWave crop="card" />
        </RaisedCard>

        {loading ? (
          <Skeleton className="min-h-[370px] w-full rounded-[var(--radius-md)] md:min-h-[480px]" />
        ) : (
          offered.length === 0 && (
            <Card title="Hackathons">
              <Link href="/hackathons" className={action}>
                All hackathons
              </Link>
            </Card>
          )
        )}
        {offered.map((edition) => (
          <Card key={edition.id} title={edition.name}>
            <div className="relative z-10 text-[var(--text-secondary)] md:text-lg">
              {edition.startDate && edition.endDate && (
                <p>{formatDateRange(edition.startDate, edition.endDate)}</p>
              )}
              {edition.status === "announced" ? (
                <p>Opens soon</p>
              ) : (
                edition.registrationDeadline && (
                  <p>
                    Applications close {monthDay(edition.registrationDeadline)}
                  </p>
                )
              )}
            </div>
            <Link
              href={`/hackathons/${hackathonSlug(edition.name)}`}
              className={action}
            >
              {edition.status === "announced"
                ? "Join interest list"
                : "Register"}
            </Link>
          </Card>
        ))}
      </div>
    </main>
  );
}

/** A hackathon's card, in the Hacklytics look, on a bed of flowers. */
function Card({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) {
  return (
    <RaisedCard className="portal-bloom relative isolate flex min-h-[370px] flex-col items-start gap-4 overflow-hidden !bg-[var(--bg-primary)] !pb-28 md:min-h-[480px] md:!px-9 md:!pt-9">
      <h2 className="portal-pixel relative z-10 text-[40px] [overflow-wrap:anywhere] md:text-[64px]">
        {title}
      </h2>
      {children}
      <Globe
        sizes="280px"
        className="absolute -right-6 bottom-3 hidden w-[280px] lg:block"
      />
      <FlowerBed variant="card" className="absolute inset-x-0 bottom-0" />
    </RaisedCard>
  );
}
