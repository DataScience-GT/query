"use client";

import type { VolunteerStatus } from "@/lib/db-constants";
import { useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { DiscordCard } from "@/components/hackathon/DiscordCard";
import { HackathonUnavailable } from "@/components/hackathon/HackathonUnavailable";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { VolunteerForm } from "@/components/volunteer/VolunteerForm";
import { VolunteerStatusView } from "@/components/volunteer/VolunteerStatusView";
import { VOLUNTEER_STATUSES } from "@/lib/db-constants";
import { decodeHackathonParam, isHacklyticsName } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { volunteerAnswers } from "@/lib/volunteer-answers";
import { volunteerVenue } from "@/lib/volunteer-venue";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import type { VolunteerServiceOwnApplication } from "@query/contract/gen/query/v1/volunteer_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { VolunteerService } from "@query/contract/gen/query/v1/volunteer_pb";
import { CONTACT_EMAIL } from "@query/core";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnSecondary,
  itemTitle,
  page,
  sectionRule,
  textLink,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";

const HACKLYTICS_CONTACT = "hello@hacklytics.io";

const isStatus = (value: string): value is VolunteerStatus =>
  (VOLUNTEER_STATUSES as readonly string[]).includes(value);

/**
 * The application as the status view reads it. Go sends one flat answers
 * message for every mode; `volunteerAnswers` turns it into the shared union,
 * and an application whose answers do not fit it reads as none.
 */
function ownApplication(application: VolunteerServiceOwnApplication) {
  const { status } = application;
  const answers = application.answers && volunteerAnswers(application.answers);
  if (!answers || !isStatus(status)) return undefined;
  return {
    id: application.id,
    status,
    answers,
    checkedInAt: application.checkedInAt
      ? toDate(application.checkedInAt)
      : null,
  };
}

/**
 * Apply to volunteer at one edition, and follow the application afterwards.
 * Volunteers run the weekend; judging is a different application, and the
 * header says so up front.
 */
export default function VolunteerPage() {
  const params = useParams<{ id: string }>();
  const router = useRouter();
  const queryClient = useQueryClient();
  const param = decodeHackathonParam(params?.id ?? "");

  const hackathonQuery = useQuery(HackathonService.method.getById, {
    id: param,
  });
  const hackathon = hackathonQuery.data;
  const mine = useQuery(
    VolunteerService.method.myApplication,
    { hackathonId: hackathon?.id ?? "" },
    {
      enabled: !!hackathon,
      // An approved volunteer is waiting on the desk scan; re-read so the pass
      // flips to checked in without a reload.
      refetchInterval: (query) => {
        const mine = query.state.data?.application;
        return mine?.status === "approved" && !mine.checkedInAt
          ? 30_000
          : false;
      },
    },
  );

  // "form" while someone applies, corrects, or applies again; the status
  // otherwise. An application that does not exist yet shows the form without
  // being asked to.
  const [formOpen, setFormOpen] = useState(false);
  const [error, setError] = useState("");

  const withdraw = useMutation(VolunteerService.method.withdraw, {
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: VolunteerService.method.myApplication,
          cardinality: undefined,
        }),
      }),
    onError: (e) =>
      setError(errorText(e) || "That didn't go through. Try again."),
  });

  if (hackathonQuery.isLoading || (!!hackathon && mine.isLoading)) {
    return <PageLoading />;
  }
  if (hackathonQuery.error || !hackathon?.startDate) {
    return (
      <HackathonUnavailable
        message={
          hackathonQuery.error ? errorText(hackathonQuery.error) : undefined
        }
      />
    );
  }
  if (mine.error || !mine.data) {
    return (
      <main className={page}>
        <PageHeader
          title="Volunteer"
          kicker="Your application didn't load"
          dek={
            (mine.error ? errorText(mine.error) : "") ||
            "Something went wrong reading it."
          }
        />
        <button
          type="button"
          onClick={() => void mine.refetch()}
          className={`${btnSecondary} min-h-11`}
        >
          Try again
        </button>
      </main>
    );
  }

  const { accepting, canEdit } = mine.data;
  const application =
    mine.data.application && ownApplication(mine.data.application);
  const event = { ...hackathon, startDate: toDate(hackathon.startDate) };
  const bloom = isHacklyticsName(hackathon.name);
  const brand = bloom ? "Hacklytics" : hackathon.name;
  const venue = volunteerVenue(hackathon);
  const eventHref = `/hackathons/${param}`;
  const contactEmail = bloom ? HACKLYTICS_CONTACT : CONTACT_EMAIL;
  const judgeHref = `/judge/register?hackathonId=${hackathon.id}`;

  const showForm = formOpen || (!application && accepting);

  return (
    <main className={page}>
      <PageHeader
        back={{ href: eventHref, label: hackathon.name }}
        kicker={brand}
        title="Volunteer"
        dek={
          <>
            Help in person at {venue} (check-in, meals, rooms, help for hackers)
            or as an online mentor answering hackers&apos; questions. You
            don&apos;t judge projects.{" "}
            {hackathon.judgeApplicationsClosed ? (
              "Judge applications are closed. We already have the maximum number of judges."
            ) : (
              <Link href={judgeHref} className={textLink}>
                Looking to judge instead?
              </Link>
            )}
          </>
        }
      />

      {error && (
        <Alert rule className="mb-8 max-w-3xl">
          {error}
        </Alert>
      )}

      {showForm ? (
        <VolunteerForm
          hackathon={event}
          saved={application?.answers}
          editing={application?.status === "pending"}
          onDone={() => setFormOpen(false)}
          onCancel={() =>
            application ? setFormOpen(false) : router.push(eventHref)
          }
        />
      ) : application ? (
        <VolunteerStatusView
          hackathon={event}
          application={application}
          accepting={accepting}
          canEdit={canEdit}
          eventHref={eventHref}
          discordCard={<DiscordCard hackathonId={hackathon.id} />}
          contactEmail={contactEmail}
          busy={withdraw.isPending}
          onEdit={() => {
            setError("");
            setFormOpen(true);
          }}
          onApplyAgain={() => {
            setError("");
            setFormOpen(true);
          }}
          onWithdraw={async () => {
            setError("");
            const ok = await confirmDialog({
              title: "Withdraw your application?",
              body: "Organizers will stop counting on you. If applications are still open, you can apply again.",
              confirmLabel: "Withdraw",
              tone: "danger",
            });
            if (ok) withdraw.mutate({ hackathonId: hackathon.id });
          }}
        />
      ) : (
        <section className={`max-w-3xl ${sectionRule}`}>
          <h2 className={itemTitle}>Applications are closed</h2>
          <p className={`mt-2 max-w-xl ${body}`}>
            Volunteer applications closed when the event started. Questions?
            Email{" "}
            <a href={`mailto:${contactEmail}`} className={textLink}>
              {contactEmail}
            </a>
            .
          </p>
        </section>
      )}
    </main>
  );
}
