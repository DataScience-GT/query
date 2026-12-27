import { describe, expect, it } from "vitest";
import { isProbePath } from "../probe-paths";

describe("isProbePath", () => {
  // Taken from the CDN logs.
  it.each([
    "/phpinfo.php",
    "/wp-content/themes/hideo/network.php",
    "/randkeyword.PhP7",
    "/wp-login.php",
    "/wordpress",
    "/xmlrpc.php",
    "/phpmyadmin",
    "/pma",
    "/.env",
    "/bulk/.env",
    "/.git/config",
    "/.aws/credentials",
    "/.claude.json",
    "/.cursor/mcp.json",
    "/settings.py.bak",
    "/docker-compose.yml.old",
    "/terraform.tfvars",
    "/server.key",
    "/privatekey.pem",
    "/site.zip",
    "/logs/laravel.log",
    "/k8s/secrets.yaml",
    "/connectionstrings.config",
    "/GoogleService-Info.plist",
    "/wp",
    "/wp-mail.php/wp-includes/admin.php",
    "/actuator/env",
    "/_profiler/phpinfo",
    "/server-info",
    "/swagger.json",
    "/openapi.json",
    "/v3/api-docs",
    "/blog/wp-includes/wlwmanifest.xml",
    "/2019/wp-includes/wlwmanifest.xml",
    "/@vite/client",
    "/@id/__vite-browser-external:NxTest",
  ])("blocks %s", (path) => {
    expect(isProbePath(path)).toBe(true);
  });

  it.each([
    "/",
    "/team",
    "/bootcamp",
    "/events",
    "/projects",
    "/status",
    "/history",
    "/privacy",
    "/dashboard",
    "/admin/judging/interest",
    "/hackathons/abc/checkin",
    "/api/ping",
    "/schools.json",
    "/manifest.json",
    "/fonts/OFL-geist-sans.txt",
    "/.well-known/passkey-endpoints",
    "/.well-known/traffic-advice",
    "/apple-icon.png",
    "/docs",
    "/wpm",
    "/.well-known",
    "/favicon.ico",
    "/logo512.png",
    "/sitemap.xml",
    "/robots.txt",
    "/.well-known/security.txt",
    "/blog",
  ])("lets %s through", (path) => {
    expect(isProbePath(path)).toBe(false);
  });
});
