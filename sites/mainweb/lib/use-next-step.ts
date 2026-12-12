"use client";

import {
  discordStep,
  hackathonNextStep,
  isAdmitted,
  nextStepQueries,
  projectSubmitted,
} from "@/lib/hackathon-next-step";
import type { NextStepHackathon } from "@/lib/hackathon-next-step";
import { useQuery } from "@connectrpc/connect-query";
import { DiscordService } from "@query/contract/gen/query/v1/discord_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import { JudgingHackerService } from "@query/contract/gen/query/v1/judging_hacker_pb";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";

const NO_QUERIES = { submission: false, judging: false, results: false };

/**
 * A registered hacker's next step, with the extra reads it needs. Each read is
 * held back until the step can use it (`nextStepQueries`), so a guest, or a
 * hacker whose event has not begun, pays for none of them. `step` stays null
 * while any read is in flight, so the strip never shows a step it is about to
 * take back ("Submit" to somebody who already has).
 */
export function useNextStep({
  now,
  hackathon,
  registration,
  enabled = true,
}: {
  now: Date;
  hackathon: NextStepHackathon | undefined;
  registration: { registrationStatus: string; teamId?: string | null } | undefined;
  enabled?: boolean;
}) {
  const needs =
    hackathon && registration
      ? nextStepQueries({
          now,
          hackathon,
          registrationStatus: registration.registrationStatus,
        })
      : NO_QUERIES;
  const hackathonId = hackathon?.id ?? "";
  const discord = useQuery(
    DiscordService.method.myDiscord,
    { hackathonId },
    { enabled: enabled && isAdmitted(registration?.registrationStatus) },
  );
  const submissionWindow = useQuery(
    TeamService.method.submissionWindow,
    { hackathonId },
    { enabled: enabled && needs.submission },
  );
  const mySubmission = useQuery(
    TeamService.method.mySubmission,
    { hackathonId },
    { enabled: enabled && needs.submission },
  );
  const itinerary = useQuery(
    JudgingHackerService.method.itinerary,
    { hackathonId },
    { enabled: enabled && needs.judging },
  );
  const results = useQuery(
    HackathonContentService.method.getResults,
    { hackathonId },
    { enabled: enabled && needs.results },
  );
  const loading =
    submissionWindow.isLoading ||
    mySubmission.isLoading ||
    itinerary.isLoading ||
    results.isLoading ||
    discord.isLoading;
  const step =
    hackathon && registration && !loading
      ? hackathonNextStep({
          now,
          hackathon,
          registrationStatus: registration.registrationStatus,
          hasTeam: !!registration.teamId,
          submissionWindow: submissionWindow.data,
          submitted: projectSubmitted(mySubmission.data?.value),
          itinerary: itinerary.data,
          resultsPublished: (results.data?.items.length ?? 0) > 0,
          discord: discordStep(discord.data),
        })
      : null;
  return { step, loading, discord: discord.data };
}
