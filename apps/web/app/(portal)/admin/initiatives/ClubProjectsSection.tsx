"use client";

import type { ClubProjectStatus } from "@/lib/club-projects";
import { useId, useState } from "react";
import Link from "next/link";
import { StickyActions } from "@/components/portal/StickyActions";
import { STATUS_LABELS } from "@/lib/club-projects";
import { termLabel } from "@/lib/public-events";
import { errorText } from "@/lib/rpc/errors";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type { ClubProjectServiceProject } from "@query/contract/gen/query/v1/club_project_pb";
import { ClubProjectService } from "@query/contract/gen/query/v1/club_project_pb";
import { Alert } from "@query/ui/Alert";
import { Checkbox } from "@query/ui/Checkbox";
import {
  body,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  meta,
  sectionTitle,
  status as statusDot,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { FormInput } from "@query/ui/FormInput";
import { FormTextarea } from "@query/ui/FormTextarea";

/** The label of the semester before `2027-spring` and the like. */
const semesterBefore = (term: string) => {
  const [year, season] = term.split("-");
  return season === "fall" ? `Spring ${year}` : `Fall ${Number(year) - 1}`;
};

/** Whether the website lists a row, and if not, why. */
function visibility(project: ClubProjectServiceProject, comingTerm: string) {
  // Only the server knows which semesters were ever opened.
  if (project.listed) return "Shown";
  if (!project.isPublished) return "Hidden";
  const coming = termLabel(comingTerm);
  return project.term === coming
    ? `Hidden until ${coming} opens`
    : `Hidden, ${project.term} was not opened`;
}

// The button that opened the form is gone, so the form takes the focus.
const focusOnMount = (heading: HTMLHeadingElement | null) => heading?.focus();

function ProjectForm({
  project,
  term,
  onDone,
}: {
  /** Absent when adding one. */
  project?: ClubProjectServiceProject;
  /** The semester projects are being prepared for. */
  term: string;
  onDone: () => void;
}) {
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const id = useId();
  const coming = termLabel(term);
  const semesters = [
    ...new Set([coming, semesterBefore(term), project?.term ?? ""]),
  ].filter(Boolean);
  const [draft, setDraft] = useState(() => ({
    name: project?.name ?? "",
    status: project?.status ?? "active",
    term: project ? (project.term ?? "") : coming,
    leadName: project?.leadName ?? "",
    summary: project?.summary ?? "",
    tech: project?.tech.join(", ") ?? "",
    repoUrl: project?.repoUrl ?? "",
    joinUrl: project?.joinUrl ?? "",
    capacityNote: project?.capacityNote ?? "",
    sortOrder: String(project?.sortOrder ?? 0),
    isPublished: project?.isPublished ?? true,
  }));
  const set = (key: keyof typeof draft) => (value: string | boolean) =>
    setDraft((current) => ({ ...current, [key]: value }));
  const field = (key: Exclude<keyof typeof draft, "isPublished">) => ({
    value: draft[key],
    onChange: (event: { target: { value: string } }) =>
      set(key)(event.target.value),
  });

  const save = useMutation(ClubProjectService.method.save, {
    onSuccess: async () => {
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: ClubProjectService.method.list,
          cardinality: undefined,
        }),
      });
      onDone();
    },
  });

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate({
          id: project?.id,
          name: draft.name.trim(),
          status: draft.status,
          term: draft.term || undefined,
          leadName: draft.leadName.trim() || undefined,
          summary: draft.summary.trim(),
          tech: draft.tech
            .split(",")
            .map((item) => item.trim())
            .filter(Boolean),
          repoUrl: draft.repoUrl.trim() || undefined,
          joinUrl: draft.joinUrl.trim() || undefined,
          capacityNote: draft.capacityNote.trim() || undefined,
          sortOrder: Number(draft.sortOrder) || 0,
          isPublished: draft.isPublished,
        });
      }}
      className="max-w-3xl space-y-5"
    >
      <h3 ref={focusOnMount} tabIndex={-1} className={itemTitle}>
        {project ? `Edit ${project.name}` : "New project"}
      </h3>

      <div className="grid gap-5 sm:grid-cols-2">
        <FormInput label="Name" required maxLength={120} {...field("name")} />
        <div>
          <label htmlFor={`${id}-status`} className={fieldLabel}>
            Status
          </label>
          <select
            id={`${id}-status`}
            className={`${input} min-h-11`}
            {...field("status")}
          >
            {Object.entries(STATUS_LABELS).map(([value, text]) => (
              <option key={value} value={value}>
                {text}
              </option>
            ))}
          </select>
        </div>
        <div>
          <label htmlFor={`${id}-term`} className={fieldLabel}>
            Semester
          </label>
          <select
            id={`${id}-term`}
            className={`${input} min-h-11`}
            {...field("term")}
          >
            <option value="">None</option>
            {semesters.map((semester) => (
              <option key={semester} value={semester}>
                {semester}
              </option>
            ))}
          </select>
        </div>
        <FormInput label="Lead name" maxLength={120} {...field("leadName")} />
      </div>

      <FormTextarea
        label="Summary"
        required
        maxLength={600}
        rows={3}
        {...field("summary")}
      />

      <div className="grid gap-5 sm:grid-cols-2">
        <FormInput
          label="Tech"
          hint="Separate with commas. Up to 12, 40 characters each."
          {...field("tech")}
        />
        <FormInput
          label="Capacity note"
          maxLength={120}
          hint="Such as: Recruiting 4-6 members."
          {...field("capacityNote")}
        />
        <FormInput
          label="Repo link"
          type="url"
          maxLength={500}
          hint="Starts with https://"
          {...field("repoUrl")}
        />
        <FormInput
          label="Sign-up link"
          type="url"
          maxLength={500}
          hint="Only for a project that takes sign-ups on its own site."
          {...field("joinUrl")}
        />
        <FormInput
          label="Order"
          type="number"
          hint="Lower numbers are listed first."
          {...field("sortOrder")}
        />
      </div>

      <Checkbox
        id={`${id}-published`}
        label="Show on the website"
        checked={draft.isPublished}
        onChange={set("isPublished")}
      />

      {save.error && <Alert size={13}>{errorText(save.error)}</Alert>}

      <StickyActions>
        <button
          type="submit"
          disabled={readOnly || save.isPending}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          className={`${btnPrimary} min-h-11`}
        >
          {save.isPending ? "Saving…" : "Save project"}
        </button>
        <button
          type="button"
          onClick={onDone}
          className={`${btnSecondary} min-h-11`}
        >
          Cancel
        </button>
      </StickyActions>
    </form>
  );
}

