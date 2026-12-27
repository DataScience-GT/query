import type { MessageInitShape } from "@bufbuild/protobuf";
import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";

import type { UserServiceGetPortalContextResponse as PortalContext } from "@query/contract/gen/query/v1/user_pb";
import {
  UserServiceGetPortalContextResponseSchema,
  UserServiceMemberContextSchema,
} from "@query/contract/gen/query/v1/user_pb";

import type { DateLike } from "../rpc/time";
import {
  isPortalNavActive,
  navHackathon,
  portalNavSections,
} from "../portal-nav";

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

type Section = ReturnType<typeof portalNavSections>[number];

function names(sections: Section[], id: Section["id"]): string[] {
  return sections.find((s) => s.id === id)?.items.map((i) => i.name) ?? [];
}

function hrefs(sections: Section[]): string[] {
  return sections.flatMap((s) => s.items.map((i) => i.href));
}

function hrefsIn(sections: Section[], id: Section["id"]): string[] {
  return sections.find((s) => s.id === id)?.items.map((i) => i.href) ?? [];
}

const memberCtx = (overrides: Parameters<typeof ctx>[0] = {}) =>
  ctx({
    member: { ...emptyMember, isMember: true, isActive: true },
    ...overrides,
  });

describe("portalNavSections", () => {
  it("opens with an unlabelled Home, then Hackathon and Club", () => {
    for (const viewer of [memberCtx(), undefined, null]) {
      const sections = portalNavSections(viewer);
      expect(sections.map((s) => s.id)).toEqual(["home", "hackathon", "club"]);
      expect(sections[0]).toMatchObject({
        label: "",
        items: [{ name: "Home", href: "/dashboard" }],
      });
      expect(sections[1]?.label).toBe("Hackathon");
      expect(sections[2]?.label).toBe("Club");
    }
  });

  it("gives a member Hackathons and the club basics, without Submit project", () => {
    const sections = portalNavSections(memberCtx());
    expect(names(sections, "hackathon")).toEqual(["Hackathons"]);
    expect(names(sections, "club")).toEqual([
      "Club",
      "Bootcamp",
      "Club projects",
      "Subteams",
    ]);
    // Check-in, the pass and membership all live on /club now, and Settings
    // moved to the account menu.
    expect(hrefs(sections)).not.toContain("/checkin");
    expect(hrefs(sections)).not.toContain("/settings");
  });

  it("adds Judging and the check-in desk to Hackathon, and nothing to Club", () => {
    const sections = portalNavSections(
      memberCtx({ isJudge: true, isScanner: true }),
    );
    expect(names(sections, "hackathon")).toEqual([
      "Hackathons",
      "Judging",
      "Check-in desk",
    ]);
    expect(names(sections, "club")).toEqual([
      "Club",
      "Bootcamp",
      "Club projects",
      "Subteams",
    ]);
    expect(hrefsIn(sections, "hackathon")).toContain("/scan");
    expect(hrefsIn(sections, "club")).not.toContain("/scan");
    expect(hrefsIn(sections, "hackathon")).not.toContain("/scan/club");
  });

  it("shows a volunteer the check-in desk but not the club door scanner", () => {
    // A volunteer is hackathon staff: the server refuses them at the club door.
    const volunteer = portalNavSections(
      ctx({ isScanner: true, role: "volunteer" }),
    );
    expect(hrefs(volunteer)).toContain("/scan");
    expect(names(volunteer, "hackathon")).toContain("Check-in desk");
    expect(hrefs(volunteer)).not.toContain("/scan/club");
    expect(names(volunteer, "club")).not.toContain("Club door scanner");
  });

  it("shows the club door scanner to admins and bug testers, not to volunteers", () => {
    const door = (c: PortalContext) =>
      hrefs(portalNavSections(c)).includes("/scan/club");
    expect(door(ctx({ isAdmin: true, isScanner: true }))).toBe(true);
    expect(door(ctx({ isBugTester: true, isScanner: true }))).toBe(true);
    expect(door(ctx({ isScanner: true }))).toBe(false);
    expect(door(ctx({ isScanner: true, isJudge: true }))).toBe(false);
  });

  it("adds Projects you lead for a project leader, in Club only", () => {
    const sections = portalNavSections(ctx({ isProjectLeader: true }));
    expect(names(sections, "club")).toEqual([
      "Club",
      "Bootcamp",
      "Club projects",
      "Subteams",
      "Projects you lead",
    ]);
    expect(names(sections, "hackathon")).not.toContain("Projects you lead");
  });

  it("sends members to /subteams and staff to /admin/subteams", () => {
    const member = portalNavSections(memberCtx());
    expect(hrefs(member)).toContain("/subteams");
    expect(hrefs(member)).not.toContain("/admin/subteams");

    const admin = portalNavSections(ctx({ isAdmin: true, role: "admin" }));
    expect(hrefs(admin)).toContain("/admin/subteams");
    expect(hrefs(admin)).not.toContain("/subteams");
  });

  it("splits the admin tools into Hackathon, Club and Admin", () => {
    const sections = portalNavSections(
      ctx({ isAdmin: true, isScanner: true, role: "admin" }),
    );
    expect(sections.map((s) => s.id)).toEqual([
      "home",
      "hackathon",
      "club",
      "admin",
    ]);
    expect(names(sections, "hackathon")).toEqual([
      "Hackathons",
      "Check-in desk",
      "Judging",
      "Submissions",
    ]);
    expect(names(sections, "club")).toEqual([
      "Club events",
      "Members",
      "Bootcamp",
      "Club projects",
      "Projects you lead",
      "Subteams",
      "Resume book",
      "Club growth",
      "Club door scanner",
    ]);
    expect(names(sections, "admin")).toEqual([
      "Semester",
      "Staff and roles",
      "Docs",
    ]);
    expect(hrefsIn(sections, "hackathon")).toEqual([
      "/admin/hackathons",
      "/scan",
      "/admin/judging",
      "/admin/projects",
    ]);
    // Attendees merged into the club events page, and setup was never a link.
    expect(hrefs(sections)).not.toContain("/admin/attendees");
    expect(hrefs(sections)).not.toContain("/admin/setup");
    expect(hrefs(sections)).not.toContain("/settings");
  });

  it("keeps hackathon and club check-in apart in every nav", () => {
    const viewers = [
      memberCtx({ isScanner: true, isJudge: true }),
      ctx({ isAdmin: true, isScanner: true }),
      ctx({ isBugTester: true, isScanner: true }),
    ];
    for (const viewer of viewers) {
      const sections = portalNavSections(viewer);
      const hackathon = hrefsIn(sections, "hackathon");
      const club = hrefsIn(sections, "club");
      expect(club).not.toContain("/scan");
      expect(club).not.toContain("/admin/hackathons");
      expect(hackathon).not.toContain("/scan/club");
      expect(hackathon.filter((h) => h.startsWith("/club"))).toEqual([]);
      expect(club.filter((h) => h.startsWith("/hackathons"))).toEqual([]);
    }
  });

  it("gives every item in a section its own icon", () => {
    const viewers = [
      ctx({ isJudge: true, isScanner: true, isProjectLeader: true }),
      ctx({ isAdmin: true, isScanner: true }),
    ];
    for (const viewer of viewers) {
      const sections = portalNavSections(viewer, {
        id: "abc",
        name: "Bloom",
      });
      for (const section of sections) {
        const icons = section.items.map((i) => i.icon);
        expect(new Set(icons).size).toBe(icons.length);
      }
    }
  });

  it("uses sentence case for every label", () => {
    const viewers = [
      ctx({ isJudge: true, isScanner: true, isProjectLeader: true }),
      ctx({ isAdmin: true, isScanner: true }),
    ];
    for (const viewer of viewers) {
      for (const section of portalNavSections(viewer)) {
        for (const label of [
          section.label,
          ...section.items.map((i) => i.name),
        ]) {
          // No capital after a space: "Club projects", not "Club Projects".
          expect(label).not.toMatch(/ [A-Z]/);
        }
      }
    }
  });
});

