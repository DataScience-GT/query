import { describe, expect, it } from "vitest";

import { clubCheckInUrl, parseScannedCode } from "../club-checkin-code";

const CODE = "3f2b8a1e-5c7d-4e90-8b21-6a4d9c0e1f37";

describe("clubCheckInUrl", () => {
  it("builds the link the door QR encodes", () => {
    expect(clubCheckInUrl("https://portal.example", CODE)).toBe(
      `https://portal.example/checkin?code=${CODE}`,
    );
  });
});

describe("parseScannedCode", () => {
  it("reads the link a door QR encodes", () => {
    expect(
      parseScannedCode(clubCheckInUrl("https://portal.example", CODE)),
    ).toEqual({ kind: "club", code: CODE });
  });

  it("reads a link from any origin, so a preview build's printed codes still work", () => {
    expect(
      parseScannedCode(`http://localhost:3001/checkin/?code=${CODE}`),
    ).toEqual({ kind: "club", code: CODE });
  });

  it("still reads the bare code that older printed QRs hold", () => {
    expect(parseScannedCode(CODE)).toEqual({ kind: "club", code: CODE });
  });

  it("trims stray whitespace around a scan", () => {
    expect(parseScannedCode(`  ${CODE}\n`)).toEqual({
      kind: "club",
      code: CODE,
    });
  });

  it("refuses a hackathon check-in link instead of acting on it", () => {
    expect(
      parseScannedCode(
        "https://portal.example/hackathons/hacklytics-2027/checkin?code=ABC123",
      ),
    ).toEqual({ kind: "hackathon" });
    expect(
      parseScannedCode(
        "https://portal.example/hackathons/hacklytics-2027/checkin/",
      ),
    ).toEqual({ kind: "hackathon" });
  });

  it("does not take a hackathon link for a club one when it carries a club-looking code", () => {
    expect(
      parseScannedCode(
        `https://portal.example/hackathons/abc/checkin?code=${CODE}`,
      ),
    ).toEqual({ kind: "hackathon" });
  });

  it("treats a short hackathon-style code, a missing code and other links as unknown", () => {
    expect(parseScannedCode("ABC123")).toEqual({ kind: "unknown" });
    expect(parseScannedCode("https://portal.example/checkin")).toEqual({
      kind: "unknown",
    });
    expect(
      parseScannedCode("https://portal.example/checkin?code=not-a-code"),
    ).toEqual({ kind: "unknown" });
    expect(parseScannedCode(`https://example.com/other?code=${CODE}`)).toEqual({
      kind: "unknown",
    });
    expect(parseScannedCode("")).toEqual({ kind: "unknown" });
  });
});
