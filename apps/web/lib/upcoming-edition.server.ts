import type { MessageShape } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";
import { load } from "@/lib/rpc/server";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";

type Answer = NonNullable<
  MessageShape<typeof HackathonService.method.getUpcoming.output>["value"]
>;

/** The edition /hacklytics is about, with the dates Go always sets. */
export type UpcomingEdition = Answer & {
  startDate: Timestamp;
  endDate: Timestamp;
};

/**
 * The edition the landing page and its metadata describe, or undefined when
 * none is announced. Both ask for it in one request, so one call to Go fills
 * them. It rejects when Go fails.
 */
export async function loadUpcomingEdition(): Promise<
  UpcomingEdition | undefined
> {
  const { value } = await load(HackathonService.method.getUpcoming, {});
  return value?.startDate && value.endDate
    ? { ...value, startDate: value.startDate, endDate: value.endDate }
    : undefined;
}
