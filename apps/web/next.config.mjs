import { execFileSync } from "child_process";
import { readFileSync } from "fs";
import path from "path";
import { fileURLToPath } from "url";

import { deviceSizes, imageSizes } from "./image-sizes.mjs";

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);

/**
 * Build version `MAJOR.MINOR.PATCH`. MAJOR and MINOR are set by hand in this
 * package's package.json. PATCH counts merges into main since that version
 * line last changed, so every deploy adds one; every 10 it rolls into MINOR
 * (x.y.9 is followed by x.(y+1).0). App Hosting clones with depth 1, which has no history to
 * count, so a shallow clone is deepened from the public repo first.
 */
function appBuild() {
  const { version } = JSON.parse(
    readFileSync(path.join(__dirname, "package.json"), "utf8"),
  );
  const [major, minor] = version.split(".").map(Number);
  const git = (...args) =>
    execFileSync("git", args, {
      cwd: __dirname,
      stdio: ["ignore", "pipe", "pipe"],
    })
      .toString()
      .trim();
  let commit = "";
  try {
    commit = git("rev-parse", "--short", "HEAD");
  } catch {
    return { version, commit };
  }
  try {
    if (git("rev-parse", "--is-shallow-repository") === "true") {
      git(
        "fetch",
        "--quiet",
        "--unshallow",
        "https://github.com/DataScience-GT/query.git",
        "HEAD",
      );
    }
    const base = git(
      "log",
      "-1",
      "--format=%H",
      '-G^\\s*"version":',
      "--",
      "package.json",
    );
    const lines = (out) => out.split("\n").filter(Boolean);
    const firstParent = lines(
      git("rev-list", "--first-parent", "HEAD", ...(base ? [`^${base}`] : [])),
    );
    // The version commit reaches main through a dev merge's second parent, and
    // main's own merge commits never flow back into dev, so `^base` alone
    // leaves every earlier main merge in the count. Keep only the merges that
    // contain the version commit.
    const after = base
      ? new Set(lines(git("rev-list", "--ancestry-path", `${base}..HEAD`)))
      : null;
    const merges = after
      ? firstParent.filter((c) => after.has(c)).length
      : firstParent.length;
    return {
      version: `${major}.${minor + Math.floor(merges / 10)}.${merges % 10}`,
      commit,
    };
  } catch (e) {
    // Loud on purpose: on App Hosting's shallow clone a failed deepen lands
    // here, and the build still passes, so the version would freeze unseen.
    console.warn(
      `[version] could not count merges, reporting ${version}: ${e.stderr?.toString().trim() || e.message}`,
    );
    return { version, commit };
  }
}

const build = appBuild();

/**
 * Content-Security-Policy.
 *
 * Enforced in production (apphosting.yaml sets `CSP_ENFORCE=true` for BUILD,
 * because headers() is baked into the routes manifest at build time). Without
 * the variable the same policy goes out as Report-Only, which is what local
 * builds and previews get. Violations reach /api/csp-report either way, and
 * a blocked resource breaks silently in the browser, so watch the `[CSP]` log
 * lines after any change that adds a third-party host.
 *
 * The awkward entries, so nobody "tidies" them away:
 * - `'unsafe-inline'` in script-src: Next's hydration bootstrap is an inline
 *   script. Removing it needs per-request nonces, which needs middleware on
 *   every rendered route.
 * - `'unsafe-eval'`: development only — the dev overlay and fast refresh use
 *   it. Production drops it.
 * - The Stripe hosts: js.stripe.com serves the Payment Element, api.stripe.com
 *   takes the confirmation call, and hooks.stripe.com is the 3-D Secure frame.
 *   Miss any one and payments fail at the last step, for everyone.
 */
const isDev = process.env.NODE_ENV !== "production";

const CSP_DIRECTIVES = [
  "default-src 'self'",
  // 'wasm-unsafe-eval': the QR scanner decodes with zxing-wasm. It permits
  // compiling WebAssembly only, not eval() or new Function().
  `script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval'${isDev ? " 'unsafe-eval'" : ""} https://js.stripe.com`,
  "style-src 'self' 'unsafe-inline'",
  // data: for inline SVG and generated QR codes; blob: for the QR canvas.
  "img-src 'self' data: blob: https:",
  "font-src 'self' data:",
  // fastly.jsdelivr.net: @yudiel/react-qr-scanner fetches zxing_reader.wasm from
  // there at runtime (zxing-wasm's default). Host-only, not the pinned path, so
  // a library bump does not silently break check-in at the door.
  `connect-src 'self' https://api.stripe.com https://fastly.jsdelivr.net${isDev ? " ws: wss:" : ""}`,
  // data: is the scanner's built-in beep, an inline audio clip.
  "media-src 'self' data:",
  // 'self' for the resume previews on /settings and /admin/resumes. Without
  // it every same-origin frame goes blank the day CSP_ENFORCE flips, and
  // report-only means nothing would say so until then.
  // blob: is the resume preview: the PDF is fetched, then framed as an object
  // URL so X-Frame-Options on /api/resume cannot blank the viewer.
  "frame-src 'self' blob: https://js.stripe.com https://hooks.stripe.com",
  "frame-ancestors 'self'",
  "base-uri 'self'",
  "form-action 'self'",
  // 'self' rather than 'none': Chrome's PDF viewer is an <object>/<embed>
  // inside the frame. 'none' is what turns a valid resume into "Failed to
  // load PDF document" the day CSP_ENFORCE flips.
  "object-src 'self' blob:",
  "report-uri /api/csp-report",
].join("; ");

