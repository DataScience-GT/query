import type { ReactElement } from "react";
import { describe, expect, it } from "vitest";
import type { EventConfig } from "../../config";
import JudgesSection from "../JudgesSection";

// As in VolunteersSection.test.ts: call the component and walk its element.
const hrefs = (node: unknown): string[] => {
  if (!node || typeof node !== "object") return [];
  if (Array.isArray(node)) return node.flatMap(hrefs);
  const element = node as ReactElement<{ href?: string; children?: unknown }>;
  const here = element.type === "a" ? [element.props.href ?? ""] : [];
  return [...here, ...hrefs(element.props?.children)];
};

const render = (applicationsClosed?: boolean) =>
  JudgesSection({
    event: {
      links: { judgeApply: "https://example.org/judge" },
      judges: { body: ["Judges score."], people: [], applicationsClosed },
    } as unknown as EventConfig,
  });

describe("JudgesSection", () => {
  it("links to the application while it is open", () => {
    expect(hrefs(render())).toEqual(["https://example.org/judge"]);
  });

  it("has no apply button once applications are closed", () => {
    expect(hrefs(render(true))).toEqual([]);
  });

  it("drops the text once applications are closed", () => {
    expect(JSON.stringify(render())).toContain("Judges score.");
    expect(JSON.stringify(render(true))).not.toContain("Judges score.");
  });
});
