import type { NextStepHackathon } from "@/lib/hackathon-next-step";
import type { DateLike } from "@/lib/rpc/time";
import { nextStepQueries } from "@/lib/hackathon-next-step";
import { load } from "@/lib/rpc/server";

import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { JudgingHackerService } from "@query/contract/gen/query/v1/judging_hacker_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";

/**
 * The next-step reads for one registration, awaited. `nextStepReads` starts
 * the same reads and lets them stream; a page that draws from them (the Home
 * panel, the edition's status line) needs them in the HTML it renders, or the
 * browser hydrates a different tree than the server sent. A read that fails
 * is left out and the page asks again in the browser.
 */
export async function loadNextStepReads(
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
  await Promise.allSettled([
    needs.submission && load(TeamService.method.submissionWindow, input),
    needs.submission && load(TeamService.method.mySubmission, input),
    needs.judging && load(JudgingHackerService.method.itinerary, input),
    needs.results && load(HackathonContentService.method.getResults, input),
  ]);
}
