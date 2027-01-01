export const DEFAULT_AVATAR = "/avatars/default.svg";

/**
 * OAuth hosts that supply real profile photos. Must stay in step with
 * `images.remotePatterns` in apps/web/next.config.mjs so Next's same-origin
 * image optimizer proxies them instead of the viewer's browser contacting
 * remote hosts directly.
 */
const TRUSTED_AVATAR_HOSTS = new Set([
  "lh1.googleusercontent.com",
  "lh2.googleusercontent.com",
  "lh3.googleusercontent.com",
  "lh4.googleusercontent.com",
  "lh5.googleusercontent.com",
  "lh6.googleusercontent.com",
  "cdn.discordapp.com",
  "avatars.githubusercontent.com",
]);

/**
 * Matches the data URIs accepted by UserService.UpdateProfileImage
 * (magic-byte verified JPEG, PNG or WebP). Rendered inline with no network
 * request.
 */
const UPLOADED_DATA_URI =
  /^data:image\/(?:jpeg|png|webp);base64,[A-Za-z0-9+/]+={0,2}$/;

/**
 * The link an uploaded photo is stored as (apps/api/internal/photos). It only
 * reads the photo, so it is safe to load with the viewer's cookies.
 */
const UPLOADED_PHOTO =
  /^\/api\/photo\/[0-9a-f]{16}-[A-Z2-7]{26}\.(?:jpg|png|webp)$/;

/**
 * Reports whether `src` is an HTTPS URL on one of the trusted OAuth avatar
 * hosts configured in `images.remotePatterns`.
 */
export function isTrustedRemoteAvatar(src: string): boolean {
  if (/[\t\n\r]/.test(src)) return false;
  let url: URL;
  try {
    url = new URL(src);
  } catch {
    return false;
  }
  if (url.protocol !== "https:" || url.username || url.password || url.port) {
    return false;
  }
  return TRUSTED_AVATAR_HOSTS.has(url.hostname.toLowerCase());
}

/**
 * Avatar source safe to pass to `next/image` when rendering another user's
 * profile photo.
 *
 * Only uploaded photos (links or JPEG/PNG/WebP data URIs) and HTTPS URLs on
 * trusted OAuth avatar hosts pass through; anything else falls back to
 * `DEFAULT_AVATAR`. That keeps applicant-controlled profile URLs from leaking
 * staff IP/view-time to arbitrary hosts or triggering credentialed same-origin
 * GETs (such as `/judge/activate/[linkId]`).
 */
export function safeAvatarSrc(raw: string | null | undefined): string {
  const src = raw?.trim();
  if (!src) return DEFAULT_AVATAR;
  if (src === DEFAULT_AVATAR) return DEFAULT_AVATAR;
  if (UPLOADED_PHOTO.test(src) || UPLOADED_DATA_URI.test(src)) return src;
  if (isTrustedRemoteAvatar(src)) return src;
  return DEFAULT_AVATAR;
}
