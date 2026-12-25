"use client";

import { useState } from "react";
import Link from "next/link";
import {
  InitiativeChip,
  initiativeState,
  seatLabel,
} from "@/components/portal/initiatives/chips";
import {
  draftFrom,
  InitiativeFields,
  toInput,
} from "@/components/portal/initiatives/form-fields";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { StickyActions } from "@/components/portal/StickyActions";
import { termLabel } from "@/lib/public-events";
import { errorText as errorMessage } from "@/lib/rpc/errors";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { Code } from "@connectrpc/connect";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import type { InitiativeServiceListMineResponse } from "@query/contract/gen/query/v1/initiative_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnPrimary,
  btnSecondary,
  chip,
  itemTitle,
  label,
  meta,
  page,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

type LeadInitiative = InitiativeServiceListMineResponse["items"][number];

const statuses = [
  { value: "draft", label: "Draft" },
  { value: "open", label: "Open" },
  { value: "closed", label: "Closed" },
] as const;

const errorText = "text-sm text-[var(--danger)]";
const quietAction =
  "inline-flex min-h-11 items-center text-sm font-semibold text-[var(--text-subtle)] transition-colors hover:text-[var(--text-primary)] disabled:opacity-50";

function InitiativeForm({
  initiative,
  onDone,
}: {
  initiative?: LeadInitiative;
  onDone: () => void;
}) {
  const queryClient = useQueryClient();
  const [error, setError] = useState<string | null>(null);
  const [draft, setDraft] = useState(() => draftFrom(initiative));

  const done = async () => {
    await queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: InitiativeService.method.listMine,
        cardinality: undefined,
      }),
    });
    onDone();
  };

  const create = useMutation(InitiativeService.method.create, {
    onSuccess: done,
    onError: (e) => setError(errorMessage(e)),
  });
  const update = useMutation(InitiativeService.method.update, {
    onSuccess: done,
    onError: (e) => setError(errorMessage(e)),
  });
  const pending = create.isPending || update.isPending;

  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        setError(null);
        const values = toInput(draft);
        if (initiative) update.mutate({ ...values, id: initiative.id });
        else create.mutate(values);
      }}
    >
      <h2 className={`${itemTitle} mb-4`}>
        {initiative ? `Edit ${initiative.title}` : "New project"}
      </h2>

      <InitiativeFields draft={draft} onChange={setDraft} />

      {error && <p className={`${errorText} mt-3`}>{error}</p>}

      {!initiative && (
        <p className={`${meta} mt-3`}>
          It starts as a draft. Nothing reaches members until you open it.
        </p>
      )}

      <StickyActions className="mt-5">
        <button
          type="submit"
          disabled={pending}
          className={`min-h-11 ${btnPrimary}`}
        >
          {pending ? "Saving…" : initiative ? "Save changes" : "Create draft"}
        </button>
        <button
          type="button"
          onClick={onDone}
          className={`min-h-11 ${btnSecondary}`}
        >
          Cancel
        </button>
      </StickyActions>
    </form>
  );
}

function InitiativeRow({ initiative }: { initiative: LeadInitiative }) {
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [confirmArchive, setConfirmArchive] = useState(false);

  // The applicants screen reads getById, so invalidating only the list leaves
  // it serving a stale initiative.
  const refresh = async () => {
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: InitiativeService.method.listMine,
          cardinality: undefined,
        }),
      }),
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: InitiativeService.method.getById,
          input: { id: initiative.id },
          cardinality: undefined,
        }),
      }),
    ]);
  };

  const setStatus = useMutation(InitiativeService.method.setStatus, {
    onSuccess: refresh,
  });
  const archive = useMutation(InitiativeService.method.setArchived, {
    onSuccess: refresh,
  });

  if (editing) {
    return (
      <InitiativeForm
        initiative={initiative}
        onDone={() => setEditing(false)}
      />
    );
  }

  const state = initiativeState(initiative);
  const archived = state === "archived";

  return (
    <>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <h3 className={itemTitle}>{initiative.title}</h3>
            <InitiativeChip state={state} />
          </div>
          {initiative.summary && (
            <p className={`${body} mt-1`}>{initiative.summary}</p>
          )}
          <p className={`${meta} mt-1`}>
            {seatLabel(initiative.accepted, initiative.maxMembers)}
            {initiative.pending > 0
              ? ` · ${initiative.pending} waiting on you`
              : " · nobody waiting"}
          </p>
          {!initiative.isMine && (
            <p className={`${meta} mt-1`}>Led by {initiative.leaderName}</p>
          )}
        </div>

        <Link
          href={`/lead/${initiative.id}`}
          className={`${initiative.pending > 0 ? btnSecondary : textLink} min-h-11 shrink-0`}
        >
          {initiative.pending > 0
            ? `Review ${initiative.pending} application${initiative.pending === 1 ? "" : "s"}`
            : "Applications"}
        </Link>
      </div>

      <div className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-3">
        <div
          role="group"
          aria-label="Status"
          className="flex flex-wrap items-center gap-2"
        >
          <span className={label}>Status</span>
          {statuses.map((option) => (
            <button
              key={option.value}
              type="button"
              aria-pressed={initiative.status === option.value}
              disabled={archived || setStatus.isPending}
              onClick={() =>
                setStatus.mutate({ id: initiative.id, status: option.value })
              }
              className={`${chip(initiative.status === option.value)} min-h-11 disabled:cursor-not-allowed disabled:opacity-40 md:min-h-0`}
            >
              {option.label}
            </button>
          ))}
        </div>

        <button
          type="button"
          onClick={() => setEditing(true)}
          className={`min-h-11 ${textLink}`}
        >
          Edit
        </button>

        <div className="flex flex-wrap items-center gap-3 sm:ml-auto">
          {confirmArchive ? (
            <>
              <span className="text-sm text-[var(--text-muted)]">
                {archived ? "Restore this project?" : "Archive this project?"}
              </span>
              <button
                type="button"
                onClick={() => {
                  archive.mutate({
                    id: initiative.id,
                    archived: !archived,
                  });
                  setConfirmArchive(false);
                }}
                className={archived ? btnSecondary : btnDanger}
              >
                {archived ? "Restore" : "Archive"}
              </button>
              <button
                type="button"
                onClick={() => setConfirmArchive(false)}
                className={`min-h-11 ${btnSecondary}`}
              >
                Cancel
              </button>
            </>
          ) : (
            <button
              type="button"
              onClick={() => setConfirmArchive(true)}
              className={quietAction}
            >
              {archived ? "Restore" : "Archive"}
            </button>
          )}
        </div>
      </div>

      {(setStatus.error ?? archive.error) && (
        <p className={`${errorText} mt-3`}>
          {errorMessage(setStatus.error ?? archive.error)}
        </p>
      )}
    </>
  );
}

