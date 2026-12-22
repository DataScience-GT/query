"use client";

import type { BootcampMaterialRow } from "@/components/portal/BootcampMaterialsTable";
import type { BootcampWorkshopFormData } from "@/components/portal/BootcampWorkshopModal";
import { useEffect, useState } from "react";
import dynamic from "next/dynamic";
import { BootcampMaterialsTable } from "@/components/portal/BootcampMaterialsTable";
import { DialogLoading } from "@/components/portal/DialogLoading";
import { useEventQR } from "@/components/portal/EventQR";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { termLabel } from "@/lib/public-events";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { venueFormat } from "@/lib/venue-time";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Check, Copy, Mail } from "lucide-react";
import { useSession } from "next-auth/react";

import type { BootcampServiceWorkshop } from "@query/contract/gen/query/v1/bootcamp_pb";
import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { SemesterService } from "@query/contract/gen/query/v1/semester_pb";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  body,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  label,
  meta,
  sectionTitle,
  status as statusDot,
  table,
  tableRow,
  tableWrap,
  td,
  textLink,
  th,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { StatTile } from "@query/ui/StatTile";

/** `datetime-local` carries local wall-clock time rather than a UTC ISO value. */
function toLocalInput(date: Date) {
  const local = new Date(date.getTime() - date.getTimezoneOffset() * 60 * 1000);
  return local.toISOString().slice(0, 16);
}

/** The table reads null where the message has an absent field. */
const toRow = (w: BootcampServiceWorkshop): BootcampMaterialRow => ({
  id: w.id,
  week: w.week,
  title: w.title,
  eventDate: w.eventDate ? toDate(w.eventDate) : null,
  location: w.location ?? null,
  materialsKey: w.materialsKey ?? null,
  materialsFileName: w.materialsFileName ?? null,
  materialsSizeBytes: w.materialsSizeBytes ?? null,
  solutionKey: w.solutionKey ?? null,
  solutionFileName: w.solutionFileName ?? null,
  solutionSizeBytes: w.solutionSizeBytes ?? null,
  recordingUrl: w.recordingUrl ?? null,
  isPublished: w.isPublished,
});

/** A mailto with the whole cohort BCC'd stops being clickable somewhere around
 *  2000 characters, and browsers differ on where. Past that, copying is the only
 *  thing that reliably works. */
const MAILTO_LIMIT = 1800;

function CohortEmails({ emails }: { emails: string[] }) {
  const [copied, setCopied] = useState(false);
  const list = emails.join(", ");
  const mailto = `mailto:?bcc=${encodeURIComponent(emails.join(","))}`;

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(list);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      // Clipboard is blocked without a secure context or permission; the
      // addresses are on screen below either way.
      setCopied(false);
    }
  };

  return (
    <section className="mt-12 border-t border-[var(--border-subtle)] pt-6">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <h2 className={itemTitle}>Email the cohort</h2>
          <p className={`mt-1 ${body}`}>
            <span className="tabular-nums">{emails.length}</span> address
            {emails.length === 1 ? "" : "es"}, everyone enrolled this term.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-3">
          <button type="button" onClick={copy} className={btnSecondary}>
            <Copy aria-hidden="true" className="h-4 w-4" strokeWidth={1.75} />
            {copied ? "Copied" : "Copy addresses"}
          </button>

          {mailto.length <= MAILTO_LIMIT && (
            <a href={mailto} className={btnSecondary}>
              <Mail aria-hidden="true" className="h-4 w-4" strokeWidth={1.75} />
              Open in mail app
            </a>
          )}
        </div>
      </div>

      {/* Selectable as well as copyable: a locked-down browser refuses the
          clipboard API, and this still works. */}
      <p className={`${meta} mt-4 leading-relaxed break-words select-all`}>
        {list}
      </p>

      <p aria-live="polite" className="sr-only">
        {copied ? "Addresses copied to the clipboard." : ""}
      </p>

      {mailto.length > MAILTO_LIMIT && (
        <p className={`mt-3 ${meta}`}>
          Too many addresses for a mail-app link. Copy them and paste them into
          BCC.
        </p>
      )}
    </section>
  );
}

// The workshop and attendance dialogs open only on a click, so they load then.
// The browser fetches them once the page settles, so the click finds them ready.
const loadWorkshopModal = () =>
  import("@/components/portal/BootcampWorkshopModal").then(
    (m) => m.BootcampWorkshopModal,
  );