/** The club projects the public website and /projects list. */
export default function ClubProjectsSection() {
  const { data: session } = useSession();
  const readOnly = useReadOnly();
  // "new", or the id of the row being edited.
  const [editing, setEditing] = useState<string | null>(null);
  const listing = useQuery(ClubProjectService.method.list, undefined, {
    enabled: !!session,
  });
  const season = listing.data;
  const close = () => setEditing(null);

  return (
    <section
      aria-labelledby="website-heading"
      className="mt-14 border-t border-[var(--border-subtle)] pt-8"
    >
      <div className="flex flex-wrap items-center justify-between gap-4">
        <h2 id="website-heading" className={sectionTitle}>
          Projects on the website
        </h2>
        {season && editing !== "new" && (
          <button
            type="button"
            onClick={() => setEditing("new")}
            disabled={readOnly}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={`${btnSecondary} min-h-11`}
          >
            Add a project
          </button>
        )}
      </div>
      <p className={`${body} mt-2 max-w-2xl`}>
        Projects for a semester that is not open yet stay hidden until it is
        opened on the{" "}
        <Link href="/admin/semester" className={textLink}>
          Semester page
        </Link>
        .
      </p>

      {listing.error && (
        <Alert size={13} className="mt-3">
          {errorText(listing.error)}
        </Alert>
      )}
      {!season ? (
        !listing.error && <p className={`${meta} mt-6`}>Loading…</p>
      ) : (
        <>
          {editing === "new" && (
            <div className="mt-6">
              <ProjectForm term={season.term} onDone={close} />
            </div>
          )}
          {season.items.length === 0 ? (
            editing !== "new" && (
              <EmptyState title="No projects yet" className="mt-6">
                Add one to list it on the website.
              </EmptyState>
            )
          ) : (
            <ul className="mt-6 border-t border-[var(--border-subtle)]">
              {season.items.map((project) => {
                const shown = visibility(project, season.term);
                return (
                  <li
                    key={project.id}
                    className="border-b border-[var(--border-subtle)] py-4"
                  >
                    {editing === project.id ? (
                      <ProjectForm
                        project={project}
                        term={season.term}
                        onDone={close}
                      />
                    ) : (
                      <div className="flex items-center justify-between gap-4">
                        <div className="min-w-0">
                          <h3 className="text-[15px] font-semibold break-words text-[var(--text-primary)]">
                            {project.name}
                          </h3>
                          <p className="mt-1 flex flex-wrap items-baseline gap-x-3 gap-y-1">
                            <span
                              className={statusDot(
                                shown === "Shown" ? "success" : "neutral",
                              )}
                            >
                              {shown}
                            </span>
                            <span className={meta}>
                              {STATUS_LABELS[
                                project.status as ClubProjectStatus
                              ] ?? project.status}{" "}
                              · {project.term ?? "No semester"}
                            </span>
                          </p>
                        </div>
                        <button
                          type="button"
                          onClick={() => setEditing(project.id)}
                          disabled={readOnly}
                          title={readOnly ? READ_ONLY_TITLE : undefined}
                          aria-label={`Edit ${project.name}`}
                          className={`${btnSecondary} min-h-11 shrink-0`}
                        >
                          Edit
                        </button>
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </>
      )}
    </section>
  );
}
