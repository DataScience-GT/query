import { describe, expect, it } from "vitest";

import { isWebUrl, webUrl } from "./web-url";

describe("isWebUrl", () => {
  it.each(["http://a.test", "https://a.test/x?y=1", "HTTPS://A.TEST"])(
    "accepts %s",
    (value) => expect(isWebUrl(value)).toBe(true),
  );

  it.each([
    "javascript:alert(1)",
    "data:text/html,<script>1</script>",
    "mailto:a@b.test",
    "file:///etc/passwd",
    "ftp://a.test",
    "not a url",
    "",
  ])("rejects %s", (value) => expect(isWebUrl(value)).toBe(false));
});

describe("webUrl", () => {
  const schema = webUrl("Use http or https").max(20);

  it("passes web links and returns the value", () => {
    expect(schema.parse("https://a.test")).toBe("https://a.test");
  });

  it("refuses non-web schemes with the given message", () => {
    const result = schema.safeParse("javascript:alert(1)");
    expect(result.success).toBe(false);
    expect(result.error?.issues.map((i) => i.message)).toContain(
      "Use http or https",
    );
  });

  it("still applies chained string rules", () => {
    expect(schema.safeParse("https://a.test/" + "x".repeat(30)).success).toBe(
      false,
    );
  });
});
