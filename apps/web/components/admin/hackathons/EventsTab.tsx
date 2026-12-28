"use client";

import React, { useState } from "react";
import {
  localTimeZone,
  toInputDate,
} from "@/components/admin/hackathons/constants";
import { EventCheckInControls } from "@/components/admin/hackathons/points/EventCheckInControls";
import { venueRange } from "@/components/hackathon/points/format";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code } from "@connectrpc/connect";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";

import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  label,
  meta,
  sectionTitle,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { FormTextarea } from "@query/ui/FormTextarea";
import { Skeleton } from "@query/ui/Skeleton";

type EventType =
  "workshop" | "meal" | "ceremony" | "activity" | "sponsor_session";

const EVENT_TYPES: {
  value: EventType;
  label: string;
}[] = [
  { value: "workshop", label: "Workshop" },
  { value: "meal", label: "Meal" },
  { value: "ceremony", label: "Ceremony" },
  { value: "activity", label: "Activity" },
  { value: "sponsor_session", label: "Sponsor" },
];

function getTypeMeta(type: string) {
  return EVENT_TYPES.find((t) => t.value === type) || EVENT_TYPES[0];
}

interface EventFormData {
  name: string;
  description: string;
  type: EventType;
  location: string;
  startTime: string;
  endTime: string;
  points: string;
  selfCheckIn: boolean;
}

const emptyForm: EventFormData = {
  name: "",
  description: "",
  type: "workshop",
  location: "",
  startTime: "",
  endTime: "",
  points: "0",
  selfCheckIn: false,
};