describe("portalNavSections: a section appears once you are on that side", () => {
  const sectionsFor = (
    viewer: PortalContext | undefined,
    registrations?: unknown[],
  ) => portalNavSections(viewer, null, registrations).map((s) => s.id);
  const lapsed = ctx({ member: { ...emptyMember, hasLapsed: true } });
  const leader = ctx({ isProjectLeader: true });

  it("shows a new person only Home", () => {
    expect(sectionsFor(ctx(), [])).toEqual(["home"]);
  });

  it("adds Club for a member, a lapsed member and a project leader", () => {
    for (const viewer of [memberCtx(), lapsed, leader]) {
      expect(sectionsFor(viewer, [])).toEqual(["home", "club"]);
    }
  });

  it("adds Hackathon for any registration, past ones included", () => {
    for (const registrationStatus of [
      "pending",
      "approved",
      "checked_in",
      "waitlisted",
      "rejected",
    ]) {
      expect(sectionsFor(ctx(), [{ registrationStatus }])).toEqual([
        "home",
        "hackathon",
      ]);
    }
  });

  it("adds Hackathon for a judge or a scanner with no registration", () => {
    for (const viewer of [ctx({ isJudge: true }), ctx({ isScanner: true })]) {
      expect(sectionsFor(viewer, [])).toEqual(["home", "hackathon"]);
    }
  });

  it("hides nothing when the portal context could not be read", () => {
    for (const registrations of [undefined, []]) {
      expect(sectionsFor(undefined, registrations)).toEqual([
        "home",
        "hackathon",
        "club",
      ]);
    }
  });

  it("keeps Hackathon when the registrations could not be read", () => {
    expect(sectionsFor(ctx())).toEqual(["home", "hackathon"]);
    expect(sectionsFor(memberCtx())).toEqual(["home", "hackathon", "club"]);
  });

  it("leaves staff nav as it was, with no membership or registration", () => {
    for (const viewer of [
      ctx({ isAdmin: true, isScanner: true }),
      ctx({ isBugTester: true, isScanner: true }),
    ]) {
      expect(sectionsFor(viewer, [])).toEqual([
        "home",
        "hackathon",
        "club",
        "admin",
      ]);
      expect(portalNavSections(viewer, null, [])).toEqual(
        portalNavSections(viewer),
      );
    }
  });
});

