"use client";

import { useEffect, useState } from "react";
import dynamic from "next/dynamic";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { DialogLoading } from "@/components/portal/DialogLoading";
import { EventAttendancePanel } from "@/components/portal/EventAttendanceModal";
import { useEventQR } from "@/components/portal/EventQR";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { termLabel } from "@/lib/public-events";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import {
  canViewAdmin,
  READ_ONLY_TITLE,
  usePortalContext,
  useReadOnly,
} from "@/lib/use-portal-context";
import { eventWhen, longDate, venueDayNumber } from "@/lib/venue-time";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type { ClubEventServiceEvent } from "@query/contract/gen/query/v1/club_event_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { SemesterService } from "@query/contract/gen/query/v1/semester_pb";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  body,
  btnPrimary,
  btnSecondary,
  chip,
  itemTitle,
  label,
  meta,
  object,
  table,
  tableRow,
  tableWrap,
  td,
  textLink,
  th,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

import type { ClubEvent, EventFilter } from "./club-events";
import type { EventHandlers } from "./ClubEventActions";
import {
  checkInStatus,
  defaultFilter,
  featuredEvent,
  filterEvents,
  orderEvents,
} from "./club-events";
import {
  CheckInStatusLabel,
  EventActionButtons,
  eventHref,
} from "./ClubEventActions";
import { useNow } from "./use-now";

// The message has absent fields where this page (and the QR modal) read null.
const toEvent = (e: ClubEventServiceEvent): ClubEvent => ({
  id: e.id,
  title: e.title,
  description: e.description ?? null,
  location: e.location ?? null,
  eventDate: e.eventDate ? toDate(e.eventDate) : null,
  qrCode: e.qrCode,
  checkInEnabled: e.checkInEnabled,
  currentCheckIns: e.currentCheckIns ?? 0,
  maxCheckIns: e.maxCheckIns ?? null,
});

/** How long before a semester starts the home page says so. */
const SEMESTER_NOTICE_DAYS = 30;

// The event form opens only on a click, so it loads then. The browser fetches
// it once the page settles, so the click finds it ready.
const loadEventForm = () =>
  import("@/components/portal/EventFormModal").then((m) => m.EventFormModal);
const EventFormModal = dynamic(loadEventForm, {
  loading: () => <DialogLoading />,
});

const FILTERS: { value: EventFilter; label: string }[] = [
  { value: "upcoming", label: "Upcoming" },
  { value: "earlier", label: "Earlier" },
  { value: "all", label: "All" },
];

const checkIns = (event: ClubEvent) =>
  event.maxCheckIns
    ? `${event.currentCheckIns} of ${event.maxCheckIns}`
    : String(event.currentCheckIns);

const eventLink =
  "font-semibold text-[var(--text-primary)] underline decoration-transparent decoration-2 underline-offset-[5px] transition-colors hover:decoration-accent focus-visible:decoration-accent";

/** What is happening today, or next: the one event staff open this page for. */
function FeaturedEvent({
  event,
  isToday,
  now,
  handlers,
}: {
  event: ClubEvent;
  isToday: boolean;
  now: Date;
  handlers: EventHandlers;
}) {
  const status = checkInStatus(event, now);
  return (
    <section
      aria-label={isToday ? "Today" : "Next event"}
      className={`${object} mb-10 p-5 sm:p-6`}
    >
      <p className={label}>{isToday ? "Today" : "Next event"}</p>
      <div className="mt-2 flex flex-col gap-5 lg:flex-row lg:items-center lg:justify-between lg:gap-8">
        <div className="min-w-0">
          <h2 className={itemTitle}>
            <Link href={eventHref(event)} className={eventLink}>
              {event.title}
            </Link>
          </h2>
          <p className={`${meta} mt-1.5 tabular-nums`}>
            {event.eventDate ? eventWhen(event.eventDate) : "No date"}
            {event.location ? ` · ${event.location}` : ""}
          </p>
          <p className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1">
            <CheckInStatusLabel status={status} />
            <span className={`${meta} tabular-nums`}>
              {checkIns(event)} checked in
            </span>
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <EventActionButtons
            event={event}
            status={status}
            handlers={handlers}
            menuId={`event-menu-featured-${event.id}`}
            variant="block"
          />
        </div>
      </div>
    </section>
  );
}

