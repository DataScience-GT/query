import { BinaryWriter } from "@bufbuild/protobuf/wire";
import { Code, ConnectError } from "@connectrpc/connect";
import { errorFromJson } from "@connectrpc/connect/protocol-connect";
import { describe, expect, it } from "vitest";

import { errorText } from "../errors";

/** `buf.validate.Violations` with one `Violation.message` per entry. */
function violations(...messages: string[]) {
  const list = new BinaryWriter();
  for (const message of messages) {
    list.tag(1, 2).bytes(new BinaryWriter().tag(3, 2).string(message).finish());
  }
  return list.finish();
}

/** The error a Connect JSON client builds from Go's answer. */
function fromGo(
  message: string,
  ...details: { type: string; value: Uint8Array }[]
) {
  return errorFromJson(
    {
      code: "invalid_argument",
      message,
      details: details.map(({ type, value }) => ({
        type,
        value: Buffer.from(value).toString("base64"),
      })),
    },
    undefined,
    new ConnectError("unreadable", Code.Unknown),
  );
}

describe("errorText", () => {
  it("shows a message Go wrote as it wrote it", () => {
    const error = new ConnectError("No such event.", Code.NotFound);

    expect(errorText(error)).toBe("No such event.");
  });

  it("shows the first violation, not the wrapper's text", () => {
    const error = fromGo("validation error: ...", {
      type: "buf.validate.Violations",
      value: violations("Name is required", "Email is invalid"),
    });

    expect(errorText(error)).toBe("Name is required");
  });

  it("reads the detail as Go writes it", () => {
    // `rpc.Invalid` with two violations, one with a field path and one without,
    // marshalled by the Go service.
    const error = errorFromJson(
      {
        code: "invalid_argument",
        message: "validation error",
        details: [
          {
            type: "buf.validate.Violations",
            value:
              "CioaGkVudGVyIGEgZ2F0ZWNoLmVkdSBhZGRyZXNzKgwKChIIZ3RfZW1haWwKOBo2R2l2ZSB0aGUgbGluayBib3RoIGEgbGFiZWwgYW5kIGFuIGFkZHJlc3MsIG9yIG5laXRoZXIu",
          },
        ],
      },
      undefined,
      new ConnectError("unreadable", Code.Unknown),
    );

    expect(errorText(error)).toBe("Enter a gatech.edu address");
  });

  it("skips a violation with no message and details of another type", () => {
    const error = fromGo(
      "Request failed.",
      { type: "google.rpc.ErrorInfo", value: violations("not this") },
      {
        type: "buf.validate.Violations",
        value: violations("", "Bio is too long"),
      },
    );

    expect(errorText(error)).toBe("Bio is too long");
  });

  it("falls back to the message when the violations hold none", () => {
    const error = fromGo("Request failed.", {
      type: "buf.validate.Violations",
      value: violations(),
    });

    expect(errorText(error)).toBe("Request failed.");
  });

  it("says what a failure that is not a Connect error says", () => {
    expect(errorText(new TypeError("fetch failed"))).toBe("fetch failed");
  });
});
