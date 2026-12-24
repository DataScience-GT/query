import { createServer } from "node:net";
import type { Server } from "node:net";
import nodemailer from "nodemailer";
import { afterEach, describe, expect, it } from "vitest";
import {
  classifyMailError,
  isDailyQuota,
  isMailLimited,
} from "../mail-limit";

// What the server answers at each step. The first line of a reply decides the
// outcome, so a multi-line reply (`550-...` then `550 ...`) is written as Gmail
// writes it.
type Script = Partial<
  Record<"greeting" | "auth" | "mail" | "rcpt" | "data", string>
>;

let server: Server | undefined;

afterEach(() => {
  server?.close();
  server = undefined;
});

// A real SMTP conversation over a socket, so the errors classified below are
// the ones nodemailer builds from a server's reply, not a guess at their shape.
async function sendThrough(script: Script) {
  const listener = createServer((socket) => {
    let inData = false;
    socket.write(script.greeting ?? "220 test ESMTP\r\n");
    if (script.greeting?.startsWith("4")) return void socket.end();
    socket.on("data", (chunk) => {
      for (const line of chunk.toString().split("\r\n").filter(Boolean)) {
        if (inData) {
          if (line === ".") {
            inData = false;
            socket.write(script.data ?? "250 2.0.0 OK\r\n");
          }
          continue;
        }
        if (/^EHLO/i.test(line)) {
          socket.write("250-test\r\n250-AUTH PLAIN\r\n250 8BITMIME\r\n");
        } else if (/^AUTH/i.test(line)) {
          socket.write(script.auth ?? "235 2.7.0 Accepted\r\n");
        } else if (/^MAIL FROM/i.test(line)) {
          socket.write(script.mail ?? "250 2.1.0 OK\r\n");
        } else if (/^RCPT TO/i.test(line)) {
          socket.write(script.rcpt ?? "250 2.1.5 OK\r\n");
        } else if (/^DATA/i.test(line)) {
          inData = true;
          socket.write("354 Go ahead\r\n");
        } else if (/^QUIT/i.test(line)) {
          socket.end("221 Bye\r\n");
        }
      }
    });
    socket.on("error", () => undefined);
  });
  server = listener;
  await new Promise<void>((resolve) => listener.listen(0, "127.0.0.1", resolve));
  const { port } = listener.address() as { port: number };

  const transport = nodemailer.createTransport({
    host: "127.0.0.1",
    port,
    ignoreTLS: true,
    auth: { user: "club@example.com", pass: "not-a-real-password" },
  });
  try {
    await transport.sendMail({
      from: "club@example.com",
      to: "ada@example.com",
      subject: "Hello",
      text: "Hello",
    });
    return undefined;
  } catch (error) {
    return error;
  } finally {
    transport.close();
  }
}

