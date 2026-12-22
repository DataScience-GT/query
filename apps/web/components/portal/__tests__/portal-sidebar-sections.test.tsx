import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { create } from "@bufbuild/protobuf";
import type { MessageInitShape } from "@bufbuild/protobuf";
import {
  UserServiceGetPortalContextResponseSchema,
  UserServiceMemberContextSchema,
} from "@query/contract/gen/query/v1/user_pb";
import type { UserServiceGetPortalContextResponse as PortalContext } from "@query/contract/gen/query/v1/user_pb";
import { portalNavSections } from "@/lib/portal-nav";
import { portalSidebarSections } from "../portal-sidebar-sections";

// The root vitest config compiles JSX to React.createElement, and components
// written for Next's automatic runtime do not import React.
Object.assign(globalThis, { React });

const emptyMember = create(UserServiceMemberContextSchema);

function ctx(
  overrides: MessageInitShape<
    typeof UserServiceGetPortalContextResponseSchema
  > = {},
): PortalContext {
  return create(UserServiceGetPortalContextResponseSchema, {
    member: emptyMember,
    ...overrides,
  });
}

const viewers: [string, PortalContext | undefined][] = [
  ["signed out", undefined],
  ["visitor", ctx()],
  ["member", ctx({ member: { ...emptyMember, isMember: true } })],
  [
    "judge, scanner and project leader",
    ctx({ isJudge: true, isScanner: true, isProjectLeader: true }),
  ],
  ["admin", ctx({ isAdmin: true })],
  ["bug tester", ctx({ isBugTester: true })],
];

describe("portalSidebarSections", () => {
  it("decides the sections from the registrations it is given", () => {
    const ids = (registrations: Parameters<typeof portalSidebarSections>[1]) =>
      portalSidebarSections(ctx(), registrations).map((s) => s.id);

    expect(ids([])).toEqual(["home"]);
    expect(ids([{ registrationStatus: "pending" }])).toEqual([
      "home",
      "hackathon",
    ]);
  });

  it.each(viewers)(
    "keeps the nav's links for a %s and draws an icon for each",
    (_viewer, portal) => {
      const drawn = portalSidebarSections(portal, undefined);

      expect(
        drawn.map((section) =>
          section.items.map(({ name, href }) => [name, href]),
        ),
      ).toEqual(
        portalNavSections(portal).map((section) =>
          section.items.map(({ name, href }) => [name, href]),
        ),
      );
      for (const { icon } of drawn.flatMap((section) => section.items)) {
        expect(renderToStaticMarkup(icon as React.ReactElement)).toMatch(
          /^<svg .*text-\[var\(--nav-icon\)\]/,
        );
      }
    },
  );
});
