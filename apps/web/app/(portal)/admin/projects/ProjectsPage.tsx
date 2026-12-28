"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { errorText } from "@/lib/rpc/errors";
import { loginHref } from "@/lib/safe-callback";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { Code } from "@connectrpc/connect";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { skipToken, useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type { Tone } from "@query/ui/classes";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import {
  adminPage,
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  input,
  itemTitle,
  meta,
  object,
  status as statusClass,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

export default function ProjectsPage() {
  const { data: session, status } = useSession();
  const router = useRouter();
  const readOnly = useReadOnly();

  const [picked, setPicked] = useState<string | null>(null);

  const { data: hackathonList } = useQuery(
    HackathonService.method.listAll,
    undefined,
    {
      enabled: !!session,
    },
  );
  // With one edition there is nothing to choose, so show its projects.
  const onlyEdition =
    hackathonList?.items.length === 1 ? hackathonList.items[0] : undefined;
  const selectedHackathon = picked ?? onlyEdition?.id ?? null;

  const { data: projects, isLoading } = useQuery(
    HackathonContentService.method.projects,
    selectedHackathon ? { hackathonId: selectedHackathon } : skipToken,
  );

  // The one project being repaired, and the field values being repaired to.
  const [editing, setEditing] = useState<string | null>(null);
  const [form, setForm] = useState({
    name: "",
    description: "",
    githubUrl: "",
    demoUrl: "",
    videoUrl: "",
  });
  const [actionError, setActionError] = useState<string | null>(null);
  const [withdrawing, setWithdrawing] = useState<string | null>(null);
  // The project whose withdrawal the server refused until it is forced.
  const [confirming, setConfirming] = useState<string | null>(null);

  const queryClient = useQueryClient();

  const refresh = () => {
    if (selectedHackathon) {
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonContentService.method.projects,
          input: { hackathonId: selectedHackathon },
          cardinality: undefined,
        }),
      });
    }
  };

  const updateProject = useMutation(
    HackathonContentService.method.adminUpdateProject,
    {
      onSuccess: () => {
        setEditing(null);
        setActionError(null);
        refresh();
      },
      onError: (error) => setActionError(errorText(error)),
    },
  );

  const withdrawProject = useMutation(
    HackathonContentService.method.adminWithdrawProject,
    {
      onSuccess: () => {
        setWithdrawing(null);
        setConfirming(null);
        setActionError(null);
        refresh();
      },
      // A project already in judging comes back as CONFLICT with what that
      // means; the second press confirms it. Other failures are a plain retry.
      onError: (error, input) => {
        setActionError(errorText(error));
        setConfirming(
          error.code === Code.AlreadyExists ? (input.projectId ?? null) : null,
        );
      },
    },
  );

  if (status === "unauthenticated") {
    router.push(loginHref());
    return null;
  }

  const getStatusTone = (projectStatus: string): Tone => {
    switch (projectStatus) {
      case "submitted":
        return "accent";
      case "judging":
        return "warning";
      case "winner":
        return "success";
      default:
        return "neutral";
    }
  };

  return (
    <main className={adminPage}>
      <PageHeader title="Submissions" />

      <div className="space-y-6">
        <div className="flex flex-col justify-between gap-3 sm:flex-row sm:items-end">
          <div className="sm:w-80">
            <label htmlFor="project-hackathon" className={fieldLabel}>
              Hackathon
            </label>
            <select
              id="project-hackathon"
              aria-label="Filter projects by hackathon"
              value={selectedHackathon || ""}
              onChange={(e) => setPicked(e.target.value || null)}
              className={`${input} min-h-11 cursor-pointer`}
            >
              <option value="">Select a hackathon…</option>
              {hackathonList?.items.map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name}
                </option>
              ))}
            </select>
          </div>
          {selectedHackathon && projects && (
            <p className={`${meta} tabular-nums`}>
              {projects.items.length}{" "}
              {projects.items.length === 1 ? "project" : "projects"}
            </p>
          )}
        </div>

        <div className="border-t border-[var(--border-subtle)] pt-6">
          {!selectedHackathon ? (
            <EmptyState>
              {hackathonList && hackathonList.items.length === 0
                ? "No hackathons yet"
                : "Choose a hackathon"}
            </EmptyState>
          ) : isLoading ? (
            <div
              className="grid gap-4 md:grid-cols-2 lg:grid-cols-3"
              aria-busy="true"
            >
              <Skeleton className="h-44" />
              <Skeleton className="h-44" />
              <Skeleton className="h-44" />
            </div>
          ) : !projects || projects.items.length === 0 ? (
            <EmptyState
              action={
                <Link
                  href={`/admin/judging/${encodeURIComponent(selectedHackathon)}`}
                  className={textLink}
                >
                  Open judging
                </Link>
              }
            >
              No projects yet
            </EmptyState>
          ) : (
            <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
              {projects.items.map((project) => (
                <div key={project.id} className={`${object} flex flex-col p-5`}>
                  <div className="mb-3 flex items-start justify-between gap-3">
                    <div className="min-w-0 flex-1">
                      <h3 className={`${itemTitle} break-words`}>
                        {project.name}
                      </h3>
                      <p className="mt-1 line-clamp-2 text-[14px] text-[var(--text-muted)]">
                        {project.description || "No description"}
                      </p>
                    </div>
                    <span
                      className={`${statusClass(getStatusTone(project.status))} shrink-0 capitalize`}
                    >
                      {project.status}
                    </span>
                  </div>

                  <div className={`${meta} space-y-1`}>
                    {project.tracks && project.tracks.length > 0 && (
                      <p>Tracks: {project.tracks.join(", ")}</p>
                    )}
                    <p>Team: {project.team?.name || "Unknown"}</p>
                  </div>

                  {editing === project.id ? (
                    <div className="mt-4 space-y-3 border-t border-[var(--border-subtle)] pt-4">
                      {(
                        [
                          ["name", "Name"],
                          ["description", "Description"],
                          ["githubUrl", "Repo URL"],
                          ["demoUrl", "Demo URL"],
                          ["videoUrl", "Video URL"],
                        ] as const
                      ).map(([field, label]) => (
                        <div key={field}>
                          <label
                            htmlFor={`${project.id}-${field}`}
                            className={fieldLabel}
                          >
                            {label}
                          </label>
                          <input
                            id={`${project.id}-${field}`}
                            type="text"
                            value={form[field]}
                            onChange={(e) =>
                              setForm((f) => ({
                                ...f,
                                [field]: e.target.value,
                              }))
                            }
                            className={input}
                          />
                        </div>
                      ))}
                      <div className="flex flex-wrap gap-2 pt-1">
                        <button
                          type="button"
                          // The server needs a name, and keeps an old description
                          // rather than clear it.
                          disabled={
                            readOnly ||
                            updateProject.isPending ||
                            !form.name.trim() ||
                            (!!project.description && !form.description.trim())
                          }
                          title={readOnly ? READ_ONLY_TITLE : undefined}
                          onClick={() =>
                            updateProject.mutate({
                              projectId: project.id,
                              name: form.name.trim() || undefined,
                              description: form.description.trim() || undefined,
                              // Empty clears; undefined leaves unchanged.
                              githubUrl: form.githubUrl.trim(),
                              demoUrl: form.demoUrl.trim(),
                              videoUrl: form.videoUrl.trim(),
                            })
                          }
                          className={btnPrimary}
                        >
                          {updateProject.isPending ? "Saving…" : "Save"}
                        </button>
                        {(!form.name.trim() ||
                          (!!project.description &&
                            !form.description.trim())) && (
                          <p className={`${meta} basis-full`}>
                            Name and description can&apos;t be empty.
                          </p>
                        )}
                        <button
                          type="button"
                          onClick={() => {
                            setEditing(null);
                            setActionError(null);
                          }}
                          className={btnSecondary}
                        >
                          Cancel
                        </button>
                      </div>
                    </div>
                  ) : (
                    <div className="mt-auto pt-4">
                      <div className="flex flex-wrap gap-2 border-t border-[var(--border-subtle)] pt-4">
                        <button
                          type="button"
                          onClick={() => {
                            setActionError(null);
                            setWithdrawing(null);
                            setConfirming(null);
                            setEditing(project.id);
                            setForm({
                              name: project.name,
                              description: project.description || "",
                              githubUrl: project.githubUrl || "",
                              demoUrl: project.demoUrl || "",
                              videoUrl: project.videoUrl || "",
                            });
                          }}
                          disabled={readOnly}
                          title={readOnly ? READ_ONLY_TITLE : undefined}
                          className={btnSecondary}
                        >
                          Fix details
                        </button>
                        {project.status !== "draft" && (
                          <button
                            type="button"
                            disabled={readOnly || withdrawProject.isPending}
                            title={readOnly ? READ_ONLY_TITLE : undefined}
                            onClick={() => {
                              setActionError(null);
                              withdrawProject.mutate({
                                projectId: project.id,
                                // Forced only after the server has said what
                                // withdrawing costs.
                                force: confirming === project.id,
                              });
                              setWithdrawing(project.id);
                            }}
                            className={btnDanger}
                          >
                            {confirming === project.id
                              ? "Withdraw anyway"
                              : "Withdraw"}
                          </button>
                        )}
                      </div>
                    </div>
                  )}

                  {actionError &&
                    (editing === project.id || withdrawing === project.id) && (
                      <p
                        role="alert"
                        className="mt-3 text-[13px] leading-relaxed text-[var(--warning)]"
                      >
                        {actionError}
                      </p>
                    )}
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </main>
  );
}
