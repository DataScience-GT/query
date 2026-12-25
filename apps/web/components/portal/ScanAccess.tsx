"use client";

import { useEffect } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { LoadingScreen } from "@/components/portal/LoadingScreen";
import { loginHref } from "@/lib/safe-callback";
import { canViewAdmin, usePortalContext } from "@/lib/use-portal-context";
import { useSession } from "next-auth/react";

import { body, sectionTitle, textLink } from "@query/ui/classes";

/**
 * Volunteers are not admins, so both check-in desks live outside /admin.
 * Club scanning and hackathon scanning are separate pages — mixing them on
 * one screen put club meetings inside the hackathon desk.
 *
 * The hackathon desk is for anyone on event staff. The club door (`club`) is
 * for club admins only: the server refuses a volunteer there, so the page says
 * so instead of showing a scanner whose every scan fails.
 */
export function ScanAccess({
  children,
  club = false,
}: {
  children: React.ReactNode;
  club?: boolean;
}) {
  const { status } = useSession();
  const router = useRouter();
  const { data: portalContext, isLoading } = usePortalContext();

  useEffect(() => {
    if (status === "unauthenticated") router.push(loginHref());
  }, [status, router]);

  if (status === "loading" || isLoading) {
    return <LoadingScreen message="Checking access…" />;
  }

  if (status === "unauthenticated") {
    // The effect above navigates; pushing during render fired it repeatedly.
    return null;
  }

  if (club && !canViewAdmin(portalContext)) {
    return (
      <div className="flex min-h-[calc(100dvh-var(--portal-header,0px)-var(--portal-tabbar,0px))] items-center justify-center px-5 py-10">
        <div className="w-full max-w-md">
          <h1 className={sectionTitle}>Club admins only</h1>
          <p className={`${body} mt-3`}>
            The club door is for club admins. Hackathon check-in is on the
            Check-in desk.
          </p>
          {portalContext?.isScanner ? (
            <Link href="/scan" className={`${textLink} mt-6 min-h-11`}>
              Open the Check-in desk
            </Link>
          ) : (
            <Link href="/dashboard" className={`${textLink} mt-6 min-h-11`}>
              Back to dashboard
            </Link>
          )}
        </div>
      </div>
    );
  }

  if (!club && !portalContext?.isScanner) {
    return (
      <div className="flex min-h-[calc(100dvh-var(--portal-header,0px)-var(--portal-tabbar,0px))] items-center justify-center px-5 py-10">
        <div className="w-full max-w-md">
          <h1 className={sectionTitle}>You&apos;re not on event staff</h1>
          <p className={`${body} mt-3`}>
            This is the event check-in desk. Ask an organizer to add you as
            event staff.
          </p>
          <Link href="/dashboard" className={`${textLink} mt-6`}>
            Back to dashboard
          </Link>
        </div>
      </div>
    );
  }

  return <>{children}</>;
}
