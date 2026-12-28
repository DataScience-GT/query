"use client";

import { useState } from "react";
import { Check, X } from "lucide-react";
import { READ_ONLY_TITLE } from "@/lib/use-portal-context";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnSecondary,
  meta,
  status,
} from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";
import { pointsLabel } from "@/components/hackathon/points/format";
import { useDebounced } from "./use-debounced";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { useQueryClient } from "@tanstack/react-query";
import { errorText } from "@/lib/rpc/errors";

const rowClass =
  "flex min-h-11 w-full items-center justify-between gap-3 border-b border-[var(--border-subtle)] px-1 py-2.5";

function PersonLabel({ name, email }: { name: string; email: string }) {
  return (
    <span className="min-w-0">
      <span className="block truncate text-[15px] text-[var(--text-primary)]">
        {name}
      </span>
      <span className={`block truncate ${meta}`}>{email}</span>
    </span>
  );
}

/**
 * The station for people without a phone: find them by name or email and
 * tap. Tapping a name checks them into the event only once they have arrived.
 * Admitting somebody to the hackathon is its own button, pressed after their
 * photo ID has been looked at, because a name in a search box is not proof
 * they are who they say.
 */
export function ManualCheckIn({
  hackathonId,
  eventId,
  readOnly,
  onCheckedIn,
}: {
  hackathonId: string;
  eventId: string;
  readOnly: boolean;
  /** Given who arrived, when the check-in also admitted them. */
  onCheckedIn: (arrivedId?: string) => void;
}) {
  const queryClient = useQueryClient();
  const [query, setQuery] = useState("");
  const term = useDebounced(query.trim(), 300);
  const searching = term.length >= 2;
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string } | null>(
    null,
  );

  const results = useQuery(
    HackathonCheckInService.method.searchEventCheckIn,
    { hackathonId, eventId, query: term },
    { enabled: searching },
  );

  const admit = useMutation(HackathonCheckInService.method.admit, {
    onSuccess: (result, input) => {
      setOutcome({
        ok: true,
        text:
          result.pointsAwarded > 0
            ? `${result.name} is admitted and checked into ${result.eventName}, ${pointsLabel(result.pointsAwarded)}.`
            : `${result.name} is admitted and checked into ${result.eventName}.`,
      });
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonCheckInService.method.searchEventCheckIn,
          input: { hackathonId, eventId },
          cardinality: undefined,
        }),
      });
      onCheckedIn(input.participantId);
    },
    onError: (error) =>
      setOutcome({
        ok: false,
        text: errorText(error) || "That admission did not go through.",
      }),
  });

  const checkIn = useMutation(
    HackathonCheckInService.method.manualEventCheckIn,
    {
      onSuccess: (result) => {
        setOutcome({
          ok: true,
          text:
            result.pointsAwarded > 0
              ? `${result.name} is checked into ${result.eventName}, ${pointsLabel(result.pointsAwarded)}.`
              : `${result.name} is checked into ${result.eventName}.`,
        });
        void queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonCheckInService.method.searchEventCheckIn,
            input: { hackathonId, eventId },
            cardinality: undefined,
          }),
        });
        onCheckedIn();
      },
      onError: (error) =>
        setOutcome({
          ok: false,
          text: errorText(error) || "That check-in did not go through.",
        }),
    },
  );

  return (
    <div className="space-y-3">
      <FormInput
        label="Name or email"
        id="manual-check-in-search"
        type="search"
        autoComplete="off"
        spellCheck={false}
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder="Ada or ada@gatech.edu"
        // On a phone the field rises to the top, above the keyboard, with the
        // first results beneath it. Touch only: with a
        // mouse there is no keyboard to clear, and the page would jump.
        onFocus={(e) => {
          if (window.matchMedia("(pointer: coarse)").matches)
            e.currentTarget.scrollIntoView({
              block: "start",
              behavior: "smooth",
            });
        }}
        className="scroll-mt-6 min-h-11"
        hint="Check photo ID before Admit."
      />

      {outcome && (
        <p
          role={outcome.ok ? "status" : "alert"}
          className="flex items-start gap-2 text-[15px] leading-snug text-[var(--text-primary)]"
        >
          {outcome.ok ? (
            <Check
              aria-hidden="true"
              strokeWidth={1.75}
              className="mt-0.5 h-5 w-5 shrink-0 text-[var(--success)]"
            />
          ) : (
            <X
              aria-hidden="true"
              strokeWidth={1.75}
              className="mt-0.5 h-5 w-5 shrink-0 text-[var(--danger)]"
            />
          )}
          <span>{outcome.text}</span>
        </p>
      )}

      {searching &&
        (results.isLoading ? (
          <p className={meta}>Searching…</p>
        ) : results.isError ? (
          <Alert>
            {(results.error ? errorText(results.error) : "") ||
              "Search failed. Try again."}
          </Alert>
        ) : (results.data?.items.length ?? 0) === 0 ? (
          <p className={body}>
            Nobody accepted matches &ldquo;{term}&rdquo;. Try part of their
            email.
          </p>
        ) : (
          <ul className="border-t border-[var(--border-subtle)]">
            {results.data?.items.map((person) => {
              const arrived = person.registrationStatus === "checked_in";
              const busy =
                checkIn.isPending &&
                checkIn.variables?.participantId === person.id;
              const admitting =
                admit.isPending && admit.variables?.participantId === person.id;
              return (
                <li key={person.id}>
                  {person.checkedIntoEvent ? (
                    // Not a disabled button: the portal dims every :disabled to
                    // half, which made the finished state look unavailable.
                    <div className={rowClass}>
                      <PersonLabel name={person.name} email={person.email} />
                      <span className={`shrink-0 ${status("success")}`}>
                        Checked in
                      </span>
                    </div>
                  ) : arrived ? (
                    <button
                      type="button"
                      disabled={readOnly || checkIn.isPending}
                      title={readOnly ? READ_ONLY_TITLE : undefined}
                      onClick={() => {
                        setOutcome(null);
                        checkIn.mutate({
                          hackathonId,
                          eventId,
                          participantId: person.id,
                        });
                      }}
                      className={`${rowClass} text-left transition-colors enabled:hover:bg-[var(--bg-secondary)] disabled:cursor-default focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent`}
                    >
                      <PersonLabel name={person.name} email={person.email} />
                      <span className="inline-flex min-h-11 shrink-0 items-center rounded-[var(--radius-sm)] border border-[var(--border-medium)] px-4 text-sm font-semibold text-[var(--text-primary)]">
                        {busy ? "Checking in…" : "Check in"}
                      </span>
                    </button>
                  ) : (
                    // The row is not a button: the admit control sits inside it.
                    <div className={rowClass}>
                      <PersonLabel name={person.name} email={person.email} />
                      <button
                        type="button"
                        disabled={readOnly || admit.isPending}
                        title={readOnly ? READ_ONLY_TITLE : undefined}
                        onClick={async () => {
                          if (
                            !(await confirmDialog(
                              `Admit ${person.name}?\n\nOnly do this after checking their photo ID. It checks them into the hackathon and into this event.`,
                            ))
                          )
                            return;
                          setOutcome(null);
                          admit.mutate({
                            hackathonId,
                            eventId,
                            participantId: person.id,
                          });
                        }}
                        className={`shrink-0 ${btnSecondary}`}
                      >
                        {admitting ? "Admitting…" : "Admit"}
                      </button>
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        ))}
    </div>
  );
}