const BootcampWorkshopModal = dynamic(loadWorkshopModal, {
  loading: () => <DialogLoading />,
});
const loadAttendanceModal = () =>
  import("@/components/portal/EventAttendanceModal").then(
    (m) => m.EventAttendanceModal,
  );
const EventAttendanceModal = dynamic(loadAttendanceModal, {
  loading: () => <DialogLoading />,
});
const preloadModals = () => {
  void loadWorkshopModal();
  void loadAttendanceModal();
};

// Opening the fall removes the focused button, so the heading takes the focus.
const focusOnMount = (heading: HTMLHeadingElement | null) => heading?.focus();

export default function AdminBootcampPage({
  initialTerm,
}: {
  /** `?term=`, which the Semester page links with. */
  initialTerm?: string;
}) {
  const { data: session, status } = useSession();
  useEffect(() => {
    const id = window.setTimeout(preloadModals, 1000);
    return () => window.clearTimeout(id);
  }, []);
  const [term, setTerm] = useState(initialTerm);
  /** The fall reached through its button, until another term is picked. */
  const [openedFall, setOpenedFall] = useState<string>();
  const [modalOpen, setModalOpen] = useState(false);
  const [selected, setSelected] = useState<BootcampMaterialRow | null>(null);
  const [isSaving, setIsSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();

  const attendance = useQuery(
    BootcampService.method.attendance,
    { term },
    { enabled: !!session },
  );
  const workshops = useQuery(
    BootcampService.method.adminWorkshops,
    { term },
    { enabled: !!session },
  );
  // Which term's weeks the running and the next semester use.
  const semester = useQuery(SemesterService.method.get, undefined, {
    enabled: !!session,
  });
  const createWorkshop = useMutation(BootcampService.method.createWorkshop);
  const updateWorkshop = useMutation(BootcampService.method.updateWorkshop);
  const upsertSession = useMutation(BootcampService.method.upsertSession);

  // Session check-in lives here rather than on the Club Hub: a session is
  // still an event underneath, with the same QR and door, but staff run it
  // from the bootcamp page.
  const qr = useEventQR();
  const [attendanceFor, setAttendanceFor] = useState<{
    id: string;
    title: string;
  } | null>(null);
  const toggleCheckIn = useMutation(ClubEventService.method.toggleCheckIn, {
    onSuccess: () =>
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BootcampService.method.attendance,
          cardinality: undefined,
        }),
      }),
  });
  const setPublished = useMutation(BootcampService.method.setPublished, {
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.adminWorkshops,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.workshops,
            cardinality: undefined,
          }),
        }),
      ]);
    },
  });

  const upload = async (
    workshopId: string,
    kind: "materials" | "solution",
    file: File,
  ) => {
    const response = await fetch(
      `/api/bootcamp/materials/${workshopId}/${kind}`,
      {
        method: "POST",
        headers: { "x-bootcamp-filename": encodeURIComponent(file.name) },
        body: file,
      },
    );
    if (!response.ok) {
      const body = (await response.json().catch(() => null)) as {
        error?: string;
      } | null;
      throw new Error(body?.error ?? `Upload failed (${response.status})`);
    }
  };

  const saveWorkshop = async (form: BootcampWorkshopFormData) => {
    setIsSaving(true);
    setError(null);
    setNotice(null);
    const wasEditing = !!selected;
    // What the form opened with, so an untouched date or room is not rewritten.
    const initialDate = selected?.eventDate
      ? toLocalInput(new Date(selected.eventDate))
      : "";
    const initialLocation = selected?.location ?? "";
    const dateChanged = form.sessionDate !== initialDate;
    const locationChanged = form.location.trim() !== initialLocation;

    let workshopId: string;
    try {
      const fields = {
        title: form.title.trim(),
        recordingUrl: form.recordingUrl.trim(),
      };
      const saved = selected
        ? await updateWorkshop.mutateAsync({
            workshopId: selected.id,
            ...fields,
          })
        : await createWorkshop.mutateAsync({
            ...fields,
            // The server refuses an empty URL on create; absent means none.
            recordingUrl: fields.recordingUrl || undefined,
            week: Number(form.week),
            // The term on screen, not the live one: a week added while filtered
            // to a past cohort, or from a tab left open across the semester
            // change, lands where the officer sees it.
            term: attendance.data?.term,
          });
      if (!saved.workshop) throw new Error("The workshop was not returned");
      workshopId = saved.workshop.id;
      // A create followed by a failed upload must retry as an edit; otherwise
      // the second save collides with the draft row that already succeeded.
      setSelected({
        ...toRow(saved.workshop),
        eventDate: selected?.eventDate ?? null,
        location: selected?.location ?? null,
      });
    } catch (cause) {
      setError(
        `Workshop details were not saved: ${cause instanceof Error ? errorText(cause) : "Unknown error"}`,
      );
      setIsSaving(false);
      return;
    }

    try {
      // A blank date on a new row means TBA, not "detach week N's session".
      if (dateChanged || (locationChanged && form.sessionDate)) {
        await upsertSession.mutateAsync({
          workshopId,
          sessionDate: form.sessionDate
            ? timestampFromDate(new Date(form.sessionDate))
            : undefined,
          ...(locationChanged ? { location: form.location.trim() } : {}),
        });
      }
      // Session writes affect the material join, attendance views, and every
      // event list that can expose the new QR-backed club event.
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.adminWorkshops,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.workshops,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.attendance,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.myProgress,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: ClubEventService.method.listAll,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: ClubEventService.method.list,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: ClubEventService.method.myEvents,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: ClubEventService.method.myStats,
            cardinality: undefined,
          }),
        }),
      ]);
    } catch (cause) {
      setError(
        `Workshop details were saved, but its session event was not: ${cause instanceof Error ? errorText(cause) : "Unknown error"}`,
      );
      setIsSaving(false);
      return;
    }

    try {
      if (form.materials) {
        await upload(workshopId, "materials", form.materials);
      }
      if (form.solution) {
        await upload(workshopId, "solution", form.solution);
      }
    } catch (cause) {
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BootcampService.method.adminWorkshops,
          cardinality: undefined,
        }),
      });
      setError(
        `Workshop details were saved, but a ZIP upload failed: ${cause instanceof Error ? cause.message : "Unknown error"}`,
      );
      setIsSaving(false);
      return;
    }

    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BootcampService.method.adminWorkshops,
          cardinality: undefined,
        }),
      }),
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BootcampService.method.workshops,
          cardinality: undefined,
        }),
      }),
    ]);
    setNotice(
      wasEditing ? "Workshop updated." : "Workshop created as a draft.",
    );
    setIsSaving(false);
    setModalOpen(false);
    setSelected(null);
  };

  const removeFile = async (kind: "materials" | "solution") => {
    if (!selected) return;
    setIsSaving(true);
    setError(null);
    // A network failure otherwise leaves isSaving set and the modal stuck.
    const response = await fetch(
      `/api/bootcamp/materials/${selected.id}/${kind}`,
      { method: "DELETE" },
    ).catch(() => null);
    if (!response?.ok) {
      const body = (await response?.json().catch(() => null)) as {
        error?: string;
      } | null;
      setError(body?.error ?? `Could not remove ${kind}.`);
      setIsSaving(false);
      return;
    }
    setSelected({
      ...selected,
      ...(kind === "materials"
        ? {
            materialsKey: null,
            materialsFileName: null,
            materialsSizeBytes: null,
          }
        : {
            solutionKey: null,
            solutionFileName: null,
            solutionSizeBytes: null,
          }),
    });
    await queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: BootcampService.method.adminWorkshops,
        cardinality: undefined,
      }),
    });
    setNotice(
      `${kind === "materials" ? "Materials" : "Solution"} ZIP removed.`,
    );
    setIsSaving(false);
  };

  const deleteWorkshop = async (row: BootcampMaterialRow) => {
    if (
      !(await confirmDialog(
        `Delete week ${row.week}, its metadata, materials ZIP, and solution ZIP? This cannot be undone.`,
      ))
    ) {
      return;
    }
    setError(null);
    setNotice(null);
    const response = await fetch(`/api/bootcamp/materials/${row.id}`, {
      method: "DELETE",
    }).catch(() => null);
    if (!response?.ok) {
      const body = (await response?.json().catch(() => null)) as {
        error?: string;
      } | null;
      setError(body?.error ?? "Could not delete workshop.");
      return;
    }
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BootcampService.method.adminWorkshops,
          cardinality: undefined,
        }),
      }),
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: BootcampService.method.workshops,
          cardinality: undefined,
        }),
      }),
    ]);
    setNotice(`Week ${row.week} deleted.`);
  };

  if (
    status === "loading" ||
    attendance.isPending ||
    workshops.isPending ||
    semester.isPending
  ) {
    return <PageLoading variant="admin" />;
  }

  const loadError = attendance.error ?? workshops.error ?? semester.error;
  if (loadError || !attendance.data) {
    return (
      <main className={adminPage}>
        <PageHeader variant="admin" title="Bootcamp" />
        <Alert>
          The bootcamp did not load: {errorText(loadError)} Reload the page to
          try again.
        </Alert>
      </main>
    );
  }

  const data = attendance.data;
  const { sessions, members } = data;
  const stats = data.stats ?? {
    enrolled: 0,
    sessionsPlanned: 0,
    sessionsHeld: 0,
    averageAttendance: 0,
  };

  // Set for a running or next spring, which takes no weeks of its own: the fall
  // whose recordings it uses.
  const viewed = [semester.data?.current, semester.data?.next].find(
    (s) => s?.term === data.term,
  );
  const fallTerm =
    viewed?.materialTerm && viewed.materialTerm !== data.term
      ? viewed.materialTerm
      : undefined;

  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        kicker={termLabel(data.term)}
        title="Bootcamp"
        dek="Who is enrolled, who turned up, and what each week hands out."
        actions={
          /* Attendance outlives its semester, so past terms stay reachable. The
             next one is listed so its weeks can be prepared. */
          data.terms.length > 1 ? (
            <div className="w-full sm:w-48">
              <label htmlFor="bootcamp-term" className={fieldLabel}>
                Term
              </label>
              <select
                id="bootcamp-term"
                value={data.term}
                onChange={(event) => {
                  setOpenedFall(undefined);
                  setTerm(event.target.value);
                }}
                className={input}
              >
                {data.terms.map((option) => (
                  <option key={option} value={option}>
                    {termLabel(option)}
                  </option>
                ))}
              </select>
            </div>
          ) : undefined
        }
      />

      <dl className="grid grid-cols-2 gap-x-6 gap-y-6 border-t border-[var(--border-subtle)] pt-6 sm:grid-cols-4">
        <StatTile title="Enrolled" value={stats.enrolled} />
        <StatTile
          title="Sessions held"
          value={`${stats.sessionsHeld}/${stats.sessionsPlanned}`}
        />
        <StatTile title="Average attendance" value={stats.averageAttendance} />
        <StatTile
          title="Turnout"
          value={
            stats.enrolled && stats.sessionsHeld
              ? `${Math.round((stats.averageAttendance / stats.enrolled) * 100)}%`
              : "—"
          }
        />
      </dl>

      <section className="mt-12 border-t border-[var(--border-subtle)] pt-6">
        <div className="mb-5 flex flex-wrap items-end justify-between gap-4">
          <div>
            <h2
              ref={openedFall === data.term ? focusOnMount : undefined}
              tabIndex={-1}
              className={sectionTitle}
            >
              Workshop materials
            </h2>
            <p className={`mt-1 ${meta}`}>
              {fallTerm
                ? `Spring uses the recordings of ${termLabel(fallTerm)}. Add or change the weeks there.`
                : "What members download each week. New weeks start as drafts."}
            </p>
          </div>
          {fallTerm ? (
            <button
              type="button"
              onClick={() => {
                setOpenedFall(fallTerm);
                setTerm(fallTerm);
              }}
              className={`${textLink} min-h-11`}
            >
              Open {termLabel(fallTerm)}
            </button>
          ) : (
            <button
              type="button"
              onClick={() => {
                setSelected(null);
                setError(null);
                setModalOpen(true);
              }}
              disabled={readOnly}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={btnPrimary}
            >
              Add workshop
            </button>
          )}
        </div>

        {error && !modalOpen && <Alert className="mb-4">{error}</Alert>}
        {notice && (
          <p className={`mb-4 ${statusDot("success")}`} role="status">
            {notice}
          </p>
        )}

        {(!fallTerm || !!workshops.data?.items.length) && (
          <BootcampMaterialsTable
            rows={workshops.data?.items.map(toRow) ?? []}
            term={termLabel(data.term)}
            isUpdating={setPublished.isPending}
            onEdit={(row) => {
              setSelected(row);
              setError(null);
              setModalOpen(true);
            }}
            onDelete={deleteWorkshop}
            onSetPublished={async (row, isPublished) => {
              setError(null);
              setNotice(null);
              try {
                await setPublished.mutateAsync({
                  workshopId: row.id,
                  isPublished,
                });
                setNotice(
                  `Week ${row.week} ${isPublished ? "published" : "returned to draft"}.`,
                );
              } catch (cause) {
                setError(
                  cause instanceof Error
                    ? errorText(cause)
                    : "Could not change publication status.",
                );
              }
            }}
          />
        )}
      </section>

      {members.length > 0 && (
        <CohortEmails emails={members.map((member) => member.email)} />
      )}

      {qr.modal}
      {attendanceFor && (
        <EventAttendanceModal
          eventId={attendanceFor.id}
          eventTitle={attendanceFor.title}
          onClose={() => setAttendanceFor(null)}
        />
      )}

      {fallTerm && sessions.length === 0 ? (
        <section className="mt-12 border-t border-[var(--border-subtle)] pt-6">
          <h2 className={sectionTitle}>Enrolled members</h2>
          {members.length === 0 ? (
            <EmptyState title="Nobody enrolled yet" className="mt-4 max-w-2xl">
              Members add the bootcamp for free when they join or on the
              Bootcamp page, and they appear here right away.
            </EmptyState>
          ) : (
            <ul className="mt-5 border-t border-[var(--border-subtle)]">
              {members.map((member) => (
                <li
                  key={member.userId}
                  className="border-b border-[var(--border-subtle)] py-3"
                >
                  <span className="block font-semibold text-[var(--text-primary)]">
                    {member.name}
                  </span>
                  <span className={`${meta} block`}>{member.email}</span>
                </li>
              ))}
            </ul>
          )}
        </section>
      ) : (
        <section className="mt-12 border-t border-[var(--border-subtle)] pt-6">
          <h2 className={sectionTitle}>Session check-in</h2>
          <p className={`mt-1 ${meta}`}>
            Show the QR code at the door, then close check-in when the session
            ends.
          </p>

          {sessions.length > 0 && (
            <ul className="mt-5 border-t border-[var(--border-subtle)]">
              {sessions.map((row) => (
                <li
                  key={row.id}
                  className="flex flex-col gap-3 border-b border-[var(--border-subtle)] py-4 lg:flex-row lg:items-center lg:justify-between"
                >
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                      <span className={`${label} tabular-nums`}>
                        Week {row.week}
                      </span>
                      <span className="text-[17px] font-semibold text-[var(--text-primary)]">
                        {row.title}
                      </span>
                      <span
                        className={statusDot(
                          row.checkInEnabled ? "accent" : "neutral",
                        )}
                      >
                        {row.checkInEnabled
                          ? "Check-in open"
                          : "Check-in closed"}
                      </span>
                    </div>
                    <p className={`mt-1 ${meta}`}>
                      {row.location || "No room set"} ·{" "}
                      {row.eventDate ? venueFormat(row.eventDate) : "No date"} ·{" "}
                      <span className="tabular-nums">{row.attendance}</span>{" "}
                      checked in
                    </p>
                  </div>

                  <div className="flex flex-wrap items-center gap-3">
                    <button
                      type="button"
                      onClick={() =>
                        void qr.show({
                          ...row,
                          maxCheckIns: row.maxCheckIns ?? null,
                        })
                      }
                      disabled={qr.generatingFor === row.qrCode}
                      className={`${btnSecondary} min-h-11`}
                    >
                      {qr.generatingFor === row.qrCode
                        ? "Generating…"
                        : "Show QR code"}
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        toggleCheckIn.mutate({
                          eventId: row.id,
                          enabled: !row.checkInEnabled,
                        })
                      }
                      disabled={readOnly || toggleCheckIn.isPending}
                      title={readOnly ? READ_ONLY_TITLE : undefined}
                      className={`${btnSecondary} min-h-11`}
                    >
                      {row.checkInEnabled ? "Close check-in" : "Open check-in"}
                    </button>
                    <button
                      type="button"
                      onClick={() =>
                        setAttendanceFor({ id: row.id, title: row.title })
                      }
                      className={`${textLink} min-h-11`}
                    >
                      Attendance
                    </button>
                  </div>
                </li>
              ))}
            </ul>
          )}

          <h3 className={`mt-10 ${itemTitle}`}>Attendance by member</h3>

          {sessions.length === 0 ? (
            <EmptyState
              title="No sessions scheduled"
              className="mt-4 max-w-2xl"
            >
              Nothing is scheduled for {termLabel(data.term)}. Give a workshop a
              session date under Workshop materials, and its QR code, check-in
              controls and attendance column appear here.
            </EmptyState>
          ) : members.length === 0 ? (
            <EmptyState title="Nobody enrolled yet" className="mt-4 max-w-2xl">
              Members add the bootcamp for free when they join or on the
              Bootcamp page, and they appear here right away.
            </EmptyState>
          ) : (
            /* Twelve weeks will not fit a phone; scrolling beats squeezing. */
            <div className={`${tableWrap} mt-4`}>
              <table className={`${table} min-w-[640px]`}>
                <caption className="sr-only">
                  Bootcamp attendance for {termLabel(data.term)}: one row per
                  enrolled member, one column per session.
                </caption>
                <thead className="border-b border-[var(--border-subtle)]">
                  <tr>
                    <th
                      scope="col"
                      className={`sticky left-0 z-10 bg-[var(--bg-primary)] text-left ${th}`}
                    >
                      Member
                    </th>
                    {sessions.map((row) => (
                      <th
                        key={row.id}
                        scope="col"
                        title={`${row.title} · ${row.attendance} checked in`}
                        className={`text-center tabular-nums ${th}`}
                      >
                        W{row.week}
                      </th>
                    ))}
                    <th scope="col" className={`text-right ${th}`}>
                      Total
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {members.map((member) => {
                    const attended = new Set(member.attendedEventIds);
                    return (
                      <tr key={member.userId} className={`group ${tableRow}`}>
                        <th
                          scope="row"
                          className={`sticky left-0 z-10 bg-[var(--bg-primary)] text-left font-normal transition-colors group-hover:bg-[var(--bg-secondary)] ${td}`}
                        >
                          <span className="block font-semibold text-[var(--text-primary)]">
                            {member.name}
                          </span>
                          <span className={`${meta} block`}>
                            {member.email}
                          </span>
                        </th>

                        {sessions.map((row) => (
                          <td key={row.id} className={`${td} text-center`}>
                            {attended.has(row.id) ? (
                              <>
                                <Check
                                  aria-hidden="true"
                                  strokeWidth={1.75}
                                  className="mx-auto h-4 w-4 text-[var(--success)]"
                                />
                                <span className="sr-only">
                                  Attended week {row.week}
                                </span>
                              </>
                            ) : (
                              <>
                                <span
                                  aria-hidden="true"
                                  className="text-[var(--text-subtle)]"
                                >
                                  ·
                                </span>
                                <span className="sr-only">
                                  {row.past ? "Missed" : "Not held yet"} week{" "}
                                  {row.week}
                                </span>
                              </>
                            )}
                          </td>
                        ))}

                        <td
                          className={`${td} text-right font-semibold text-[var(--text-primary)] tabular-nums`}
                        >
                          {member.attendedCount}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
                <tfoot>
                  <tr className="border-t border-[var(--border-subtle)]">
                    <th
                      scope="row"
                      className={`sticky left-0 z-10 bg-[var(--bg-primary)] text-left ${th}`}
                    >
                      Checked in
                    </th>
                    {sessions.map((row) => (
                      <td
                        key={row.id}
                        className={`${td} text-center text-[13px] text-[var(--text-muted)] tabular-nums`}
                      >
                        {row.attendance}
                      </td>
                    ))}
                    <td />
                  </tr>
                </tfoot>
              </table>
            </div>
          )}

          {sessions.length > 0 && (
            <p className={`mt-4 max-w-2xl ${meta}`}>
              A session counts anyone who scanned in, member of this bootcamp or
              not, so a per-session total can run ahead of the rows above. Fix a
              wrong check-in from that session&rsquo;s Attendance list.
            </p>
          )}
        </section>
      )}

      {modalOpen && (
        <BootcampWorkshopModal
          mode={selected ? "edit" : "create"}
          initial={
            selected
              ? {
                  week: String(selected.week),
                  title: selected.title,
                  sessionDate: selected.eventDate
                    ? toLocalInput(new Date(selected.eventDate))
                    : "",
                  location: selected.location ?? "",
                  recordingUrl: selected.recordingUrl ?? "",
                  materialsFileName: selected.materialsFileName,
                  solutionFileName: selected.solutionFileName,
                }
              : undefined
          }
          isSubmitting={isSaving}
          error={error}
          onRemoveFile={removeFile}
          onSubmit={saveWorkshop}
          onClose={() => {
            if (isSaving) return;
            setModalOpen(false);
            setSelected(null);
            setError(null);
          }}
        />
      )}
    </main>
  );
}
