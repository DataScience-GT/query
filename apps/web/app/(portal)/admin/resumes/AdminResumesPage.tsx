"use client";

import { useMemo, useState } from "react";
import { useDebounced } from "@/components/admin/hackathons/points/use-debounced";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { ResumePreview } from "@/components/portal/ResumePreview";
import { venueFormat } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { ChevronLeft, ChevronRight, Download, Search, X } from "lucide-react";

import { ResumeService } from "@query/contract/gen/query/v1/resume_pb";
import {
  adminPage,
  btnPrimary,
  btnSecondary,
  input,
  meta,
  status,
  tab,
  table,
  tableRow,
  tableWrap,
  tabList,
  td,
  textLink,
  th,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

type Scope = "members" | "all";

const PAGE_SIZE = 100;

function formatSize(bytes: number) {
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export default function AdminResumesPage() {
  const [scope, setScope] = useState<Scope>("members");
  const [search, setSearch] = useState("");
  const [offset, setOffset] = useState(0);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [preview, setPreview] = useState<{
    userId: string;
    name: string;
  } | null>(null);

  const debounced = useDebounced(search, 250).trim();

  const list = useQuery(ResumeService.method.adminList, {
    scope,
    search: debounced || undefined,
    limit: PAGE_SIZE,
    offset,
  });

  const rows = useMemo(() => list.data?.rows ?? [], [list.data]);
  const total = list.data?.total ?? 0;

  // A selection or page carried across a filter change would put people in a
  // book the list said it would not.
  const [filterShown, setFilterShown] = useState({ scope, debounced });
  if (filterShown.scope !== scope || filterShown.debounced !== debounced) {
    setFilterShown({ scope, debounced });
    setSelected(new Set());
    setPreview(null);
    setOffset(0);
  }

  const allChecked =
    rows.length > 0 && rows.every((r) => selected.has(r.userId));

  const toggle = (userId: string) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(userId)) next.delete(userId);
      else next.add(userId);
      return next;
    });
  };

  const togglePage = () => {
    setSelected((prev) => {
      const next = new Set(prev);
      for (const row of rows) {
        if (allChecked) next.delete(row.userId);
        else next.add(row.userId);
      }
      return next;
    });
  };

  const bookHref = (ids?: Set<string>) => {
    const params = new URLSearchParams({ scope });
    if (debounced) params.set("search", debounced);
    if (ids?.size) params.set("ids", [...ids].join(","));
    return `/api/resume-book?${params}`;
  };

  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        title="Resume book"
        dek="Every resume uploaded from a profile. Download a filtered set as one ZIP, with an index.csv listing who is in it."
      />

      <div className="space-y-6">
        <div>
          <div className={tabList}>
            {(
              [
                { id: "members", label: "Members" },
                { id: "all", label: "All" },
              ] as const
            ).map((option) => (
              <button
                key={option.id}
                type="button"
                onClick={() => setScope(option.id)}
                className={tab(scope === option.id)}
              >
                {option.label}
              </button>
            ))}
          </div>
          <p className={`${meta} mt-2`}>
            {scope === "members"
              ? "Active, unexpired memberships only."
              : "Everyone with a resume on file, membership or not."}
          </p>
        </div>

        <div className="relative">
          <Search
            strokeWidth={1.75}
            className="pointer-events-none absolute top-1/2 left-3.5 h-4 w-4 -translate-y-1/2 text-[var(--text-subtle)]"
          />
          <input
            type="search"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            aria-label="Search resumes"
            placeholder="Search by name, email or major…"
            className={`${input} pl-10`}
          />
        </div>

        {list.isLoading ? (
          <p className={`${meta} py-8`}>Loading…</p>
        ) : rows.length === 0 ? (
          <EmptyState
            title={
              debounced
                ? "Nobody matches that search"
                : scope === "members"
                  ? "No member resumes yet"
                  : "No resumes yet"
            }
            className="py-8"
            action={
              debounced ? (
                <button
                  type="button"
                  onClick={() => setSearch("")}
                  className={btnSecondary}
                >
                  Clear search
                </button>
              ) : undefined
            }
          >
            {debounced
              ? "Try a shorter name or another major."
              : scope === "members"
                ? "Resumes appear here once a current member adds one from their profile."
                : "Resumes appear here once members add one from their profile."}
          </EmptyState>
        ) : (
          <>
            <div className={tableWrap}>
              <table className={`${table} min-w-[640px]`}>
                <thead className="border-b border-[var(--border-subtle)]">
                  <tr>
                    <th scope="col" className={`${th} w-10`}>
                      <input
                        type="checkbox"
                        checked={allChecked}
                        onChange={togglePage}
                        aria-label="Select this page"
                        className="h-4 w-4 accent-[var(--accent)]"
                      />
                    </th>
                    {["Name", "Major", "Grad", "Status", "File"].map(
                      (heading) => (
                        <th
                          key={heading}
                          scope="col"
                          className={`${th} whitespace-nowrap`}
                        >
                          {heading}
                        </th>
                      ),
                    )}
                    <th scope="col" className={th}>
                      <span className="sr-only">Preview</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {rows.map((row) => (
                    <tr
                      key={row.userId}
                      className={`${tableRow} ${
                        preview?.userId === row.userId
                          ? "bg-[var(--bg-secondary)]"
                          : ""
                      }`}
                    >
                      <td className={td}>
                        <input
                          type="checkbox"
                          checked={selected.has(row.userId)}
                          onChange={() => toggle(row.userId)}
                          aria-label={`Include ${row.displayName}`}
                          className="h-4 w-4 accent-[var(--accent)]"
                        />
                      </td>
                      <td className={td}>
                        <p className="font-semibold text-[var(--text-primary)]">
                          {row.displayName}
                        </p>
                        <p className={meta}>{row.email}</p>
                      </td>
                      <td className={`${td} text-[var(--text-muted)]`}>
                        {row.major ?? "—"}
                      </td>
                      <td
                        className={`${td} text-[var(--text-muted)] tabular-nums`}
                      >
                        {row.graduationYear ?? "—"}
                      </td>
                      <td className={`${td} whitespace-nowrap`}>
                        <span
                          className={status(
                            row.isCurrentMember ? "success" : "neutral",
                          )}
                        >
                          {row.isCurrentMember ? "Member" : "Non-member"}
                        </span>
                      </td>
                      <td className={`${td} ${meta} whitespace-nowrap`}>
                        <span className="font-mono">
                          {formatSize(row.sizeBytes)}
                        </span>{" "}
                        · {row.uploadedAt && venueFormat(row.uploadedAt)}
                      </td>
                      <td className={td}>
                        <button
                          type="button"
                          onClick={() =>
                            setPreview(
                              preview?.userId === row.userId
                                ? null
                                : { userId: row.userId, name: row.displayName },
                            )
                          }
                          className={textLink}
                        >
                          {preview?.userId === row.userId ? "Hide" : "View"}
                        </button>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            <div className="flex items-center justify-between gap-4">
              <p className={`${meta} tabular-nums`}>
                {offset + 1}–{offset + rows.length} of {total}
              </p>
              <div className="flex items-center gap-2">
                <button
                  onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
                  disabled={offset === 0}
                  aria-label="Previous page"
                  className={btnSecondary}
                >
                  <ChevronLeft strokeWidth={1.75} className="h-4 w-4" />
                </button>
                <button
                  onClick={() => setOffset(offset + PAGE_SIZE)}
                  disabled={offset + rows.length >= total}
                  aria-label="Next page"
                  className={btnSecondary}
                >
                  <ChevronRight strokeWidth={1.75} className="h-4 w-4" />
                </button>
              </div>
            </div>
          </>
        )}

        {preview && (
          <div className="space-y-3 border-t border-[var(--border-subtle)] pt-6">
            <div className="flex items-center justify-between gap-4">
              <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                {preview.name}
              </p>
              <div className="flex items-center gap-4">
                <a
                  href={`/api/resume/${preview.userId}`}
                  target="_blank"
                  rel="noopener noreferrer"
                  className={textLink}
                >
                  Open
                </a>
                <button
                  onClick={() => setPreview(null)}
                  aria-label="Close preview"
                  className="rounded-[var(--radius-sm)] p-1.5 text-[var(--text-subtle)] transition-colors hover:bg-[var(--bg-secondary)] hover:text-[var(--text-primary)]"
                >
                  <X strokeWidth={1.75} className="h-4 w-4" />
                </button>
              </div>
            </div>
            <ResumePreview
              key={preview.userId}
              src={`/api/resume/${preview.userId}`}
              title={`${preview.name} resume`}
            />
          </div>
        )}

        {total > 0 && (
          <div className="flex flex-wrap items-center justify-between gap-4 border-t border-[var(--border-subtle)] pt-6">
            <p className={meta}>
              {selected.size > 0
                ? `${selected.size} picked`
                : "Nothing picked. The download takes everything that matches."}
            </p>
            <div className="flex flex-wrap items-center gap-3">
              {selected.size > 0 && (
                <a href={bookHref(selected)} className={btnSecondary}>
                  <Download strokeWidth={1.75} className="h-4 w-4" /> Download
                  picked ({selected.size})
                </a>
              )}
              {/* A plain link, so the browser streams gigabytes to disk rather
                  than holding the ZIP in a Blob in the tab. */}
              <a href={bookHref()} className={btnPrimary}>
                <Download strokeWidth={1.75} className="h-4 w-4" /> Download all{" "}
                {total} as ZIP
              </a>
            </div>
          </div>
        )}
      </div>
    </main>
  );
}