describe("portalNavSections for bug testers", () => {
  it("shows the admin tools read-only, minus staff-only pages", () => {
    const sections = portalNavSections(
      ctx({ isBugTester: true, isScanner: true, role: "bug_tester" }),
    );
    expect(sections.map((s) => s.id)).toEqual([
      "home",
      "hackathon",
      "club",
      "admin",
    ]);
    expect(hrefs(sections)).toContain("/admin/hackathons");
    expect(hrefs(sections)).toContain("/admin/judging");
    expect(hrefs(sections)).toContain("/admin/analytics");
    expect(hrefs(sections)).toContain("/admin/subteams");
    // Pages whose queries refuse anyone but full staff.
    expect(hrefs(sections)).not.toContain("/admin/staff");
    expect(hrefs(sections)).not.toContain("/lead");
    expect(hrefs(sections)).not.toContain("/admin/resumes");
    expect(names(sections, "admin")).toEqual(["Semester", "Docs"]);
  });
});

describe("isPortalNavActive", () => {
  it("does not treat /admin as a prefix of every admin page", () => {
    expect(isPortalNavActive("/admin", "/admin")).toBe(true);
    expect(isPortalNavActive("/admin/hackathons", "/admin")).toBe(false);
    expect(
      isPortalNavActive("/admin/hackathons/bloom", "/admin/hackathons"),
    ).toBe(true);
  });

  it("does not treat /dashboard as a prefix of other routes", () => {
    expect(isPortalNavActive("/dashboard", "/dashboard")).toBe(true);
    expect(isPortalNavActive("/hackathons", "/dashboard")).toBe(false);
    expect(
      isPortalNavActive("/dashboard/x", "/dashboard", ["/dashboard"]),
    ).toBe(false);
  });

  it("does not treat /club as a prefix of /club/bootcamp", () => {
    expect(isPortalNavActive("/club", "/club")).toBe(true);
    expect(isPortalNavActive("/club/bootcamp", "/club")).toBe(false);
    expect(isPortalNavActive("/club/bootcamp", "/club/bootcamp")).toBe(true);
  });

  it("does not treat /scan as a prefix of /scan/club", () => {
    expect(isPortalNavActive("/scan", "/scan")).toBe(true);
    expect(isPortalNavActive("/scan/club", "/scan")).toBe(false);
    expect(isPortalNavActive("/scan/club", "/scan/club")).toBe(true);
  });

  it("lights nested routes of an ordinary item", () => {
    expect(isPortalNavActive("/lead/abc", "/lead")).toBe(true);
    expect(isPortalNavActive("/settings/profile", "/settings")).toBe(true);
    expect(isPortalNavActive("/leadership", "/lead")).toBe(false);
  });
});

