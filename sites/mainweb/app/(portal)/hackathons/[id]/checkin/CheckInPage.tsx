"use client";

import { Suspense, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useParams, useSearchParams } from "next/navigation";
import { useSession } from "next-auth/react";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { decodeHackathonParam } from "@/lib/hackathon-slug";
import { LoadingScreen } from "@/components/portal/LoadingScreen";
import { HackathonUnavailable } from "@/components/hackathon/HackathonUnavailable";
import { CheckInCodeForm } from "@/components/hackathon/points/CheckInCodeForm";
import { pointsLabel } from "@/components/hackathon/points/format";
import {
  btnPrimary,
  meta,
  page,
  pageDek,
  pageTitle,
  sectionRule,
  textLink,
} from "@query/ui/classes";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { PointsService } from "@query/contract/gen/query/v1/points_pb";
import type { PointsServiceMyCheckInResponse } from "@query/contract/gen/query/v1/points_pb";
import { errorText } from "@/lib/rpc/errors";
import { Code } from "@connectrpc/connect";

/**
 * Where an event's poster QR lands: /hackathons/<id>/checkin?code=XXXXXX.
 * The code is submitted as soon as the hacker is signed in, so scanning the
 * poster is the whole check-in. Signed-out visitors go to sign in and come
 * back to this same URL, code included.
 */
export default function EventCodeCheckInPage() {
  return (
    <Suspense fallback={<LoadingScreen message="Loading check-in…" />}>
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
    Array.isArray(rawId) ? (rawId[0] ?? "") : ((rawId as string | undefined) ?? ""),
  );
  const code = searchParams.get("code")?.trim() ?? "";

  useLoginRedirect(authStatus);

  const hackathon = useQuery(
    HackathonService.method.getById,
    { id: hackathonParam },
    { enabled: authStatus === "authenticated" },
  );

  // From the poster's code, or from one typed after it was refused.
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

  // FORBIDDEN is also an event not taking codes or outside its window, for a
  // hacker who has arrived. Only one who has not is sent to their pass.
  const refusedForbidden = checkIn.error?.code === Code.PermissionDenied;
  const arrival = useQuery(
    PointsService.method.mySummary,
    { hackathonId: hackathonId ?? "" },
    { enabled: !!hackathonId && refusedForbidden },
  );

  if (authStatus !== "authenticated") {
    return <LoadingScreen message="Loading check-in…" />;
  }
  if (hackathon.isLoading) {
    return <LoadingScreen message="Loading check-in…" />;
  }
  if (!hackathon.data) {
    return (
      <HackathonUnavailable
        message={hackathon.error ? errorText(hackathon.error) : undefined}
      />
    );
  }

  const pointsHref = `/hackathons/${hackathon.data.id}?tab=POINTS`;

  // Opened without a code (or with the code stripped by a QR reader): ask for
  // it rather than calling that an error.
  if (!code && !checkedIn) {
    return (
      <main className={page}>
        <p className={meta}>{hackathon.data.name}</p>
        <h1 className={`mt-2 ${pageTitle}`}>Check in to an event</h1>
        <p className={pageDek}>
          Type the code shown on the screen or poster at the event.
        </p>
        <div className="mt-8 max-w-xl">
          <CheckInCodeForm
            hackathonId={hackathon.data.id}
            onCheckedIn={setCheckedIn}
          />
        </div>
        <div className="mt-6">
          <Link href={pointsHref} className={`min-h-11 ${textLink}`}>
            Your points
          </Link>
        </div>
      </main>
    );
  }

  if (checkedIn) {
    return (
      <main className={page}>
        <p className={meta}>{hackathon.data.name}</p>
        <h1 className={`mt-2 ${pageTitle}`}>
          You&apos;re checked into {checkedIn.eventName}
        </h1>
        <p className={pageDek}>
          {checkedIn.pointsAwarded > 0
            ? `${pointsLabel(checkedIn.pointsAwarded)} added to your total.`
            : "Your attendance is recorded. This event does not award points."}
        </p>
        <Link
          href={pointsHref}
          className={`mt-8 min-h-11 w-full sm:w-auto ${btnPrimary}`}
        >
          See your points
        </Link>
      </main>
    );
  }

  if (checkIn.error) {
    const refusal = checkIn.error.code;
    // Already in, or locked out for a minute: typing another code here does
    // not help, so the form is only offered for the other refusals. Nor for a
    // hacker who has not arrived yet, where the way forward is the pass.
    const notArrived =
      refusal === Code.PermissionDenied && arrival.data?.checkedIn === false;
    const offerForm =
      refusal !== Code.AlreadyExists &&
      refusal !== Code.ResourceExhausted &&
      !notArrived &&
      !(refusal === Code.PermissionDenied && arrival.isLoading);
    return (
      <main className={page}>
        <p className={meta}>{hackathon.data.name}</p>
        <h1 className={`mt-2 ${pageTitle}`}>
          {refusal === Code.AlreadyExists
            ? "Already checked in"
            : refusal === Code.ResourceExhausted
              ? "Too many tries"
              : notArrived
                ? "Check in at the door first"
                : "Not checked in"}
        </h1>
        <p className={pageDek}>
          {notArrived
            ? "Event codes work once your pass has been scanned at check-in."
            : (checkIn.error ? errorText(checkIn.error) : "") ||
              "The check-in did not go through. Type the code from the screen below."}
        </p>
        {offerForm && (
          <section className={`mt-10 max-w-xl ${sectionRule}`}>
            <CheckInCodeForm
              hackathonId={hackathon.data.id}
              onCheckedIn={setCheckedIn}
            />
          </section>
        )}
        {notArrived && (
          <Link
            href={`/hackathons/${hackathon.data.id}?tab=SCHEDULE`}
            className={`mt-8 min-h-11 w-full sm:w-auto ${btnPrimary}`}
          >
            Show my pass
          </Link>
        )}
        {!notArrived && (
          <div className="mt-6">
            <Link href={pointsHref} className={`min-h-11 ${textLink}`}>
              Your points
            </Link>
          </div>
        )}
      </main>
    );
  }

  return <LoadingScreen message="Checking you in…" />;
}
