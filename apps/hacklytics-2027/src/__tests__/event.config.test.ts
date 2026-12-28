import { describeMoment } from "@query/event-kit/dates";
import { describe, expect, it } from "vitest";
import event from "../event.config";

describe("the application deadline in the copy", () => {
  const closes = describeMoment(event.timeZone, event.closesMs ?? 0);

  it("is the one date in registration.closes, wherever the copy names it", () => {
    expect(closes.long).toBe("January 20");
    expect(event.footer.note).toContain(closes.long);
    const apply = event.faqs.find((f) => f.q === "Where do I apply?");
    expect(JSON.stringify(apply?.a)).toContain(`Applications close ${closes.long}.`);
  });
});
