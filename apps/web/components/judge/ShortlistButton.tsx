"use client";

import { errorText } from "@/lib/rpc/errors";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";

import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import { btnSecondary } from "@query/ui/classes";

import { ICON_STROKE } from "./desk";

/** The section a first shortlist tap makes, when the judge has none yet. */
export const DEFAULT_SECTION = "Shortlist";

/**
 * One tap on the evaluation sheet to put the project on the judge's private
 * shortlist, or take it off again. Pressed means it is on the list. It goes in the judge's first section, and
 * makes one if there is none; sorting into sections stays on the Shortlist
 * tab. The server takes only a project the judge has finished, so the button
 * waits for the submitted score.
 */
export function ShortlistButton({
  hackathonId,
  entryId,
  ready,
  onError,
}: {
  hackathonId: string;
  entryId: string;
  /** The judge has submitted a complete evaluation of this project. */
  ready: boolean;
  /** The reason a change did not save, or null once one does. */
  onError: (message: string | null) => void;
}) {
  const queryClient = useQueryClient();
  const list = useQuery(JudgingDeskService.method.deliberationList, {
    hackathonId,
  });
  const addSection = useMutation(
    JudgingDeskService.method.deliberationAddSection,
  );
  const add = useMutation(JudgingDeskService.method.deliberationAdd);
  const remove = useMutation(JudgingDeskService.method.deliberationRemove);

  const sections = list.data?.items ?? [];
  const row = sections
    .flatMap((section) => section.entries)
    .find((shortlisted) => shortlisted.entryId === entryId);
  const busy = addSection.isPending || add.isPending || remove.isPending;

  async function toggle() {
    onError(null);
    try {
      if (row) {
        await remove.mutateAsync({ hackathonId, rowId: row.id });
      } else {
        const sectionId =
          sections[0]?.id ??
          (
            await addSection.mutateAsync({
              hackathonId,
              title: DEFAULT_SECTION,
            })
          ).id;
        await add.mutateAsync({ hackathonId, sectionId, entryId });
      }
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgingDeskService.method.deliberationList,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
    } catch (error) {
      onError(errorText(error) || "That change did not save. Try again.");
    }
  }

  return (
    <button
      type="button"
      className={`${btnSecondary} min-h-11`}
      aria-pressed={!!row}
      disabled={(!ready && !row) || busy || list.isPending}
      title={
        !ready && !row
          ? "Submit your score first, then shortlist it."
          : undefined
      }
      onClick={() => void toggle()}
    >
      {row && (
        <Check
          className="h-4 w-4"
          strokeWidth={ICON_STROKE}
          aria-hidden="true"
        />
      )}
      Shortlist
    </button>
  );
}
