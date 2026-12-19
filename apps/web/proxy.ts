import { readdirSync } from "node:fs";
import path from "node:path";
import type { NextRequest } from "next/server";
import { NextResponse } from "next/server";
import { isProbePath } from "@/lib/probe-paths";
import { currentMediaUrl } from "@/lib/stale-media";

/**
 * Proxy middleware for HTTP caching.
 *
 * Sets Cache-Control and Vary, and nothing else. It deliberately does NOT mint
 * validators: it used to derive an ETag from the pathname alone
 * (`hex(pathname)`), which never changed across deploys, and answer a matching
 * If-None-Match with `304 + Cache-Control: max-age=31536000, immutable`. A 304
 * updates the stored cache entry (RFC 7234 §4.3.4), so the first revalidation
 * of any page promoted a 60-second entry to a one-year immutable one and the
 * browser stopped contacting the server for that URL entirely. After a deploy
 * those users held a frozen document pointing at deleted `/_next/static`
 * chunks, with no server-side way to reach them. Next generates content-derived
 * validators on its own; letting it do that is the fix.
 *
 * The Last-Modified half was already inert — `getLastModified()` returned
 * `new Date()`, so `If-Modified-Since >= now` never held.
 */

/**
 * Everything behind authentication. Marking these `public` let shared caches
 * store one member's rendered dashboard; `Vary: Cookie` is not a safe enough
 * answer when the alternative costs nothing. `no-store` also stops the browser
 * writing them to disk, which matters on the shared machines at check-in.
 */
const PRIVATE_PREFIXES = [
  "/admin",
  "/checkin",
  "/dashboard",
  "/club",
  "/hackathons",
  "/initiatives",
  "/judge",
  "/lead",
  "/settings",
  "/subteams",
  "/submit",
  "/verify",
  "/login",
  "/scan",
];

/** Exact paths only: a prefix would catch a dynamic page added under one. */
const STATIC_PAGES = new Set(["/", "/bootcamp", "/status", "/team"]);

function getCacheControl(pathname: string): string {
  if (PRIVATE_PREFIXES.some((prefix) => pathname.startsWith(prefix))) {
    return "private, no-store, must-revalidate";
  }
  // Prerendered pages that read no cookie and revalidate every five minutes.
  // `public` lets App Hosting's CDN serve them from an edge near the visitor;
  // they fell through to no-store below, so every visit went to Cloud Run.
  if (STATIC_PAGES.has(pathname)) {
    return "public, max-age=300, must-revalidate";
  }
  // Must match next.config.mjs: this runs after it and would overwrite its day
  // of caching with no-store, re-downloading the school list on every step.
  if (pathname === "/schools.json") {
    return "public, max-age=86400, stale-while-revalidate=604800";
  }
  // Assets under public/. Hashed build output never reaches here — the matcher
  // below excludes _next/static.
  if (pathname.match(/\.(js|css|woff|woff2|ttf|eot)$/)) {
    return "public, max-age=31536000, immutable";
  }
  // Photos encoded at build by scripts/build-photos.ts. <Photo> adds the
  // source photo's hash as `?v=`, so a replaced photo is a new URL. .avif
  // matched nothing below and fell through to no-store.
  if (pathname.startsWith("/photos/")) {
    return "public, max-age=31536000, immutable";
  }
  // Images keep their filename when replaced, so a year of "immutable" kept
  // the old one on screen for every returning visitor.
  if (pathname.match(/\.(ico|png|jpg|jpeg|gif|svg|webp)$/)) {
    return "public, max-age=86400, stale-while-revalidate=604800";
  }
  if (pathname.startsWith("/events") || pathname.startsWith("/projects")) {
    return "public, max-age=3600, stale-while-revalidate=86400";
  }
  if (pathname.startsWith("/history")) {
    return "public, max-age=1800, stale-while-revalidate=7200";
  }
  return "no-cache, no-store, must-revalidate";
}

// SAMEORIGIN, not DENY: this runs after next.config.mjs and overwrote its
// SAMEORIGIN, so every same-origin frame — QR, print, resume preview — died
// with "refused to connect". The two lists have to agree.
const securityHeaders = {
  "X-Content-Type-Options": "nosniff",
  // SAMEORIGIN, not DENY: /settings and /admin/resumes frame the member's
  // resume PDF from /api/resume. DENY makes Chrome report "Failed to load PDF
  // document" on a file that downloaded fine.
  "X-Frame-Options": "SAMEORIGIN",
  "X-XSS-Protection": "0",
};

export const config = {
  matcher: ["/((?!_next/static|favicon.ico|api/trpc|api/auth|api/webhooks).*)"],
  headers: true,
};

// This build's photo files, read once. Empty when the folder is missing (dev).
let mediaFiles: string[] | undefined;
function media(): string[] {
  if (!mediaFiles) {
    try {
      mediaFiles = readdirSync(path.join(process.cwd(), ".next/static/media"));
    } catch {
      mediaFiles = [];
    }
  }
  return mediaFiles;
}

export function proxy(req: NextRequest): Response {
  // A photo URL from an earlier build: send it to this build's copy
  // (lib/stale-media.ts). Every other image request passes through untouched;
  // the image optimizer sets its own headers.
  if (req.nextUrl.pathname === "/_next/image") {
    const url = req.nextUrl.searchParams.get("url");
    const current = url ? currentMediaUrl(url, media()) : null;
    if (!current) return NextResponse.next();
    const to = req.nextUrl.clone();
    to.searchParams.set("url", current);
    const response = NextResponse.redirect(to, 307);
    // Not cached: after a rollback a stored redirect could point back at itself.
    response.headers.set("Cache-Control", "no-store");
    return response;
  }

  // Scanner traffic (/.env, *.php, wp-*): answer before any render, and let
  // the CDN keep the answer so a repeat probe never reaches Cloud Run.
  if (isProbePath(req.nextUrl.pathname)) {
    return new Response("Not found", {
      status: 404,
      headers: {
        "Content-Type": "text/plain; charset=utf-8",
        "Cache-Control": "public, max-age=86400",
        "X-Content-Type-Options": "nosniff",
      },
    });
  }

  const response = NextResponse.next();

  response.headers.set("Cache-Control", getCacheControl(req.nextUrl.pathname));
  response.headers.set("Vary", "Accept-Encoding, Cookie, Authorization");

  for (const [key, value] of Object.entries(securityHeaders)) {
    response.headers.set(key, value);
  }

  return response;
}