export default function LeadPage() {
  const { data: session, status } = useSession();
  // Queries wait on the session, so a signed-out visitor otherwise sits on
  // the loading screen forever.
  useLoginRedirect(status);
  const [creating, setCreating] = useState(false);

  const listing = useQuery(InitiativeService.method.listMine, undefined, {
    enabled: !!session,
  });

  if (status === "loading" || listing.isPending) return <PageLoading />;

  if (listing.error) {
    const forbidden = listing.error.code === Code.PermissionDenied;
    return (
      <main className={page}>
        <PageHeader
          title="Projects you lead"
          dek={
            forbidden
              ? "This page is for project leaders. Pitch a project from the club projects page. If it is approved, you lead it and manage it here."
              : undefined
          }
        />
        {!forbidden && (
          <div className="flex flex-wrap items-center gap-3">
            <Alert>{errorMessage(listing.error)}</Alert>
            <button
              type="button"
              onClick={() => void listing.refetch()}
              className={`min-h-11 ${btnSecondary}`}
            >
              Retry
            </button>
          </div>
        )}
        <Link href="/initiatives" className={`${textLink} mt-6 min-h-11`}>
          Browse club projects instead
        </Link>
      </main>
    );
  }

  const initiatives = listing.data?.items ?? [];
  const waiting = initiatives.reduce((total, row) => total + row.pending, 0);
  const season = listing.data;

  return (
    <main className={page}>
      <PageHeader
        title="Projects you lead"
        kicker={
          waiting > 0
            ? `${waiting} application${waiting === 1 ? "" : "s"} waiting on you`
            : undefined
        }
        dek="Open a project to members, review who applies, and keep the team list current."
        actions={
          !creating ? (
            <button
              type="button"
              onClick={() => setCreating(true)}
              className={`${btnPrimary} min-h-11`}
            >
              New project
            </button>
          ) : undefined
        }
      />

      {season?.term && !season.open && (
        <p className={`${body} mb-6 max-w-2xl`}>
          Members see open projects once an admin opens {termLabel(season.term)}{" "}
          projects.
        </p>
      )}

      {creating && (
        <section className="mb-10 border-t border-[var(--border-subtle)] pt-6">
          <InitiativeForm onDone={() => setCreating(false)} />
        </section>
      )}

      {initiatives.length > 0 ? (
        <ul className="border-t border-[var(--border-subtle)]">
          {initiatives.map((initiative) => (
            <li
              key={initiative.id}
              className="border-b border-[var(--border-subtle)] py-6"
            >
              <InitiativeRow initiative={initiative} />
            </li>
          ))}
        </ul>
      ) : (
        !creating && (
          <EmptyState
            className="max-w-xl border-t border-[var(--border-subtle)] pt-6"
            action={
              <button
                type="button"
                onClick={() => setCreating(true)}
                className={`min-h-11 ${textLink}`}
              >
                Start a draft
              </button>
            }
          >
            You have no projects yet. A new one starts as a draft, so you can
            write it up now and open it to members when you are ready.
          </EmptyState>
        )
      )}
    </main>
  );
}
