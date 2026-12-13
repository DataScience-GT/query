import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import { InitiativeServiceProposeRequestSchema } from "@query/contract/gen/query/v1/initiative_pb";

import { emptyDraft, toInput } from "../form-fields";

describe("toInput", () => {
  it("sends a typed team size as the cap", () => {
    const request = create(
      InitiativeServiceProposeRequestSchema,
      toInput({ ...emptyDraft, title: " Robot ", maxMembers: "6" }),
    );
    expect(request.title).toBe("Robot");
    expect(request.cap).toEqual({ case: "maxMembers", value: 6 });
  });

  it("sends a blank team size as uncapped, not the default team of four", () => {
    const request = create(
      InitiativeServiceProposeRequestSchema,
      toInput({ ...emptyDraft, title: "Robot" }),
    );
    expect(request.cap.case).toBe("uncapped");
  });

  it("leaves blank text fields out", () => {
    const request = create(
      InitiativeServiceProposeRequestSchema,
      toInput({ ...emptyDraft, title: "Robot", summary: "  " }),
    );
    expect(request.summary).toBeUndefined();
  });
});
