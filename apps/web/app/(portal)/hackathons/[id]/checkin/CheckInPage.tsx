"use client";

import { Suspense, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useParams, useSearchParams } from "next/navigation";
import { HackathonUnavailable } from "@/components/hackathon/HackathonUnavailable";
import { pointsLabel } from "@/components/hackathon/points/format";
import { LoadingScreen } from "@/components/portal/LoadingScreen";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { decodeHackathonParam } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { Code } from "@connectrpc/connect";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type { PointsServiceMyCheckInResponse } from "@query/contract/gen/query/v1/points_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { PointsService } from "@query/contract/gen/query/v1/points_pb";
import { btnPrimary, page, textLink } from "@query/ui/classes";

/**
 * Where an event's QR lands: /hackathons/<id>/checkin?code=XXXXXX. The code in
 * the link is submitted as soon as the hacker is signed in, so scanning the QR
 * is the whole check-in. Nobody types a code. Signed-out visitors go to sign in
 * and come back to this same URL, code included.
 */
export default function EventCodeCheckInPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <EventCodeCheckIn />
    </Suspense>
  );
}

function EventCodeCheckIn() {
  const { status: authStatus } = useSession();
  const params = useParams();
  const searchParams = useSearchParams();

  const rawId = params.id;
  const hackathonParam = decodeHackathonParam(
    Array.isArray(rawId)
      ? (rawId[0] ?? "")
      : ((rawId as string | undefined) ?? ""),
  );
  const code = searchParams.get("code")?.trim() ?? "";

  useLoginRedirect(authStatus);

  const hackathon = useQuery(
    HackathonService.method.getById,
    { id: hackathonParam },
    { enabled: authStatus === "authenticated" },
  );

  const [checkedIn, setCheckedIn] =
    useState<PointsServiceMyCheckInResponse | null>(null);

  const queryClient = useQueryClient();
  // Every read the old `points.me` router held.
  const refreshPoints = () => {
    void queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: PointsService.method.mySummary,
        cardinality: undefined,
      }),
    });
    void queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: PointsService.method.myLeaderboard,
        cardinality: undefined,
      }),
    });
    void queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: PointsService.method.myStore,
        cardinality: undefined,
      }),
    });
  };
  const checkIn = useMutation(PointsService.method.myCheckIn, {
    onSuccess: (result) => {
      setCheckedIn(result);
      refreshPoints();
    },
  });
  const { mutate: submitCode } = checkIn;

  // Once per visit. Strict Mode runs effects twice on mount, and a second
  // submit would come back as "already checked in" over the real answer.
  const submitted = useRef(false);
  const hackathonId = hackathon.data?.id;
  useEffect(() => {
    if (!hackathonId || !code || submitted.current) return;
    submitted.current = true;
    submitCode({ hackathonId, code });
  }, [hackathonId, code, submitCode]);

  // FORBIDDEN is also an event not taking check-ins yet, or one outside its
  // window, for a hacker who has arrived. Only one who has not is sent to
  // their pass.
  const refusedForbidden = checkIn.error?.code === Code.PermissionDenied;
  const arrival = useQuery(
    PointsService.method.mySummary,
    { hackathonId: hackathonId ?? "" },
    { enabled: !!hackathonId && refusedForbidden },
  );

  if (authStatus !== "authenticated" || hackathon.isLoading) {
    return <PageLoading />;
  }
  if (!hackathon.data) {
    return (
      <HackathonUnavailable
        message={hackathon.error ? errorText(hackathon.error) : undefined}
      />
    );
  }

  const pointsHref = `/hackathons/${hackathon.data.id}?tab=POINTS`;

  // Opened without a code (or with the code stripped by a QR reader): say what
  // to scan rather than calling that an error.
  if (!code && !checkedIn) {
    return (
      <main className={page}>
        <PageHeader
          title="Hackathon check-in"
          kicker={hackathon.data.name}
          dek="Scan the QR code shown at the event with your phone's camera."
        />
        <Link href={pointsHref} className={`min-h-11 ${textLink}`}>
          Your points
        </Link>
      </main>
    );
  }

  if (checkedIn) {
    return (
      <main className={page}>
        <PageHeader
          title="Hackathon check-in"
          kicker={hackathon.data.name}
          dek={`You're checked into ${checkedIn.eventName}. ${
            checkedIn.pointsAwarded > 0
              ? `${pointsLabel(checkedIn.pointsAwarded)} added to your total.`
              : "Your attendance is recorded. This event does not award points."
          }`}
        />
        <Link
          href={pointsHref}
          className={`min-h-11 w-full sm:w-auto ${btnPrimary}`}
        >
          See your points
        </Link>
      </main>
    );
  }

  // A refusal waits for the arrival lookup, so the server's text and the way
  // forward never flash before the page knows which one applies.
  if (checkIn.error && refusedForbidden && arrival.isLoading) {
    return <LoadingScreen message="Checking you in…" />;
  }

  if (checkIn.error) {
    const refusal = checkIn.error.code;
    // A hacker who has not arrived yet is sent to their pass, not told to
    // scan again.
    const notArrived =
      refusal === Code.PermissionDenied && arrival.data?.checkedIn === false;
    // The server's words are shown where they say something the hacker can
    // use (already in, not taking check-ins yet, ended). For a code it did not
    // recognise, and for the rate limit, they tell people to retype a code, so
    // the page says to scan again.
    const serverText =
      refusal === Code.AlreadyExists || refusal === Code.PermissionDenied
        ? errorText(checkIn.error)
        : "";
    return (
      <main className={page}>
        <PageHeader
          title="Hackathon check-in"
          kicker={hackathon.data.name}
          dek={
            notArrived
              ? "Check in at the door first. Event QR codes work once your pass has been scanned at check-in."
              : serverText ||
                (refusal === Code.AlreadyExists
                  ? "You're already checked in to this event."
                  : refusal === Code.ResourceExhausted
                    ? "Too many tries. Wait a minute, then scan the QR code again."
                    : "That QR code was not accepted. Scan the QR code at the event again.")
          }
        />
        {notArrived && (
          <Link
            href={`/hackathons/${hackathon.data.id}?tab=SCHEDULE`}
            className={`min-h-11 w-full sm:w-auto ${btnPrimary}`}
          >
            Show my pass
          </Link>
        )}
        {!notArrived && (
          <Link href={pointsHref} className={`min-h-11 ${textLink}`}>
            Your points
          </Link>
        )}
      </main>
    );
  }

  return <LoadingScreen message="Checking you in…" />;
}
