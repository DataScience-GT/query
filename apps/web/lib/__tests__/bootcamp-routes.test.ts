import type { NextRequest } from "next/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { siteOrigin } from "@query/core/server";

import {
  DELETE as clearFile,
  GET as downloadFile,
  POST as uploadFile,
} from "../../app/(portal)/api/bootcamp/materials/[workshopId]/[kind]/route";
import { DELETE as deleteWorkshop } from "../../app/(portal)/api/bootcamp/materials/[workshopId]/route";
import { lastGood } from "../rpc/public";

/**
 * The bootcamp file routes only forward: the rules (who may upload, who may
 * download, the ZIP checks, the bucket) are Go's and are tested there. What is
 * Next's to get right is where a request goes, what it carries, and the two
 * answers it gives itself.
 */

const METADATA = "http://metadata.google.internal/";
const GO = "http://localhost:18018";
const ID = "44444444-4444-4444-8444-444444444444";

type Sent = { url: string; init: RequestInit & { headers: Headers } };
let sent: Sent[];
let answer: () => Response;

beforeEach(() => {
  sent = [];
  answer = () =>
    new Response("{}", { headers: { "content-type": "application/json" } });
  vi.stubEnv("BACKEND_URL", GO);
  vi.stubEnv("NEXTAUTH_URL", "https://query.example");
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init: Sent["init"],
  ) => {
    if (String(url).startsWith(METADATA)) return new Response("h.e30.s");
    sent.push({
      url: String(url),
      init: { ...init, headers: new Headers(init.headers) },
    });
    return answer();
  }) as unknown as typeof fetch);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

const params = (kind = "materials", workshopId = ID) =>
  Promise.resolve({ workshopId, kind });

// Uploads are refused unless they come from the site's own pages, so every
// request here carries the Origin a same-site fetch would send.
const request = (
  method: string,
  body?: Uint8Array,
  headers: Record<string, string> = {},
) =>
  new Request(`https://query.example/api/bootcamp/materials/${ID}/materials`, {
    method,
    body,
    headers: {
      origin: siteOrigin(),
      cookie: "__Secure-authjs.session-token=sess-1",
      ...headers,
    },
    // Node requires duplex when a Request carries a streamed body; browsers do
    // not expose this field, so it is test-only construction detail.
    duplex: body ? "half" : undefined,
  } as RequestInit & { duplex?: "half" }) as unknown as NextRequest;

describe("bootcamp material upload", () => {
  it("sends the ZIP and its label to Go, with the caller's session and nothing else", async () => {
    const zip = new Uint8Array([0x50, 0x4b, 0x03, 0x04, 1, 2, 3]);

    const response = await uploadFile(
      request("POST", zip, {
        "content-type": "application/zip",
        "x-bootcamp-filename": "week%201.zip",
        cookie: "__Secure-authjs.session-token=sess-1",
        "x-query-session": "stolen",
        "x-anything": "1",
      }),
      { params: params() },
    );

    expect(response.status).toBe(200);
    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toBe(`${GO}/files/bootcamp/${ID}/materials`);
    expect(sent[0]?.init.method).toBe("POST");
    const headers = sent[0]?.init.headers;
    expect(headers?.get("x-bootcamp-filename")).toBe("week%201.zip");
    expect(headers?.get("content-type")).toBe("application/zip");
    expect(headers?.get("x-query-session")).toBe("sess-1");
    expect(headers?.get("x-anything")).toBeNull();
    expect(
      new Uint8Array(
        await new Response(sent[0]?.init.body as BodyInit).arrayBuffer(),
      ),
    ).toEqual(zip);
  });

  it("takes a ZIP the size of the RPC cap and then some, up to 20MB", async () => {
    const response = await uploadFile(
      request("POST", new Uint8Array(15 * 1024 * 1024)),
      { params: params() },
    );

    expect(response.status).toBe(200);
    expect(sent).toHaveLength(1);
  });

  it("refuses a request that did not come from the site's own pages", async () => {
    const foreign = await uploadFile(
      request("POST", new Uint8Array(4), { origin: "https://evil.example" }),
      { params: params() },
    );
    const noOrigin = new Request(
      `https://query.example/api/bootcamp/materials/${ID}/materials`,
      { method: "POST", body: new Uint8Array(4) },
    ) as unknown as NextRequest;

    expect(foreign.status).toBe(403);
    expect(await foreign.json()).toEqual({ error: "Forbidden" });
    expect((await uploadFile(noOrigin, { params: params() })).status).toBe(403);
    expect(sent).toEqual([]);
  });

  it("rejects a declared oversized upload before reading it", async () => {
    const response = await uploadFile(
      request("POST", undefined, {
        "content-length": String(21 * 1024 * 1024),
      }),
      { params: params() },
    );

    expect(response.status).toBe(413);
    expect(await response.json()).toEqual({
      error: "Workshop ZIP must be 20MB or smaller.",
    });
    expect(sent).toEqual([]);
  });

  it("stops a streamed body that grows past 20MB", async () => {
    const response = await uploadFile(
      request("POST", new Uint8Array(20 * 1024 * 1024 + 1)),
      { params: params() },
    );

    expect(response.status).toBe(413);
    expect(sent).toEqual([]);
  });

  it("gives Go's answer back as it is", async () => {
    answer = () =>
      new Response('{"error":"That file is not a ZIP."}', {
        status: 400,
        headers: { "content-type": "application/json" },
      });

    const response = await uploadFile(request("POST", new Uint8Array(4)), {
      params: params(),
    });

    expect(response.status).toBe(400);
    expect(await response.json()).toEqual({ error: "That file is not a ZIP." });
  });
});