describe("isPortalNavActive across a whole nav", () => {
  const admin = hrefs(
    portalNavSections(ctx({ isAdmin: true, isScanner: true })),
  );
  const visitor = hrefs(portalNavSections(memberCtx({ isScanner: true })));

  it("lights Club events for an /admin page no other item claims", () => {
    expect(isPortalNavActive("/admin/events/abc", "/admin", admin)).toBe(true);
    expect(isPortalNavActive("/admin/attendees", "/admin", admin)).toBe(true);
  });

  it("leaves Club events dark on a page another item owns", () => {
    expect(isPortalNavActive("/admin/members", "/admin", admin)).toBe(false);
    expect(isPortalNavActive("/admin/hackathons/bloom", "/admin", admin)).toBe(
      false,
    );
    expect(isPortalNavActive("/admin/judging/abc/qr", "/admin", admin)).toBe(
      false,
    );
  });

  it("keeps the two scanners apart", () => {
    expect(isPortalNavActive("/scan/club", "/scan", admin)).toBe(false);
    expect(isPortalNavActive("/scan/club", "/scan/club", admin)).toBe(true);
    expect(isPortalNavActive("/scan", "/scan", visitor)).toBe(true);
    expect(isPortalNavActive("/scan", "/scan/club", visitor)).toBe(false);
  });

  it("lights Club on its own pages and Bootcamp on its own", () => {
    expect(isPortalNavActive("/club", "/club", visitor)).toBe(true);
    expect(isPortalNavActive("/club/pass", "/club", visitor)).toBe(true);
    expect(isPortalNavActive("/club/bootcamp", "/club", visitor)).toBe(false);
    expect(isPortalNavActive("/club/bootcamp", "/club/bootcamp", visitor)).toBe(
      true,
    );
  });
});

describe("navHackathon", () => {
  const edition = {
    id: "11111111-1111-4111-8111-111111111111",
    name: "Example Hack",
    status: "in_progress",
    startDate: new Date("2027-02-26T14:00:00Z"),
    endDate: new Date("2027-02-28T17:00:00Z"),
  };
  const reg = (
    registrationStatus: string,
    overrides: {
      startDate?: DateLike;
      endDate?: DateLike;
      status?: string;
      id?: string;
      name?: string;
    } = {},
  ) => ({ registrationStatus, hackathon: { ...edition, ...overrides } });
  const DURING = new Date("2027-02-27T18:00:00Z");
  const TWO_DAYS_OUT = new Date("2027-02-24T18:00:00Z");
  const FOUR_DAYS_OUT = new Date("2027-02-22T18:00:00Z");
  const AFTER = new Date("2027-03-05T18:00:00Z");

  it("picks an accepted or checked-in hacker's running edition", () => {
    for (const status of ["approved", "checked_in"]) {
      expect(navHackathon([reg(status)], DURING)).toEqual({
        id: edition.id,
        name: edition.name,
      });
    }
  });

  it("starts two days before the edition and not earlier", () => {
    expect(navHackathon([reg("approved")], TWO_DAYS_OUT)).not.toBeNull();
    expect(navHackathon([reg("approved")], FOUR_DAYS_OUT)).toBeNull();
  });

  it("reads the Timestamps a Connect response carries", () => {
    expect(
      navHackathon(
        [
          reg("approved", {
            startDate: timestampFromDate(edition.startDate),
            endDate: timestampFromDate(edition.endDate),
          }),
        ],
        DURING,
      ),
    ).toEqual({ id: edition.id, name: edition.name });
  });

  it("ends with the edition", () => {
    expect(navHackathon([reg("checked_in")], AFTER)).toBeNull();
  });

  it("ignores applications that are not admitted, and cancelled editions", () => {
    for (const status of ["pending", "waitlisted", "rejected"]) {
      expect(navHackathon([reg(status)], DURING)).toBeNull();
    }
    expect(
      navHackathon([reg("approved", { status: "cancelled" })], DURING),
    ).toBeNull();
  });

  it("takes the soonest of two and tolerates no data", () => {
    const later = reg("approved", {
      id: "22222222-2222-4222-8222-222222222222",
      name: "Later Hack",
      startDate: new Date("2027-02-27T14:00:00Z"),
    });
    expect(navHackathon([later, reg("approved")], DURING)?.name).toBe(
      "Example Hack",
    );
    expect(navHackathon([], DURING)).toBeNull();
    expect(navHackathon(undefined, DURING)).toBeNull();
  });
});

