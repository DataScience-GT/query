"use client";

import { downloadBlob } from "@/components/admin/download-blob";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { csvCell } from "@/lib/csv";
import { toDate } from "@/lib/rpc/time";
import { useQuery } from "@connectrpc/connect-query";
import { Download } from "lucide-react";

import { JudgeService } from "@query/contract/gen/query/v1/judge_pb";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  btnSecondary,
  meta,
  table,
  tableRow,
  tableWrap,
  td,
  textLink,
  th,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

// Leads from the public form on the Hacklytics site. AdminLayout gates this
// page to staff; the procedure is gated on the server.
export default function JudgeInterestPage() {
  const { data, isLoading, isError, refetch } = useQuery(
    JudgeService.method.interestList,
  );

  const downloadCsv = () => {
    if (!data || data.rows.length === 0) return;
    const header = [
      "Submitted",
      "Edition",
      "Name",
      "Email",
      "Company",
      "Title",
      "Expertise",
      "LinkedIn",
      "Message",
    ];
    const lines = data.rows.map((r) =>
      [
        r.createdAt ? toDate(r.createdAt).toISOString() : "",
        r.edition,
        r.name,
        r.email,
        r.company,
        r.title,
        r.expertise,
        r.linkedinUrl,
        r.message,
      ].map(csvCell),
    );
    const csv = [header.map(csvCell), ...lines]
      .map((l) => l.join(","))
      .join("\n");
    downloadBlob(
      new Blob([csv], { type: "text/csv;charset=utf-8;" }),
      "judge_interest.csv",
    );
  };

  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        back={{ href: "/admin/judging", label: "Judging" }}
        title="Judge interest"
        dek="People who filled in the short form on the Hacklytics site. They have no account yet: invite them to apply on the portal."
      />

      <section className="space-y-6">
        {isLoading ? (
          <div className="space-y-3" aria-busy="true">
            <Skeleton className="h-6 w-48" />
            <Skeleton className="h-40 w-full" />
          </div>
        ) : isError || !data ? (
          <div className="flex flex-col items-start gap-4">
            <Alert rule>Could not load the list.</Alert>
            <button
              type="button"
              onClick={() => refetch()}
              className={btnSecondary}
            >
              Try again
            </button>
          </div>
        ) : (
          <>
            <div className="flex flex-wrap items-center justify-between gap-4">
              <p className={meta} aria-live="polite">
                {data.rows.length > 0 &&
                  `${data.total} ${data.total === 1 ? "person" : "people"}, newest first${
                    data.total > data.rows.length
                      ? ` (showing ${data.rows.length})`
                      : ""
                  }`}
              </p>
              {data.rows.length > 0 && (
                <button
                  type="button"
                  onClick={downloadCsv}
                  className={btnSecondary}
                >
                  <Download
                    aria-hidden="true"
                    strokeWidth={1.75}
                    className="h-4 w-4"
                  />
                  Export CSV
                </button>
              )}
            </div>

            {data.rows.length === 0 ? (
              <EmptyState>
                Nobody yet. Submissions from the Hacklytics site appear here,
                newest first.
              </EmptyState>
            ) : (
              <div className={tableWrap}>
                <table className={`${table} min-w-[720px]`}>
                  <thead className="border-b border-[var(--border-subtle)]">
                    <tr>
                      <th scope="col" className={th}>
                        Name
                      </th>
                      <th scope="col" className={th}>
                        Company
                      </th>
                      <th scope="col" className={th}>
                        Expertise
                      </th>
                      <th scope="col" className={th}>
                        Submitted
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.rows.map((r) => (
                      <tr key={r.id} className={tableRow}>
                        <td className={`${td} align-top`}>
                          <p className="font-semibold text-[var(--text-primary)]">
                            {r.name}
                          </p>
                          <a href={`mailto:${r.email}`} className={textLink}>
                            {r.email}
                          </a>
                          {r.linkedinUrl && (
                            <>
                              {" · "}
                              <a
                                href={r.linkedinUrl}
                                target="_blank"
                                rel="noopener noreferrer"
                                className={textLink}
                              >
                                LinkedIn
                              </a>
                            </>
                          )}
                        </td>
                        <td
                          className={`${td} align-top text-[var(--text-muted)]`}
                        >
                          {r.company}
                          {r.title ? (
                            <span className="block">{r.title}</span>
                          ) : null}
                        </td>
                        <td
                          className={`${td} align-top text-[var(--text-muted)]`}
                        >
                          {r.expertise ?? "—"}
                          {r.message ? (
                            <span className="mt-1 block text-[13px] text-[var(--text-subtle)]">
                              {r.message}
                            </span>
                          ) : null}
                        </td>
                        <td
                          className={`${td} align-top whitespace-nowrap text-[var(--text-muted)] tabular-nums`}
                        >
                          {r.createdAt
                            ? toDate(r.createdAt).toLocaleString()
                            : ""}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}
      </section>
    </main>
  );
}