describe("bootcamp material download and removal", () => {
  it("forwards a download and streams the ZIP with its headers", async () => {
    answer = () =>
      new Response("PK\x03\x04", {
        headers: {
          "content-type": "application/zip",
          "content-disposition":
            'attachment; filename="bootcamp-week-1-materials.zip"',
          "cache-control": "private, no-store",
        },
      });

    const response = await downloadFile(request("GET"), { params: params() });

    expect(sent[0]?.url).toBe(`${GO}/files/bootcamp/${ID}/materials`);
    expect(sent[0]?.init.method).toBe("GET");
    expect(response.status).toBe(200);
    expect(response.headers.get("content-type")).toBe("application/zip");
    expect(response.headers.get("content-disposition")).toBe(
      'attachment; filename="bootcamp-week-1-materials.zip"',
    );
    expect(response.headers.get("cache-control")).toBe("private, no-store");
    expect(await response.text()).toBe("PK\x03\x04");
  });

  it("forwards the removal of one file", async () => {
    await clearFile(request("DELETE"), { params: params("solution") });

    expect(sent[0]?.url).toBe(`${GO}/files/bootcamp/${ID}/solution`);
    expect(sent[0]?.init.method).toBe("DELETE");
  });

  it("forwards the deletion of a whole workshop", async () => {
    await deleteWorkshop(request("DELETE"), {
      params: Promise.resolve({ workshopId: ID }),
    });

    expect(sent[0]?.url).toBe(`${GO}/files/bootcamp/${ID}`);
    expect(sent[0]?.init.method).toBe("DELETE");
  });

  it("makes the public pages ask Go again once a workshop is deleted", async () => {
    const remove = () =>
      deleteWorkshop(request("DELETE"), {
        params: Promise.resolve({ workshopId: ID }),
      });
    await lastGood("sessions", async () => "old");

    answer = () => new Response("{}", { status: 403 });
    await remove();
    expect(await lastGood("sessions", async () => "new")).toBe("old");

    answer = () => new Response("{}");
    await remove();
    expect(await lastGood("sessions", async () => "new")).toBe("new");
  });

  it("never lets a path segment climb out of the route it names", async () => {
    await downloadFile(request("GET"), {
      params: params("materials/../../x", "../admin"),
    });

    expect(sent[0]?.url).toBe(
      `${GO}/files/bootcamp/..%2Fadmin/materials%2F..%2F..%2Fx`,
    );
  });

  it("says the backend is unavailable when it has no address", async () => {
    vi.stubEnv("BACKEND_URL", "");

    const response = await downloadFile(request("GET"), { params: params() });

    expect(response.status).toBe(503);
    expect(sent).toEqual([]);
  });
});