describe("portalNavSections with a hackathon in progress", () => {
  const hackathon = { id: "uuid-bloom", name: "Hacklytics: Bloom" };

  it("leads Hackathon with My <edition> on the event page", () => {
    const sections = portalNavSections(ctx(), hackathon);
    expect(names(sections, "hackathon")).toEqual([
      "My Hacklytics: Bloom",
      "Hackathons",
    ]);
    expect(hrefsIn(sections, "hackathon")).toEqual([
      "/hackathons/hacklytics-bloom",
      "/hackathons",
    ]);
    // Home stays first and alone.
    expect(names(sections, "home")).toEqual(["Home"]);
  });

  it("leaves every club link in place", () => {
    for (const viewer of [memberCtx(), ctx({ isProjectLeader: true })]) {
      const plain = portalNavSections(viewer);
      const focused = portalNavSections(viewer, hackathon);
      expect(names(focused, "club")).toEqual(names(plain, "club"));
    }
  });

  it("puts Judging and the check-in desk after Hackathons", () => {
    const sections = portalNavSections(
      ctx({ isJudge: true, isScanner: true }),
      hackathon,
    );
    expect(names(sections, "hackathon")).toEqual([
      "My Hacklytics: Bloom",
      "Hackathons",
      "Judging",
      "Check-in desk",
    ]);
  });

  it("adds nothing without one, and nothing for staff", () => {
    expect(names(portalNavSections(ctx(), null), "hackathon")).toEqual(
      names(portalNavSections(ctx()), "hackathon"),
    );
    // Projects are submitted on Devpost: nobody is sent to a portal page.
    for (const viewer of [ctx(), memberCtx(), ctx({ isAdmin: true })]) {
      expect(hrefs(portalNavSections(viewer, hackathon))).not.toContain(
        "/submit",
      );
    }
    const admin = portalNavSections(
      ctx({ isAdmin: true, isScanner: true, role: "admin" }),
      hackathon,
    );
    expect(names(admin, "hackathon")).toEqual([
      "Hackathons",
      "Check-in desk",
      "Judging",
      "Submissions",
    ]);
  });
});

describe("isPortalNavActive with a deeper item", () => {
  const hrefs = ["/hackathons", "/hackathons/hacklytics-bloom", "/scan"];

  it("lights only My <edition> on its own page", () => {
    expect(
      isPortalNavActive("/hackathons/hacklytics-bloom", "/hackathons", hrefs),
    ).toBe(false);
    expect(
      isPortalNavActive(
        "/hackathons/hacklytics-bloom",
        "/hackathons/hacklytics-bloom",
        hrefs,
      ),
    ).toBe(true);
    expect(
      isPortalNavActive(
        "/hackathons/hacklytics-bloom/checkin",
        "/hackathons/hacklytics-bloom",
        hrefs,
      ),
    ).toBe(true);
  });

  it("keeps Hackathons lit on any other edition's page", () => {
    expect(
      isPortalNavActive("/hackathons/other-hack", "/hackathons", hrefs),
    ).toBe(true);
  });
});
