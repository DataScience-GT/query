import { useQuery } from "@connectrpc/connect-query";

import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";

/**
 * The presentations organizers assigned to this judge. The desk, the itinerary
 * and the project list all read it; the same query key means one request,
 * not three.
 */
export function useItinerary(hackathonId: string, enabled = true) {
  return useQuery(
    JudgingDeskService.method.itinerary,
    { hackathonId },
    { enabled, refetchInterval: 15_000 },
  );
}
