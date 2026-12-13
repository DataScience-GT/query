import type { NextStepHackathon } from "@/lib/hackathon-next-step";
import type { DateLike } from "@/lib/rpc/time";
import { nextStepQueries } from "@/lib/hackathon-next-step";
import { prefetch } from "@/lib/rpc/server";

import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { JudgingHackerService } from "@query/contract/gen/query/v1/judging_hacker_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";

/**
 * Starts the next-step strip's extra reads for one registration: the ones
 * `nextStepQueries` enables, with the input `useNextStep` passes.
 */
export function nextStepReads(
  hackathon: Omit<NextStepHackathon, "startDate" | "endDate"> & {
    // Optional because a protobuf message field is; Go always sets them.
    startDate?: DateLike;
    endDate?: DateLike;
  },
  registrationStatus: string | null | undefined,
) {
  const { startDate, endDate } = hackathon;
  if (!startDate || !endDate) return;
  const needs = nextStepQueries({
    now: new Date(),
    hackathon: { ...hackathon, startDate, endDate },
    registrationStatus,
  });
  const input = { hackathonId: hackathon.id };
  if (needs.submission) {
    prefetch(TeamService.method.submissionWindow, input);
    prefetch(TeamService.method.mySubmission, input);
  }
  if (needs.judging) prefetch(JudgingHackerService.method.itinerary, input);
  if (needs.results) prefetch(HackathonContentService.method.getResults, input);
}
