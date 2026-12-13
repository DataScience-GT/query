import { describe, expect, it } from "vitest";
import {
  judgePassPayload,
  parsePass,
  readPass,
  volunteerPassPayload,
} from "../pass";

const HACKATHON = "6f1c2a9e-3b7d-4e21-9a55-0c8d7e4b2f10";
const PARTICIPANT = "1b2c3d4e-5f60-4718-8a9b-0c1d2e3f4a5b";
const JUDGE = "2c3d4e5f-6071-4829-8b0c-1d2e3f4a5b6c";
const APPLICATION = "3d4e5f60-7182-493a-8c1d-2e3f4a5b6c7d";

const pass = (fields: Record<string, unknown>) => JSON.stringify(fields);

describe("readPass", () => {
  it("reads the participant off a pass for this edition", () => {
    expect(
      readPass(
        pass({ type: "CHECK_IN", hackathonId: HACKATHON, participantId: PARTICIPANT }),
        HACKATHON,
      ),
    ).toEqual({ participantId: PARTICIPANT });
  });

  it("refuses a pass from another edition", () => {
    const result = readPass(
      pass({
        type: "CHECK_IN",
        hackathonId: "00000000-0000-4000-8000-000000000000",
        participantId: PARTICIPANT,
      }),
      HACKATHON,
    );
    expect(result).toEqual({ error: "That pass is for a different hackathon." });
  });

  it("refuses anything that is not a pass", () => {
    for (const raw of [
      "https://example.com",
      "",
      "null",
      "42",
      pass({ type: "EVENT", hackathonId: HACKATHON, participantId: PARTICIPANT }),
      pass({ type: "CHECK_IN", hackathonId: HACKATHON }),
      pass({ type: "CHECK_IN", hackathonId: HACKATHON, participantId: 7 }),
    ]) {
      expect(readPass(raw, HACKATHON)).toHaveProperty("error");
    }
  });

  it("turns a judge or volunteer pass away at the store table", () => {
    for (const raw of [
      judgePassPayload(HACKATHON, JUDGE),
      volunteerPassPayload(HACKATHON, APPLICATION),
    ]) {
      expect(readPass(raw, HACKATHON)).toHaveProperty("error");
    }
  });
});

describe("parsePass", () => {
  it("tells a hacker, a judge and a volunteer apart", () => {
    expect(
      parsePass(
        pass({ type: "CHECK_IN", hackathonId: HACKATHON, participantId: PARTICIPANT }),
        HACKATHON,
      ),
    ).toEqual({ kind: "hacker", participantId: PARTICIPANT });
    expect(parsePass(judgePassPayload(HACKATHON, JUDGE), HACKATHON)).toEqual({
      kind: "judge",
      judgeId: JUDGE,
    });
    expect(
      parsePass(volunteerPassPayload(HACKATHON, APPLICATION), HACKATHON),
    ).toEqual({ kind: "volunteer", applicationId: APPLICATION });
  });

  it("refuses a judge or volunteer pass from another edition", () => {
    const other = "00000000-0000-4000-8000-000000000000";
    for (const raw of [
      judgePassPayload(other, JUDGE),
      volunteerPassPayload(other, APPLICATION),
    ]) {
      expect(parsePass(raw, HACKATHON)).toEqual({
        error: "That pass is for a different hackathon.",
      });
    }
  });

  it("refuses a pass missing its own id or carrying another type's", () => {
    for (const raw of [
      pass({ type: "JUDGE_CHECK_IN", hackathonId: HACKATHON }),
      pass({ type: "JUDGE_CHECK_IN", hackathonId: HACKATHON, participantId: PARTICIPANT }),
      pass({ type: "VOLUNTEER_CHECK_IN", hackathonId: HACKATHON, judgeId: JUDGE }),
      pass({ type: "VOLUNTEER_CHECK_IN", hackathonId: HACKATHON, applicationId: 7 }),
      pass({ type: "CHECK_IN", hackathonId: HACKATHON, judgeId: JUDGE }),
      pass({ type: "JUDGE_CHECK_IN", judgeId: JUDGE }),
      pass({ type: "constructor", hackathonId: HACKATHON }),
    ]) {
      expect(parsePass(raw, HACKATHON)).toHaveProperty("error");
    }
  });
});