/** The events as a table on a wide screen and as stacked rows on a phone. */
function EventList({
  events,
  now,
  handlers,
}: {
  events: ClubEvent[];
  now: Date;
  handlers: EventHandlers;
}) {
  return (
    <>
      <div className={`${tableWrap} hidden md:block`}>
        <table className={table}>
          <caption className="sr-only">Club events</caption>
          <thead className="border-b border-[var(--border-subtle)]">
            <tr>
              <th scope="col" className={th}>
                Event
              </th>
              <th scope="col" className={th}>
                When
              </th>
              <th scope="col" className={th}>
                Status
              </th>
              <th scope="col" className={`${th} text-right`}>
                Checked in
              </th>
              <th scope="col" className={`${th} text-right`}>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {events.map((event) => (
              <tr key={event.id} className={tableRow}>
                <td className={`${td} min-w-0`}>
                  <Link href={eventHref(event)} className={eventLink}>
                    {event.title}
                  </Link>
                  {event.location && (
                    <p className={`${meta} mt-0.5`}>{event.location}</p>
                  )}
                </td>
                <td
                  className={`${td} whitespace-nowrap text-[var(--text-muted)] tabular-nums`}
                >
                  {event.eventDate ? eventWhen(event.eventDate) : "No date"}
                </td>
                <td className={`${td} whitespace-nowrap`}>
                  <CheckInStatusLabel status={checkInStatus(event, now)} />
                </td>
                <td
                  className={`${td} text-right whitespace-nowrap text-[var(--text-primary)] tabular-nums`}
                >
                  {checkIns(event)}
                </td>
                <td className={td}>
                  <div className="flex items-center justify-end gap-2">
                    <EventActionButtons
                      event={event}
                      status={checkInStatus(event, now)}
                      handlers={handlers}
                      menuId={`event-menu-table-${event.id}`}
                      variant="row"
                    />
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <ul className="divide-y divide-[var(--border-subtle)] border-y border-[var(--border-subtle)] md:hidden">
        {events.map((event) => (
          <li key={event.id} className="py-4">
            <Link href={eventHref(event)} className={eventLink}>
              {event.title}
            </Link>
            <p className={`${meta} mt-1 tabular-nums`}>
              {event.eventDate ? eventWhen(event.eventDate) : "No date"}
              {event.location ? ` · ${event.location}` : ""}
            </p>
            <p className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1">
              <CheckInStatusLabel status={checkInStatus(event, now)} />
              <span className={`${meta} tabular-nums`}>
                {checkIns(event)} checked in
              </span>
            </p>
            <div className="mt-3 flex items-center gap-2">
              <EventActionButtons
                event={event}
                status={checkInStatus(event, now)}
                handlers={handlers}
                menuId={`event-menu-card-${event.id}`}
                variant="row"
              />
            </div>
          </li>
        ))}
      </ul>
    </>
  );
}

export default function AdminPage({
  eventId,
  serverNow,
}: {
  eventId?: string;
  /** The server render's clock, so hydration sorts events the same way. */
  serverNow?: number;
}) {
  const { data: session } = useSession();
  const router = useRouter();
  useEffect(() => {
    const id = window.setTimeout(() => void loadEventForm(), 1000);
    return () => window.clearTimeout(id);
  }, []);
  const queryClient = useQueryClient();

  const [showCreateEvent, setShowCreateEvent] = useState(false);
  const qr = useEventQR();
  const [editingEvent, setEditingEvent] = useState<ClubEvent | null>(null);
  const [editError, setEditError] = useState<string | null>(null);
  const [pickedFilter, setPickedFilter] = useState<EventFilter | null>(null);
  const now = useNow(serverNow);

  const { data: portalContext } = usePortalContext();
  const readOnly = useReadOnly();
  const {
    data: allEvents,
    isLoading: eventsLoading,
    error: eventsError,
  } = useQuery(ClubEventService.method.listAll, undefined, {
    enabled: !!session && canViewAdmin(portalContext),
  });
  const semester = useQuery(SemesterService.method.get, undefined, {
    enabled: !!session && canViewAdmin(portalContext),
  });
  const nextSemester = semester.data?.next;
  // Bootcamp sessions have their own check-in controls on /admin/bootcamp.
  const events = allEvents?.items.filter((e) => e.kind === "club").map(toEvent);

  const invalidateEvents = () =>
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: ClubEventService.method.listAll,
        cardinality: undefined,
      }),
    });

  const createEventMutation = useMutation(ClubEventService.method.create, {
    onSuccess: ({ event: newEvent }) => {
      if (newEvent) {
        invalidateEvents();
        setShowCreateEvent(false);
        void qr.show(toEvent(newEvent));
      }
    },
  });

  const toggleCheckInMutation = useMutation(
    ClubEventService.method.toggleCheckIn,
    { onSuccess: invalidateEvents },
  );

  const deleteEventMutation = useMutation(ClubEventService.method.delete, {
    onSuccess: () => {
      invalidateEvents();
      qr.hide();
    },
  });

  // Editing rather than delete-and-recreate: deleting takes every check-in
  // already collected with it, and mints a QR nobody's printed sign matches.
  const updateEventMutation = useMutation(ClubEventService.method.update, {
    onSuccess: () => {
      invalidateEvents();
      setEditingEvent(null);
      setEditError(null);
    },
    onError: (error) => setEditError(errorText(error)),
  });

  type EventForm = {
    title: string;
    description: string;
    location: string;
    eventDate: string;
    maxCheckIns: string;
  };

  // Empty means no cap — the column is nullable and the door gate only runs
  // when a number is set. The form used to hardcode undefined, so capacity was
  // unreachable from anywhere in the product.
  const parseCapacity = (value: string) => {
    const parsed = Number(value);
    return value.trim() && Number.isFinite(parsed) && parsed > 0
      ? Math.floor(parsed)
      : undefined;
  };

  const handleCreateEvent = (formData: EventForm) => {
    createEventMutation.mutate({
      title: formData.title,
      description: formData.description || undefined,
      location: formData.location || undefined,
      eventDate: timestampFromDate(new Date(formData.eventDate)),
      maxCheckIns: parseCapacity(formData.maxCheckIns),
    });
  };

  const handleEditEvent = (formData: EventForm) => {
    if (!editingEvent) return;
    setEditError(null);
    updateEventMutation.mutate({
      eventId: editingEvent.id,
      title: formData.title,
      description: formData.description,
      location: formData.location,
      eventDate: timestampFromDate(new Date(formData.eventDate)),
      maxCheckIns: parseCapacity(formData.maxCheckIns) ?? 0,
    });
  };

  /** `datetime-local` wants local wall-clock, not the UTC ISO string. */
  const toLocalInput = (date: Date) => {
    const local = new Date(
      date.getTime() - new Date(date).getTimezoneOffset() * 60 * 1000,
    );
    return local.toISOString().slice(0, 16);
  };

  const confirmDelete = async (event: ClubEvent) => {
    if (
      await confirmDialog(
        event.currentCheckIns > 0
          ? `Delete this event? Its ${event.currentCheckIns} check-in(s) are deleted with it and cannot be recovered.`
          : "Delete this event?",
      )
    ) {
      deleteEventMutation.mutate(
        { eventId: event.id },
        { onSuccess: () => event.id === eventId && router.push("/admin") },
      );
    }
  };

  const handlers: EventHandlers = {
    readOnly,
    qrBusy: (event) => qr.generatingFor === event.qrCode,
    onQR: (event) => void qr.show(event),
    onToggle: (event, enabled) =>
      toggleCheckInMutation.mutate({ eventId: event.id, enabled }),
    onEdit: setEditingEvent,
    onDelete: (event) => void confirmDelete(event),
  };

  const newEventButton = (primary: boolean) => (
    <button
      type="button"
      onClick={() => setShowCreateEvent(true)}
      disabled={readOnly}
      title={readOnly ? READ_ONLY_TITLE : undefined}
      className={`${primary ? btnPrimary : btnSecondary} min-h-11`}
    >
      New event
    </button>
  );

  const dialogs = (
    <>
      {showCreateEvent && (
        <EventFormModal
          onClose={() => setShowCreateEvent(false)}
          onSubmit={handleCreateEvent}
          isSubmitting={createEventMutation.isPending}
        />
      )}

      {editingEvent && (
        <EventFormModal
          mode="edit"
          initial={{
            title: editingEvent.title,
            description: editingEvent.description ?? "",
            location: editingEvent.location ?? "",
            eventDate: editingEvent.eventDate
              ? toLocalInput(editingEvent.eventDate)
              : "",
            maxCheckIns: editingEvent.maxCheckIns
              ? String(editingEvent.maxCheckIns)
              : "",
          }}
          onClose={() => {
            setEditingEvent(null);
            setEditError(null);
          }}
          onSubmit={handleEditEvent}
          isSubmitting={updateEventMutation.isPending}
          error={editError}
        />
      )}

      {qr.modal}
    </>
  );

  // One event: who came, and the controls for its door.
  if (eventId) {
    const event = events?.find((e) => e.id === eventId);
    const isBootcamp = allEvents?.items.some(
      (e) => e.id === eventId && e.kind === "bootcamp",
    );
    const back = { href: "/admin", label: "Club events" };

    // A failed refresh keeps the last list; only a first load that failed shows the error.
    if (eventsError && !events) {
      return (
        <main className={adminPage}>
          <PageHeader variant="admin" title="Club event" back={back} />
          <Alert size={13}>{errorText(eventsError)}</Alert>
        </main>
      );
    }

    if (eventsLoading || !events) {
      return (
        <main className={adminPage} aria-busy="true">
          <PageHeader variant="admin" title="Club event" back={back} />
          <Skeleton className="h-48 rounded-[var(--radius-md)]" />
        </main>
      );
    }

    if (!event) {
      return (
        <main className={adminPage}>
          <PageHeader variant="admin" title="Club event" back={back} />
          {isBootcamp ? (
            <EmptyState
              title="That is a bootcamp session"
              action={
                <Link href="/admin/bootcamp" className={btnSecondary}>
                  Open bootcamp
                </Link>
              }
            >
              Bootcamp attendance is kept on the Bootcamp page.
            </EmptyState>
          ) : (
            <EmptyState
              title="Event not found"
              action={
                <Link href="/admin" className={btnSecondary}>
                  Back to club events
                </Link>
              }
            >
              It may have been deleted, or the link is out of date.
            </EmptyState>
          )}
        </main>
      );
    }

    const status = checkInStatus(event, now);
    return (
      <>
        {dialogs}
        <main className={adminPage}>
          <PageHeader
            variant="admin"
            back={back}
            kicker={event.eventDate ? eventWhen(event.eventDate) : undefined}
            title={event.title}
            dek={
              <span className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[15px]">
                <CheckInStatusLabel status={status} />
                {event.location && <span>{event.location}</span>}
                <span className="tabular-nums">
                  {checkIns(event)} checked in
                  {event.maxCheckIns ? "" : " (no limit)"}
                </span>
              </span>
            }
            actions={
              <EventActionButtons
                event={event}
                status={status}
                handlers={handlers}
                menuId={`event-menu-detail-${event.id}`}
                variant="block"
                attendanceHere
              />
            }
          />
          {event.description && (
            <p className={`${body} -mt-4 mb-10 max-w-2xl`}>
              {event.description}
            </p>
          )}
          <section aria-labelledby="attendance-heading">
            <h2 id="attendance-heading" className={`${itemTitle} mb-5`}>
              Attendance
            </h2>
            <EventAttendancePanel eventId={event.id} eventTitle={event.title} />
          </section>
        </main>
      </>
    );
  }

  const featured = events
    ? featuredEvent(orderEvents(events, now).upcoming, now)
    : null;
  const filter =
    pickedFilter ?? (events ? defaultFilter(events, now) : "upcoming");
  const shown = events ? filterEvents(events, filter, now) : [];
  const count = (f: EventFilter) =>
    events ? filterEvents(events, f, now).length : 0;

  return (
    <>
      {dialogs}
      <main className={adminPage}>
        <PageHeader
          variant="admin"
          title="Club events"
          dek="Club meetings and workshops: open check-in, show the QR code, see who came."
          actions={
            <>
              <Link href="/admin/semester" className={`${textLink} min-h-11`}>
                Semester
              </Link>
              {events?.length ? newEventButton(!featured) : null}
            </>
          }
        />

        {nextSemester?.startsAt &&
          venueDayNumber(nextSemester.startsAt) - venueDayNumber(now) <=
            SEMESTER_NOTICE_DAYS && (
            <p className={`${body} mb-8`}>
              {termLabel(nextSemester.term)} starts by itself on{" "}
              {longDate(nextSemester.startsAt)}. Get it ready on the{" "}
              <Link href="/admin/semester" className={textLink}>
                Semester
              </Link>{" "}
              page.
            </p>
          )}

        {eventsError && !events ? (
          <Alert size={13}>{errorText(eventsError)}</Alert>
        ) : eventsLoading ? (
          <div className="space-y-4" aria-hidden="true">
            {[1, 2, 3].map((n) => (
              <Skeleton key={n} className="h-16 rounded-[var(--radius-md)]" />
            ))}
          </div>
        ) : !events || events.length === 0 ? (
          <EmptyState title="No club events yet" action={newEventButton(true)}>
            Create an event to get a check-in QR code members scan at the door.
          </EmptyState>
        ) : (
          <>
            {featured && (
              <FeaturedEvent
                event={featured.event}
                isToday={featured.isToday}
                now={now}
                handlers={handlers}
              />
            )}

            <div
              role="group"
              aria-label="Show events"
              className="mb-5 flex flex-wrap gap-2"
            >
              {FILTERS.map((f) => (
                <button
                  key={f.value}
                  type="button"
                  onClick={() => setPickedFilter(f.value)}
                  aria-pressed={filter === f.value}
                  className={`${chip(filter === f.value)} min-h-11 tabular-nums md:min-h-9`}
                >
                  {f.label} ({count(f.value)})
                </button>
              ))}
            </div>

            {shown.length === 0 ? (
              <EmptyState
                title={
                  filter === "upcoming"
                    ? "No upcoming events"
                    : "No earlier events"
                }
                action={
                  <button
                    type="button"
                    onClick={() => setPickedFilter("all")}
                    className={`${btnSecondary} min-h-11`}
                  >
                    Show all events
                  </button>
                }
              >
                {filter === "upcoming"
                  ? "Create an event to schedule the next meeting."
                  : "Events show up here once their day has passed."}
              </EmptyState>
            ) : (
              <EventList events={shown} now={now} handlers={handlers} />
            )}
          </>
        )}
      </main>
    </>
  );
}
