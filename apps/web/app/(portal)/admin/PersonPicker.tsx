"use client";

import { useState } from "react";
import { useDebounced } from "@/components/admin/hackathons/points/use-debounced";
import { useQuery } from "@connectrpc/connect-query";

import type { MemberServiceSearchResult } from "@query/contract/gen/query/v1/member_pb";
import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { fieldHint, fieldLabel, input, meta } from "@query/ui/classes";

export type Person = MemberServiceSearchResult;

/** The name to show for someone: the account name, else the member's own. */
export function personName(person: Person) {
  return (
    person.name ||
    `${person.firstName ?? ""} ${person.lastName ?? ""}`.trim() ||
    "Unnamed account"
  );
}

const MIN_LENGTH = 2;

/**
 * Find a person by name or email and pick them, so staff never carry an id from
 * one page to another. It is the search the Members page uses: it matches
 * accounts, so the person must have signed in to the portal at least once.
 * Picking calls `onSelect` and empties the box.
 */
export function PersonPicker({
  id,
  label,
  onSelect,
  describe,
  unavailable,
  placeholder = "Name or email",
}: {
  id: string;
  label: string;
  onSelect: (person: Person) => void;
  /** A second line for each match, e.g. their membership. */
  describe?: (person: Person) => string;
  /** A reason a match cannot be picked (shown instead of the second line). */
  unavailable?: (person: Person) => string | undefined;
  placeholder?: string;
}) {
  const [text, setText] = useState("");
  const typed = text.trim();
  const term = useDebounced(typed, 250);
  const enabled = term.length >= MIN_LENGTH;
  const search = useQuery(
    MemberService.method.adminSearch,
    { query: term, limit: 8 },
    { enabled },
  );
  // The results belong to `term`; while the box has moved on they are stale
  // and cannot be picked.
  const stale = term !== typed;
  const settled = enabled && !stale && !search.isFetching;
  const people = enabled ? (search.data?.items ?? []) : [];

  return (
    <div>
      <label htmlFor={id} className={fieldLabel}>
        {label}
      </label>
      <input
        id={id}
        type="search"
        autoComplete="off"
        spellCheck={false}
        value={text}
        onChange={(e) => setText(e.target.value)}
        placeholder={placeholder}
        aria-describedby={`${id}-hint`}
        className={`${input} min-h-11`}
      />
      <p id={`${id}-hint`} className={fieldHint}>
        They need to have signed in to the portal at least once.
      </p>

      {search.isError && (
        <p role="alert" className="mt-3 text-[13px] text-[var(--danger)]">
          The search failed. Try again in a moment.
        </p>
      )}

      {settled && people.length === 0 && !search.isError && (
        <p role="status" className="mt-3 text-[13px] text-[var(--text-muted)]">
          Nobody matches &ldquo;{term}&rdquo;.
        </p>
      )}

      {people.length > 0 && (
        <ul className="mt-3 divide-y divide-[var(--border-subtle)] border-y border-[var(--border-subtle)]">
          {people.map((person) => {
            const blocked = unavailable?.(person);
            return (
              <li key={person.userId}>
                <button
                  type="button"
                  disabled={!!blocked || stale}
                  onClick={() => {
                    onSelect(person);
                    setText("");
                  }}
                  className="flex min-h-11 w-full flex-col justify-center px-3 py-2.5 text-left transition-colors hover:bg-[var(--bg-secondary)] disabled:cursor-not-allowed disabled:opacity-60 disabled:hover:bg-transparent"
                >
                  <span className="text-[15px] font-semibold text-[var(--text-primary)]">
                    {personName(person)}
                  </span>
                  <span className={`${meta} break-all`}>
                    {person.email}
                    {(blocked ?? describe?.(person)) &&
                      ` · ${blocked ?? describe?.(person)}`}
                  </span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