const cspHeaderName =
  process.env.CSP_ENFORCE === "true"
    ? "Content-Security-Policy"
    : "Content-Security-Policy-Report-Only";

/** @type {import('next').NextConfig} */
const nextConfig = {
  output: "standalone",
  reactCompiler: true,
  images: {
    formats: ["image/avif", "image/webp"],
    deviceSizes,
    imageSizes,
    // Trusted OAuth avatar hosts proxied through /_next/image so staff
    // browsers never fetch remote avatars directly. Kept in step with
    // apps/web/lib/avatar.ts.
    remotePatterns: [
      ...["lh1", "lh2", "lh3", "lh4", "lh5", "lh6"].map((sub) => ({
        protocol: "https",
        hostname: `${sub}.googleusercontent.com`,
      })),
      { protocol: "https", hostname: "cdn.discordapp.com" },
      { protocol: "https", hostname: "avatars.githubusercontent.com" },
    ],
  },
  env: {
    NEXT_PUBLIC_APP_VERSION: build.version,
    NEXT_PUBLIC_APP_COMMIT: build.commit,
  },
  transpilePackages: [
    "@query/auth",
    "@query/core",
    "@query/ui",
  ],
  outputFileTracingRoot: path.join(__dirname, "../../"),
  async headers() {
    return [
      {
        source: "/:path*",
        headers: [
          { key: "X-DNS-Prefetch-Control", value: "on" },
          {
            key: "Strict-Transport-Security",
            value: "max-age=63072000; includeSubDomains; preload",
          },
          { key: "X-XSS-Protection", value: "0" },
          // SAMEORIGIN rather than DENY: the QR and print views are opened in
          // frames by the admin screens. `frame-ancestors 'self'` above says
          // the same thing to browsers that honour CSP.
          { key: "X-Frame-Options", value: "SAMEORIGIN" },
          { key: "X-Content-Type-Options", value: "nosniff" },
          { key: "Referrer-Policy", value: "origin-when-cross-origin" },
          // Hardware this product never uses. `camera` is deliberately ABSENT
          // from this list: /scan and the admin scanner tab read QR codes
          // through getUserMedia, and denying it here would break check-in at
          // the door with a permissions error nobody could act on.
          {
            key: "Permissions-Policy",
            value:
              "geolocation=(), microphone=(), usb=(), midi=(), payment=(self)",
          },
          { key: cspHeaderName, value: CSP_DIRECTIVES },
        ],
      },
      {
        // 447KB of school names that change when MLH updates its list — a few
        // times a year. Files under /public are served no-cache by default, so
        // every applicant who reached the academic step revalidated the whole
        // list. A day of caching makes it one download per person; regenerating
        // the file is a deploy, and a stale day on a school list costs nothing.
        source: "/schools.json",
        headers: [
          {
            key: "Cache-Control",
            value: "public, max-age=86400, stale-while-revalidate=604800",
          },
        ],
      },
      {
        // Chrome's private prefetch proxy asks for this before prefetching a
        // page; the spec requires this media type, and a 404 filled the CDN log.
        source: "/.well-known/traffic-advice",
        headers: [
          { key: "Content-Type", value: "application/trafficadvice+json" },
        ],
      },
      {
        // Photos encoded at build by scripts/build-photos.ts. <Photo> adds the
        // source file's hash as `?v=`, so a replaced photo is a new URL.
        source: "/photos/:path*",
        headers: [
          {
            key: "Cache-Control",
            value: "public, max-age=31536000, immutable",
          },
        ],
      },
      {
        // Same default for the fonts, but each name carries a hash of its
        // contents, so a changed file arrives under a new name.
        source: "/fonts/:path*",
        headers: [
          {
            key: "Cache-Control",
            value: "public, max-age=31536000, immutable",
          },
        ],
      },
    ];
  },
  async redirects() {
    return [
      // GitHub sign-in is gone. A stale button, bookmark or in-flight callback
      // would otherwise end on "Sign-in is unavailable"; /login says what to do.
      {
        source: "/api/auth/:action(signin|callback)/github",
        destination: "/login",
        permanent: false,
      },
      // The nav button says "Portal", so people type /portal. Not permanent:
      // a cached 308 would outlive any later /portal page.
      { source: "/portal", destination: "/dashboard", permanent: false },
      // The edition was "Hacklytics 2027" when the registration-open email
      // went out; its page moved with the rename. Not permanent, in case a
      // later edition takes that name.
      {
        source: "/hackathons/hacklytics-2027",
        destination: "/hackathons/hacklytics-digital-bloom",
        permanent: false,
      },
      // There are no project pages, but links to /projects/<slug> are out there
      // (the CDN log shows visitors arriving on them). Not permanent, so a later
      // project page can take the path.
      { source: "/projects/:slug", destination: "/projects", permanent: false },
      // No contact page: the footer's links are the contact details.
      { source: "/contact", destination: "/#contact", permanent: false },
      // Addresses from the old site that people and search engines still ask
      // for (the CDN log shows them).
      { source: "/index.html", destination: "/", permanent: true },
      { source: "/about-us", destination: "/#about", permanent: false },
      {
        source: "/:page(our-team|leadership)",
        destination: "/team",
        permanent: false,
      },
      // Club event attendees moved into Club events; ?event= carries over.
      { source: "/admin/attendees", destination: "/admin", permanent: false },
      // Home no longer has a club tab; the club view is its own page.
      {
        source: "/dashboard",
        has: [{ type: "query", key: "view", value: "club" }],
        destination: "/club",
        permanent: false,
      },
    ];
  },
};

export default nextConfig;