describe("classifyMailError, on the errors nodemailer raises", () => {
  it("calls Gmail's daily sending quota limited", async () => {
    const error = await sendThrough({
      mail:
        "550-5.4.5 Daily user sending quota exceeded. For more information on Gmail\r\n" +
        "550 5.4.5 sending limits go to https://support.google.com/a/answer/166852 - gsmtp\r\n",
    });
    expect(error).toMatchObject({ responseCode: 550, command: "MAIL FROM" });
    expect(classifyMailError(error)).toBe("limited");
  });

  it("calls the same quota limited when it arrives after DATA", async () => {
    const error = await sendThrough({
      data: "550 5.4.5 Daily user sending quota exceeded - gsmtp\r\n",
    });
    expect(error).toMatchObject({ code: "EMESSAGE", responseCode: 550 });
    expect(classifyMailError(error)).toBe("limited");
  });

  it("calls the same quota limited when it is refused at the recipient", async () => {
    const error = await sendThrough({
      rcpt: "550 5.4.5 Daily user sending quota exceeded - gsmtp\r\n",
    });
    expect(error).toMatchObject({ code: "EENVELOPE", command: "RCPT TO" });
    expect(classifyMailError(error)).toBe("limited");
  });

  it("calls Gmail's 'Too many login attempts' limited", async () => {
    const error = await sendThrough({
      auth: "454 4.7.0 Too many login attempts, please try again later. - gsmtp\r\n",
    });
    expect(error).toMatchObject({ code: "EAUTH", responseCode: 454 });
    expect(classifyMailError(error)).toBe("limited");
  });

  it("calls a server that closes the connection with 421 limited", async () => {
    const error = await sendThrough({
      greeting: "421 4.7.0 Try again later, closing connection.\r\n",
    });
    expect(error).toMatchObject({ responseCode: 421 });
    expect(classifyMailError(error)).toBe("limited");
  });

  it("calls a deferral at MAIL FROM or DATA limited", async () => {
    for (const script of [
      { mail: "451 4.3.0 Temporary local problem\r\n" },
      { mail: "452 4.5.3 Too many messages, try later\r\n" },
      { data: "450 4.2.1 Slow down\r\n" },
    ] satisfies Script[]) {
      expect(classifyMailError(await sendThrough(script))).toBe("limited");
    }
  });

  it("does not stop a run for one address that does not exist", async () => {
    const error = await sendThrough({
      rcpt: "550 5.1.1 The email account that you tried to reach does not exist\r\n",
    });
    expect(error).toMatchObject({ command: "RCPT TO", responseCode: 550 });
    expect(classifyMailError(error)).toBe("other");
  });

  it("is not fooled by 5.4.5 in an address the server echoes", async () => {
    const error = await sendThrough({
      rcpt:
        "553-5.1.3 The recipient address <5.4.5@a..com> is not a valid\r\n" +
        "553 5.1.3 RFC 5321 address\r\n",
    });
    expect(error).toMatchObject({ command: "RCPT TO", responseCode: 553 });
    expect(classifyMailError(error)).toBe("other");
    expect(isDailyQuota(error)).toBe(false);
  });

  it("does not stop a run for one full mailbox or one slow recipient", async () => {
    for (const rcpt of [
      "452 4.2.2 The email account that you tried to reach is over quota\r\n",
      "450 4.2.1 The user you are trying to contact is receiving mail too quickly\r\n",
    ]) {
      expect(classifyMailError(await sendThrough({ rcpt }))).toBe("other");
    }
  });

  it("does not call a wrong password limited", async () => {
    const error = await sendThrough({
      auth: "535 5.7.8 Username and Password not accepted\r\n",
    });
    expect(error).toMatchObject({ code: "EAUTH", responseCode: 535 });
    expect(classifyMailError(error)).toBe("other");
  });

  it("does not call a refused connection limited", async () => {
    const transport = nodemailer.createTransport({
      host: "127.0.0.1",
      port: 1,
      ignoreTLS: true,
    });
    const error = await transport
      .sendMail({ from: "a@example.com", to: "b@example.com", text: "x" })
      .catch((e: unknown) => e);
    transport.close();
    expect(error).toBeInstanceOf(Error);
    expect(classifyMailError(error)).toBe("other");
  });
});

describe("classifyMailError, on anything else", () => {
  it("reads the wording when no reply code survived", () => {
    expect(
      classifyMailError(new Error("Daily user sending quota exceeded")),
    ).toBe("limited");
  });

  it("is other for a plain error, a string and nothing", () => {
    expect(classifyMailError(new Error("450 mailbox unavailable"))).toBe(
      "other",
    );
    expect(classifyMailError("550 5.4.5")).toBe("other");
    expect(classifyMailError(undefined)).toBe("other");
    expect(classifyMailError(null)).toBe("other");
  });

  it.each(["a@b-5.4.5", "a@550-5.4.5", "550-5.4.5@b.test"])(
    "is not fooled by %s echoed without brackets",
    (address) => {
      const error = {
        responseCode: 553,
        response: `553-5.1.3 ${address} is not valid: ${address}`,
        command: "RCPT TO",
      };
      expect(classifyMailError(error)).toBe("other");
      expect(isDailyQuota(error)).toBe(false);
    },
  );

  it("is not fooled by 5.4.5 inside an address in a banner", () => {
    expect(
      classifyMailError({
        responseCode: 550,
        response: "550 5.7.1 Client host [10.5.4.5] blocked",
        command: "MAIL FROM",
      }),
    ).toBe("other");
  });

  it("tells the daily quota from a passing refusal", () => {
    for (const response of [
      "550-5.4.5 Daily user sending quota exceeded.",
      "550 5.4.5 sending limits go to the help page",
    ]) {
      expect(isDailyQuota({ response })).toBe(true);
    }
    expect(isDailyQuota(new Error("Daily user sending quota exceeded"))).toBe(
      true,
    );
    for (const response of [
      "454 4.7.0 Too many login attempts, please try again later.",
      "421 4.7.0 Try again later, closing connection.",
    ]) {
      expect(isDailyQuota({ response })).toBe(false);
    }
  });

  it("exposes the boolean form the send loops use", () => {
    expect(isMailLimited({ responseCode: 421 })).toBe(true);
    expect(isMailLimited(new Error("nope"))).toBe(false);
  });
});
