# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

Three groups, weighted equally:

- **Hackathon participants.** Students, many from other schools, applying to and attending Hacklytics, DS@GT's 36-hour data science hackathon in Atlanta. Jobs: apply, form or join a team, get accepted, check in at the door, follow the schedule and announcements, submit a project, see results. Many are first-time users on a phone.
- **Club members.** Georgia Tech students in Data Science at Georgia Tech (DS@GT). Jobs: join for free, check in at club meetings and workshops, add and follow the bootcamp, apply to club projects and subteams, keep a resume in the resume book.
- **Staff.** Club officers and hackathon organisers (admins), judges and volunteers. Jobs: run club events and attendance, approve members, project leaders and subteam applicants, run a hackathon edition (registrations, check-in desk, announcements, store, points), and run judging (rooms, schedules, scoring, results).

## Product Purpose

The one signed-in portal for DS@GT and Hacklytics. Success: a first-time hacker gets from sign-in to a check-in pass without help, a member finds their next club action in one glance, and staff run an event day from a laptop or phone without a spreadsheet.

## Operating Context

- The hackathon and the club are separate domains that share one account and one portal. A hacker needs no club membership. Hackathon check-in (hackers, judges, volunteers, the staff check-in desk and the edition scanner) is a different system from club event check-in (meetings, workshops, member passes). Never merge or cross-link the two.
- Event days are on phones, at a door, under time pressure: QR passes, scanners and codes must work one-handed and fast.
- Staff tools run on laptops during planning and on phones at the door.

## Capabilities and Constraints

- Next.js 16 App Router in `apps/web` (public site plus portal under `app/(portal)`), backed by a Go Connect service in `apps/api`. Auth.js sessions: Google, Discord when configured, or an emailed code.
- Shared styling in `@query/ui` (`packages/ui/src/classes.ts`): page and admin containers, titles, buttons, inputs, tabs, empty states.
- Roles: visitor, hacker (per edition registration status), member, project leader, judge, volunteer, scanner, admin, super admin, bug tester (read-only admin).
- Old URLs must keep working: a page that moves or merges leaves a redirect.

## Brand Commitments

- Name: "DS@GT" for short mentions, "Data Science at Georgia Tech" in sentences; never "DSGT".
- Portal look: dark #050505 default, brand teal #00A8A8, Geist type, light theme as a toggle. `/hacklytics` keeps the event's own pink pixel style.
- Copy is sentence case, plain and direct.

## Product Principles

1. Each person sees their next step first: the action that matters today leads the page.
2. One name per thing: the nav label, the page title and the button that opens it agree.
3. Club and hackathon stay visibly separate, in navigation and in check-in.
4. Event-day flows are fast on a phone before they are complete on a desktop.

## Accessibility & Inclusion

WCAG 2.2 AA: contrast, keyboard paths, focus states, 44px touch targets on phones, labelled form fields, reduced motion respected.
