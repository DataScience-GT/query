"use client";

import { useEffect, useState } from "react";
import dynamic from "next/dynamic";
import { useRouter } from "next/navigation";
import { HackathonBans } from "@/components/admin/hackathons/HackathonBans";
// Extracted Components

import { HackathonCard } from "@/components/admin/hackathons/HackathonCard";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { adminHackathonPath } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { loginHref } from "@/lib/safe-callback";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { createConnectQueryKey, useQuery } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import { AdminService } from "@query/contract/gen/query/v1/admin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { Alert } from "@query/ui/Alert";
import { adminPage, btnPrimary, btnSecondary, meta } from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

// The create and edit forms open only on a click, so they load then. The
// browser fetches them once the page settles, so the click finds them ready.
// The wait shows in the page, where the create form will appear and where the
// edit form shows its own loading line.
function FormLoading() {
  return <Skeleton className="mt-6 h-40 rounded-[var(--radius-md)]" />;
}
const loadCreateForm = () =>
  import("@/components/admin/hackathons/CreateHackathonForm").then(
    (m) => m.CreateHackathonForm,
  );
const CreateHackathonForm = dynamic(loadCreateForm, { loading: FormLoading });
const loadEditForm = () =>
  import("@/components/admin/hackathons/EditHackathonForm").then(
    (m) => m.EditHackathonForm,
  );
const EditHackathonForm = dynamic(loadEditForm, { loading: FormLoading });
const preloadForms = () => {
  void loadCreateForm();
  void loadEditForm();
};

export default function AdminHackathonsPage() {
  const { data: session, status } = useSession();
  const router = useRouter();
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();

  const [showCreate, setShowCreate] = useState(false);
  const [editingId, setEditingId] = useState<string | null>(null);

  useEffect(() => {
    const id = window.setTimeout(preloadForms, 1000);
    return () => window.clearTimeout(id);
  }, []);

  const {
    data: hackathons,
    isLoading,
    isError,
    error,
    refetch,
  } = useQuery(HackathonService.method.listAll, undefined, {
    enabled: !!session,
  });
  // The one cross-edition line: what the club analytics page used to count
  // about hackathons, now where the editions are listed. Left out if it fails.
  const { data: totals } = useQuery(
    AdminService.method.analyticsOverview,
    undefined,
    { enabled: !!session },
  );

  if (status === "loading") return <PageLoading variant="admin" />;
  if (status === "unauthenticated") {
    router.push(loginHref());
    return null;
  }

  return (
    <>
      <main className={adminPage}>
        <PageHeader
          variant="admin"
          title="Hackathons"
          dek="Every edition, its schedule and who has signed up. Open one to review applications, check people in and run judging."
          actions={
            <button
              type="button"
              onClick={() => setShowCreate(true)}
              disabled={readOnly}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={btnPrimary}
            >
              New hackathon
            </button>
          }
        />
        {totals && (
          <p className={`-mt-4 mb-8 tabular-nums md:-mt-6 ${meta}`}>
            {totals.totalHackathons} open or live · {totals.totalParticipants}{" "}
            registered across editions · {totals.badgeScansToday} badge scans
            today
          </p>
        )}

        {showCreate && (
          <CreateHackathonForm
            onClose={() => setShowCreate(false)}
            onCreated={(row) => {
              setShowCreate(false);
              queryClient.invalidateQueries({
                queryKey: createConnectQueryKey({
                  schema: HackathonService.method.listAll,
                  cardinality: undefined,
                }),
              });
              // Straight into the new edition's dashboard, where its
              // schedule, applications and judging are set up.
              router.push(adminHackathonPath(row.name, row.id));
            }}
          />
        )}

        {editingId && (
          <EditHackathonForm
            hackathonId={editingId}
            onClose={() => setEditingId(null)}
            onSaved={() => {
              // The form seeds itself from getById; left cached, reopening it
              // shows the old values and a second save writes them back.
              queryClient.invalidateQueries({
                queryKey: createConnectQueryKey({
                  schema: HackathonService.method.getById,
                  input: { id: editingId },
                  cardinality: undefined,
                }),
              });
              setEditingId(null);
              queryClient.invalidateQueries({
                queryKey: createConnectQueryKey({
                  schema: HackathonService.method.listAll,
                  cardinality: undefined,
                }),
              });
            }}
          />
        )}

        <div className="mt-10">
          {/* Checked before the skeleton: a failed query leaves data
              undefined, which used to hold the skeleton up forever. */}
          {isError ? (
            <div className="flex flex-col items-start gap-4 border-t border-[var(--border-subtle)] pt-6">
              <Alert>Couldn&apos;t load hackathons. {errorText(error)}</Alert>
              <button
                type="button"
                onClick={() => refetch()}
                className={btnSecondary}
              >
                Try again
              </button>
            </div>
          ) : isLoading || hackathons === undefined ? (
            <div className="space-y-6">
              {[1, 2, 3].map((n) => (
                <Skeleton key={n} className="h-72 rounded-[var(--radius-md)]" />
              ))}
            </div>
          ) : hackathons.items.length === 0 ? (
            <EmptyState
              className="border-t border-[var(--border-subtle)] pt-6"
              action={
                <button
                  type="button"
                  onClick={() => setShowCreate(true)}
                  disabled={readOnly}
                  title={readOnly ? READ_ONLY_TITLE : undefined}
                  className={btnSecondary}
                >
                  Create the first one
                </button>
              }
            >
              No hackathons yet. Each edition you create will be listed here.
            </EmptyState>
          ) : (
            <div className="space-y-8">
              {hackathons.items.map((h) => {
                return (
                  <HackathonCard
                    key={h.id}
                    hackathon={h}
                    onEdit={() => setEditingId(h.id)}
                    onStatusChange={(_newStatus) => {
                      queryClient.invalidateQueries({
                        queryKey: createConnectQueryKey({
                          schema: HackathonService.method.listAll,
                          cardinality: undefined,
                        }),
                      });
                    }}
                  />
                );
              })}
            </div>
          )}

          <HackathonBans />
        </div>
      </main>
    </>
  );
}
