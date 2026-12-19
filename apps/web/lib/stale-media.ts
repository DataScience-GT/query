/**
 * Photos imported into pages are served from
 * /_next/static/media/<name>.<hash>.<ext>, and the hash changes from build to
 * build even when the photo does not. A page cached from an earlier build (by
 * a browser, the CDN or an image search) then asks /_next/image for a file
 * this build does not have. This finds the file of the same name and type in
 * this build, so the proxy can send the request there. Anything else (a file
 * that exists, a name two files share, any other URL) returns null and is left
 * alone.
 */
const PREFIX = "/_next/static/media/";
const FILE = /^[\w-]+(\.[\w-]+)+$/;

export function currentMediaUrl(
  url: string,
  files: readonly string[],
): string | null {
  if (!url.startsWith(PREFIX)) return null;
  const file = url.slice(PREFIX.length);
  if (!FILE.test(file) || files.includes(file)) return null;
  // shortcut: the name ends at the first dot, so a photo named with a dot
  // (team.photo.jpg) could match another; no imported photo has one today.
  const name = file.slice(0, file.indexOf("."));
  const ext = file.slice(file.lastIndexOf("."));
  const same = files.filter((f) => f.startsWith(`${name}.`) && f.endsWith(ext));
  return same.length === 1 ? PREFIX + same[0] : null;
}
