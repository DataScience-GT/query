# Glossary

| Term | Meaning in this repo |
| --- | --- |
| **query** | This monorepo's name. |
| **Club** | Year-round DSGT operations: membership, club events, bootcamp, club projects. Not tied to a hackathon. |
| **Hackathon / edition** | One `hackathon` row (for example Hacklytics 2027) and everything under it. |
| **Hacklytics** | DSGT's annual data-science hackathon. The event site is `apps/hacklytics-2027`; operations are in the portal. |
| **Portal** | The signed-in part of `apps/web`, route group `(portal)`. |
| **Member** | Someone whose `member` row is active and unexpired. A lapsed row does not count. |
| **Pass** | `member.pass_code`, a QR code for club check-in. It can be rotated and does not depend on membership dates. |
| **Volunteer** | `admin.role` for event helpers. Scans badges once checked in at the edition's registration desk. No admin access. |
| **Bug tester** | Read-only `admin.role`. Reads what staff read, except super-admin pages, judging results and people's personal data. Every write is refused. |
| **Staff** | Active, unexpired admin with role `super_admin`, `admin` or `moderator`. |
| **Project leader** | `project_leader` row. Runs club projects. Not a staff role. |
| **Club project** | An `initiative` row. Members apply with a pitch and an optional resume. Never judged. Public project cards are `club_project` rows. |
| **Hackathon project** | A team or solo submission (`hackathon_project`). Becomes a `judging_entry`, like projects imported from Devpost. |
| **Interest** | "Tell me when registration opens" (`hackathon_interest`). Needs a signed-in user. |
| **Current edition** | The edition whose dates include now, else the newest by start date. Never a `draft` or `announced` one. |
| **Announced** | Public page and interest list, registration closed, not yet the current edition. |
| **Wave** | Accepting a batch of the oldest pending applicants. Each participant's acceptance email is stamped, so a retry is safe. |
| **Judging room** | `judging_room`. It serves one challenge, and projects present there on the schedule. The QR code on its door seats a judge or starts a guest judge's session. |
| **Placements** | `judging_placement` rows: results computed from scores, visible once published. Older editions use `hackathon_result`. |
| **Bootcamp term** | A string like `2026-fall` in `member.bootcamp_term`. Access checks this, not the `bootcamp_member` boolean. |
