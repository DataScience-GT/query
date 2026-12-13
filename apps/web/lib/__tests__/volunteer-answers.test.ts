import { create } from "@bufbuild/protobuf";
import type { MessageInitShape } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";

import { VolunteerServiceAnswersSchema } from "@query/contract/gen/query/v1/volunteer_pb";
import {
  VOLUNTEER_AFFILIATIONS,
  VOLUNTEER_BLOCKS,
  VOLUNTEER_SHIRT_SIZES,
} from "@/lib/db-constants";

import { volunteerAnswers } from "../volunteer-answers";

const answers = (
  over: MessageInitShape<typeof VolunteerServiceAnswersSchema>,
) =>
  create(VolunteerServiceAnswersSchema, {
    affiliation: VOLUNTEER_AFFILIATIONS[0].id,
    acknowledged: true,
    ...over,
  });

describe("volunteerAnswers", () => {
  it("reads an in-person application, keeping only values the shared lists know", () => {
    const read = volunteerAnswers(
      answers({
        mode: "in_person",
        phone: "4045550100",
        shirtSize: VOLUNTEER_SHIRT_SIZES[0],
        availability: [VOLUNTEER_BLOCKS[0].id, "not-a-block"],
      }),
    );
    expect(read).toMatchObject({
      mode: "in_person",
      phone: "4045550100",
      availability: [VOLUNTEER_BLOCKS[0].id],
    });
  });

  it("refuses an answer the mode cannot stand on", () => {
    expect(
      volunteerAnswers(answers({ mode: "in_person", shirtSize: "" })),
    ).toBeNull();
    expect(volunteerAnswers(answers({ mode: "sideways" }))).toBeNull();
    expect(
      volunteerAnswers(answers({ mode: "online", affiliation: "nobody" })),
    ).toBeNull();
  });
});
