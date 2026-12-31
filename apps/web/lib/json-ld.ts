/**
 * JSON for an inline `<script type="application/ld+json">`. Every `<` becomes
 * the six characters `\u003c`, which JSON parses back to `<`, so a value
 * containing `</script>` cannot close the tag early.
 */
export function serializeJsonLd(value: unknown): string {
  return JSON.stringify(value).replace(/</g, "\\u003c");
}