export function EventsTab({ hackathonId }: { hackathonId: string }) {
  const [showCreate, setShowCreate] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [form, setForm] = useState<EventFormData>(emptyForm);
  const [deleteConfirm, setDeleteConfirm] = useState<string | null>(null);
  // Why the last delete failed. Only a refusal over check-ins can be forced.
  const [deleteError, setDeleteError] = useState<{
    message: string;
    hasCheckIns: boolean;
  } | null>(null);

  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  // The staff read, with check-in codes; the public getEvents leaves them out.
  // Polled like the other officer screens so attendance counts keep moving.
  const { data: events, isLoading } = useQuery(
    HackathonCheckInService.method.adminGetEvents,
    { hackathonId },
    { refetchInterval: 10_000 },
  );

  // The scanner tab reads the public list, so both go stale together.
  const refreshEvents = () => {
    void queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonCheckInService.method.adminGetEvents,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });
    void queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonCheckInService.method.getEvents,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });
  };

  const createMutation = useMutation(
    HackathonCheckInService.method.createEvent,
    {
      onSuccess: () => {
        refreshEvents();
        setShowCreate(false);
        setForm(emptyForm);
      },
    },
  );

  const updateMutation = useMutation(
    HackathonCheckInService.method.updateEvent,
    {
      onSuccess: () => {
        refreshEvents();
        setEditingId(null);
        setForm(emptyForm);
      },
    },
  );

  const deleteMutation = useMutation(
    HackathonCheckInService.method.deleteEvent,
    {
      onSuccess: () => {
        refreshEvents();
        setDeleteConfirm(null);
        setDeleteError(null);
      },
      // The server refuses when people have already scanned in, and says how
      // many. Overriding is only offered once that count has been shown.
      onError: (error) => {
        const hasCheckIns = error.code === Code.AlreadyExists;
        setDeleteError({
          hasCheckIns,
          message: hasCheckIns
            ? errorText(error)
            : `Could not delete: ${errorText(error)}`,
        });
      },
    },
  );

  function openEdit(event: NonNullable<typeof events>["items"][number]) {
    // The form is shared, so a rejection left over from the previous open would
    // otherwise greet the user on a form they have not submitted yet.
    createMutation.reset();
    updateMutation.reset();
    setEditingId(event.id);
    setForm({
      name: event.name,
      description: event.description || "",
      type: event.type as EventType,
      location: event.location,
      startTime: event.startTime ? toInputDate(event.startTime) : "",
      endTime: event.endTime ? toInputDate(event.endTime) : "",
      points: String(event.points),
      selfCheckIn: event.selfCheckIn,
    });
    setShowCreate(false);
  }

  function openCreate() {
    createMutation.reset();
    updateMutation.reset();
    setShowCreate(true);
    setEditingId(null);
    setForm(emptyForm);
  }

  function handleSubmit(e: React.FormEvent) {
    e.preventDefault();

    const fields = {
      name: form.name,
      type: form.type,
      location: form.location,
      startTime: timestampFromDate(new Date(form.startTime)),
      endTime: timestampFromDate(new Date(form.endTime)),
      points: Number(form.points) || 0,
      selfCheckIn: form.selfCheckIn,
    };
    const description = form.description.trim();
    if (editingId) {
      // "" empties it; undefined would keep what was there.
      updateMutation.mutate({ eventId: editingId, ...fields, description });
    } else {
      createMutation.mutate({
        hackathonId,
        ...fields,
        description: description || undefined,
      });
    }
  }

  const isPending = createMutation.isPending || updateMutation.isPending;
  const error = createMutation.error || updateMutation.error;

  return (
    <div className="space-y-8">
      <div className="flex flex-col items-start justify-between gap-4 sm:flex-row sm:items-end">
        <div>
          <h2 className={sectionTitle}>Schedule</h2>
          <p className={`mt-1 ${body}`}>
            <span className="tabular-nums">{events?.items.length || 0}</span>{" "}
            session
            {events?.items.length !== 1 ? "s" : ""} this edition: workshops,
            meals, ceremonies.
          </p>
        </div>
        <button
          type="button"
          onClick={openCreate}
          disabled={readOnly}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          className={btnPrimary}
        >
          <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
          New event
        </button>
      </div>

      {(showCreate || editingId) && (
        <section className="border-y border-[var(--border-subtle)] py-6">
          <h3 className={`${itemTitle} mb-5`}>
            {editingId ? "Edit event" : "New event"}
          </h3>
          <form onSubmit={handleSubmit} className="max-w-3xl space-y-5">
            <div className="grid grid-cols-1 gap-4 md:grid-cols-[1fr_auto]">
              <div>
                <label htmlFor="event-name" className={fieldLabel}>
                  Event name
                </label>
                <input
                  id="event-name"
                  type="text"
                  required
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })}
                  placeholder="Opening ceremony"
                  className={input}
                />
              </div>
              <div>
                <label htmlFor="type" className={fieldLabel}>
                  Type
                </label>
                <select
                  id="type"
                  value={form.type}
                  onChange={(e) =>
                    setForm({ ...form, type: e.target.value as EventType })
                  }
                  className={`${input} min-w-[160px]`}
                >
                  {EVENT_TYPES.map((t) => (
                    <option key={t.value} value={t.value}>
                      {t.label}
                    </option>
                  ))}
                </select>
              </div>
            </div>

            <FormTextarea
              label="Description (optional)"
              id="description"
              value={form.description}
              onChange={(e) =>
                setForm({ ...form, description: e.target.value })
              }
              placeholder="What happens, who it is for"
              rows={2}
            />

            <div>
              <label htmlFor="location" className={fieldLabel}>
                Location
              </label>
              <input
                id="location"
                type="text"
                required
                value={form.location}
                onChange={(e) => setForm({ ...form, location: e.target.value })}
                placeholder="Room 101, Main Hall"
                className={input}
              />
            </div>

            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <div>
                <label htmlFor="start-time" className={fieldLabel}>
                  Start ({localTimeZone()})
                </label>
                <input
                  id="start-time"
                  type="datetime-local"
                  required
                  value={form.startTime}
                  onChange={(e) =>
                    setForm({ ...form, startTime: e.target.value })
                  }
                  className={input}
                />
              </div>
              <div>
                <label htmlFor="end-time" className={fieldLabel}>
                  End ({localTimeZone()})
                </label>
                <input
                  id="end-time"
                  type="datetime-local"
                  required
                  value={form.endTime}
                  onChange={(e) =>
                    setForm({ ...form, endTime: e.target.value })
                  }
                  className={input}
                />
              </div>
            </div>

            <div className="grid grid-cols-1 gap-4 md:grid-cols-[10rem_1fr] md:items-start">
              <div>
                <label htmlFor="event-points" className={fieldLabel}>
                  Points
                </label>
                <input
                  id="event-points"
                  type="number"
                  inputMode="numeric"
                  min={0}
                  max={10000}
                  step={1}
                  required
                  value={form.points}
                  onChange={(e) => setForm({ ...form, points: e.target.value })}
                  className={`tabular-nums ${input}`}
                />
                <p className={fieldHint}>
                  Given at each check-in. Changing it leaves past check-ins as
                  they were.
                </p>
              </div>
              <div className="md:pt-6">
                <label className="inline-flex min-h-11 cursor-pointer items-center gap-2.5 text-[15px] text-[var(--text-primary)]">
                  <input
                    type="checkbox"
                    checked={form.selfCheckIn}
                    onChange={(e) =>
                      setForm({ ...form, selfCheckIn: e.target.checked })
                    }
                    className="h-4 w-4 cursor-pointer rounded-sm accent-[var(--accent)]"
                  />
                  Self check-in
                </label>
                <p className={`-mt-1 ${fieldHint}`}>
                  Hackers scan the event&apos;s QR to check in, from 15 minutes
                  before the start until the end. Make the QR from the event row
                  after saving.
                </p>
              </div>
            </div>

            {error && (
              <Alert rule>
                {(error ? errorText(error) : "") ||
                  "Could not save this event."}
              </Alert>
            )}

            <div className="flex items-center gap-3 pt-1">
              <button
                type="submit"
                disabled={readOnly || isPending}
                title={readOnly ? READ_ONLY_TITLE : undefined}
                className={btnPrimary}
              >
                {isPending
                  ? "Saving…"
                  : editingId
                    ? "Save changes"
                    : "Create event"}
              </button>
              <button
                type="button"
                onClick={() => {
                  setShowCreate(false);
                  setEditingId(null);
                  setForm(emptyForm);
                }}
                className={btnSecondary}
              >
                Cancel
              </button>
            </div>
          </form>
        </section>
      )}

      {isLoading ? (
        <div
          className="space-y-3 border-t border-[var(--border-subtle)] pt-6"
          aria-busy="true"
        >
          <Skeleton className="h-16" />
          <Skeleton className="h-16" />
          <Skeleton className="h-16" />
        </div>
      ) : !events || events.items.length === 0 ? (
        <EmptyState
          className="border-t border-[var(--border-subtle)] pt-6"
          action={
            <button
              type="button"
              onClick={openCreate}
              disabled={readOnly}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={btnSecondary}
            >
              Add the first event
            </button>
          }
        >
          No schedule yet. Add workshops, meals and ceremonies for this weekend.
        </EmptyState>
      ) : (
        <ul className="border-t border-[var(--border-subtle)]">
          {events.items.map((event) => {
            const typeMeta = getTypeMeta(event.type);
            const start = event.startTime && toDate(event.startTime);
            const end = event.endTime && toDate(event.endTime);
            const isActive = editingId === event.id;

            return (
              <li
                key={event.id}
                className={`border-b border-[var(--border-subtle)] py-4 transition-colors ${
                  isActive
                    ? "border-l-accent border-l-2 pl-4"
                    : "hover:bg-[var(--bg-secondary)]"
                }`}
              >
                <div className="flex flex-col justify-between gap-4 sm:flex-row sm:items-center">
                  <div className="min-w-0 flex-1">
                    <p className={label}>
                      {typeMeta.label}
                      <span className="mx-1.5" aria-hidden="true">
                        ·
                      </span>
                      {start && end && (
                        <span className="tabular-nums">
                          {venueRange(start, end)}
                        </span>
                      )}
                    </p>
                    <h4 className="mt-1 truncate text-[15px] font-semibold text-[var(--text-primary)]">
                      {event.name}
                    </h4>
                    {event.description && (
                      <p className={`mt-0.5 line-clamp-1 ${body}`}>
                        {event.description}
                      </p>
                    )}
                    <p className={`mt-1 tabular-nums ${meta}`}>
                      {event.location}
                      <span className="mx-1.5" aria-hidden="true">
                        ·
                      </span>
                      {event.points} point{event.points === 1 ? "" : "s"}
                      <span className="mx-1.5" aria-hidden="true">
                        ·
                      </span>
                      {event.attendeeCount} checked in
                    </p>
                    <EventCheckInControls
                      hackathonId={hackathonId}
                      event={event}
                      readOnly={readOnly}
                      onChanged={refreshEvents}
                    />
                  </div>

                  <div className="flex shrink-0 items-center gap-2">
                    <button
                      type="button"
                      onClick={() => openEdit(event)}
                      disabled={readOnly}
                      title={readOnly ? READ_ONLY_TITLE : undefined}
                      className={btnSecondary}
                    >
                      Edit
                    </button>
                    {deleteConfirm === event.id ? (
                      <div className="flex flex-col items-end gap-2">
                        {deleteError && (
                          <p
                            role="alert"
                            className="max-w-xs text-right text-[13px] text-[var(--warning)]"
                          >
                            {deleteError.message}
                          </p>
                        )}
                        <div className="flex items-center gap-2">
                          <button
                            type="button"
                            onClick={() =>
                              deleteMutation.mutate({
                                eventId: event.id,
                                // Only after the refusal has been read.
                                force: !!deleteError?.hasCheckIns,
                              })
                            }
                            disabled={readOnly || deleteMutation.isPending}
                            title={readOnly ? READ_ONLY_TITLE : undefined}
                            className={btnDanger}
                          >
                            {deleteMutation.isPending
                              ? "Deleting…"
                              : deleteError?.hasCheckIns
                                ? "Delete anyway"
                                : "Delete event"}
                          </button>
                          <button
                            type="button"
                            onClick={() => {
                              setDeleteConfirm(null);
                              setDeleteError(null);
                            }}
                            className={btnSecondary}
                          >
                            Keep
                          </button>
                        </div>
                      </div>
                    ) : (
                      <button
                        type="button"
                        onClick={() => {
                          setDeleteError(null);
                          setDeleteConfirm(event.id);
                        }}
                        disabled={readOnly}
                        title={readOnly ? READ_ONLY_TITLE : undefined}
                        className={btnDanger}
                      >
                        Delete
                      </button>
                    )}
                  </div>
                </div>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
