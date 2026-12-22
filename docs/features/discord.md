# Discord link

Hacklytics hackers, judges and volunteers connect their Discord account from the portal. The site publishes a few metadata values for the user, which Discord's Linked Roles ties the server's roles to. When the bot is set up (see [Setup](#setup)), the application's bot user also adds and removes those roles itself through Discord's REST API, with `Authorization: Bot <token>`. There is no gateway connection and no hosted process: the backend makes the calls during a sync.

With the bot on, each sync (after the metadata is published) looks the person up in the server and adds the managed roles they hold and removes the managed ones they no longer hold. Someone who is not in the server is added to it with their own token (the `guilds.join` scope the link asks for) and the roles they hold. A person who linked before that scope was asked for cannot be added; Discord refuses, the sync still counts as done, and they get roles from Linked Roles or when they link again. Any other bot failure (Discord down, a rate limit longer than 5 seconds) leaves the link pending and the daily job tries again. Unlink, and linking a different account, take the managed roles off first. The bot only touches the roles it is configured with, never any other.

Discord is also a sign-in option on `/login`, on the same application. That is a separate thing: signing in with Discord grants no roles and links nothing. See [Signing in with Discord](#signing-in-with-discord).

## Who can link

Three roles, held independently. One person can hold several, and the site publishes all of them in one update. The model is `Roles` in `apps/api/internal/discord/roles.go`; `ContextFor` reads it from the database and `ResolveConnectTarget` (`link.go`) refuses anyone who holds none.

| Role | Who | Joining is |
| --- | --- | --- |
| Hacker | A participant whose status is `approved` or `checked_in`, from the moment they are accepted. "I'm coming" on the hackathon Overview (`attendance_confirmed_at`) is attendance tracking only and gates nothing here. A banned email (`hackathon_ban`) holds no hacker role whatever the row says, since a status change can accept someone after a ban; judge and volunteer are left to their own rows. | Optional |
| Judge | A `judge` row for that edition with `is_active` true, which is what approval sets. A pending, rejected or removed judge holds nothing. | Required |
| Volunteer | An active, unexpired `admin` row with role `volunteer` (added on the staff page). Volunteers are org-wide, not per edition, so the role applies to any edition that is `open`, `closed` or `in_progress`: registration has opened and the event is not over. Not a draft, an announcement, a finished or a cancelled edition. Full staff are not volunteers. Also an `approved` volunteer application for that edition (`volunteer.ApprovedEditions` in `apps/api/internal/volunteer`), from the announcement until the edition is over; a decline, a withdrawal or a pending application holds nothing. Either one is enough. | Required |

Judges and volunteers need no registration. The edition is the one in the link (`?hackathon=ID`), or, from Discord's verification URL, the newest edition that is not cancelled or over in which the person holds a role. Someone who holds more than one role (a judge who also volunteers, say) gets all of them. Judges cannot compete, so nobody is both a hacker and a judge in one edition. One Discord account links to one person: `discord_link.discord_user_id` is unique, and the same account may not sit on another person's registration for that hackathon.

Where the link is stored:

- `discord_link` holds one row per user: the Discord id and username, and the person's OAuth tokens, encrypted (see [Taking roles back](#taking-roles-back)). Every link writes it.
- An accepted hacker's link is also copied onto their `hackathon_participant` row (`discord_*` columns), which carries the Ramadan choice and feeds the admin roster. Hackers who linked before judges and volunteers could keep that link as it is: the portal reads the participant row first, then `discord_link`.
- Unlink clears the roles on Discord first, then clears both stores. It does not need the person to be eligible, so someone moved out of the accepted statuses, or removed as a judge, can still unlink.

## Taking roles back

Discord changes a person's Linked Roles metadata only with that person's own token, so a role is not revoked unless the site kept the token. It does: at link time the callback stores the access token, refresh token and expiry in `discord_link`, encrypted with AES-256-GCM. The key comes from `AUTH_SECRET` through HKDF under its own label (`query/discord/token/v1`), so no new variable is needed, and each value is bound to its person, so a copy on another row does not open. Tokens are never logged and no `DiscordService` method returns them. If `AUTH_SECRET` is rotated the stored tokens stop opening, and those links become as unrevocable as the legacy ones below.

`Discord.SyncRoles(ctx, userID)` (`apps/api/internal/discord/sync.go`) re-derives the person's roles for the edition the link flow would pick, refreshes the access token when it is near its end (storing the rotated pair), and publishes the metadata. A person who holds no role gets all five fields at 0. Nothing is sent when the metadata would not change (`discord_link.roles_sig` holds what was last published). It never throws into the change that called it: it logs and the change stands, as `AutoAssignBlooms` does. A sync that does not land (Discord down, a refresh failing) leaves the link pending, so the daily job tries again.

One person's syncs, links and unlinks take turns. Each runs inside a transaction that holds a per-person advisory lock (`withLock`, `pg_advisory_xact_lock` on `discord:<user id>`) for the whole of derive, refresh, publish and write-back, across the Discord calls (each has an 8 second timeout, and the lock wait gives up after 30). That is what stops two refreshes from racing on a single-use refresh token, two publishes from landing out of order, and a sync that read the old link from putting roles back on an account an unlink has just cleared. Work inside the lock uses its own transaction, never the pool.

It runs after commit on:

| Change | Where |
| --- | --- |
| A judge approved, switched off, added or removed | `JudgeService.SetActive`, `Create`, `Remove` |
| A volunteer granted, switched off, renewed with a new end date, or removed | `AdminService.Create`, `Update`, `Remove` |
| A volunteer application approved or declined, or withdrawn by the applicant | `VolunteerService.Decide`, `Withdraw` |
| An edition moved to or from `completed` or `cancelled` | `HackathonService.Update` |
| A hacker's status changed in any direction, banned (which also declines their volunteer applications), or withdrawn | `HackathonAdminService.UpdateParticipantStatus`, `BatchUpdateParticipantStatus`, `AcceptWave`, `SendMassAcceptanceEmails`, `BanFromHackathons`, and `HackathonService.WithdrawRegistration`. Moving out of the accepted statuses takes the hacker roles back; moving in gives them, so a returning hacker whose link dates from an earlier edition gets the flower role as soon as they are accepted, without pressing "Update my roles". |
| Unlink | `DiscordService.UnlinkDiscord`: the roles are zeroed with the stored token before the row is deleted. If Discord cannot be reached the unlink fails with an error and nothing is deleted. |
| Linking a different Discord account | `DiscordService.CompleteLink` zeroes the old account first, with the old account's token, then stores the new link. If the old account cannot be reached the link does not move. Linking X, unlinking, then linking Y, or linking Y straight over X, leaves the roles only on Y. |

A batch can touch more people than one request should wait for (up to 2500 status changes, any number of bans). Those changes mark **every** linked person among them pending, in the same transaction as the change (`roles_sig` set to null by `discord.MarkRolesPending`), then sync as many as fit in 100 people or 15 seconds. Nothing is left looking synced that is not.

The daily job `POST /api/cron/application-reminders` also runs `Discord.SweepExpired` (the Next route forwards to Go's `POST /cron/application-reminders`, `apps/api/cmd/server/routes_cron.go`). It takes two kinds of link: those pending, and volunteers whose published `volunteer` is still 1 (`roles_sig` ends in `v1`) although the admin row has expired or been switched off, which has no event of its own. Each run takes at most 200 people and stops after 20 seconds, the bound that matters; whoever it does not reach is first in line the next day. They are taken by `sync_attempted_at`, never-tried first and then longest ago, so a link that keeps failing goes to the back instead of holding a slot. A link whose tokens are missing or will not open gets `roles_sig = 'unreachable'` after one try and leaves the job for good; linking again repairs it. The cron route also holds the reminder mail's own guarantee: a draft is stamped as taken before its mail is sent, so a Scheduler retry never mails one twice. The same route first runs the [data cleanup](../operations/data-retention.md).

If Discord answers `invalid_grant` to a refresh, the person withdrew the connection (or the token was replaced and lost). The link is dropped: the `discord_link` row and the copy on a registration are deleted. A refresh that fails for any other reason (a Discord outage) leaves the link alone; the next change or the next day's job tries again.

Not covered:

- **Links made before tokens were stored** have no token, so their roles cannot be changed from here. Today that is hackers' `accepted`, flower and Ramadan values, since judges and volunteers could not link before. To revoke one by hand, ask the person to remove the Hacklytics connection under Discord Settings > Connections, or to press "Update my roles" in the portal (which stores a token, after which everything above applies). Taking the server role away by hand is not enough on its own: Linked Roles lets them claim it again while their metadata still qualifies.
- **An edition ending** clears its roles. `rolesFor` (`roles.go`) gives no hacker, judge or volunteer role for a `completed` or `cancelled` edition. Moving an edition to either (or back) with `HackathonService.Update` marks everyone linked who held a role for it pending, in the status transaction (`MarkEditionRolesPending`: participants, judges, approved volunteer applicants and the volunteer staff tier, whose role follows whichever editions are live), then syncs up to 100 of them inline. The daily job takes the rest, as many as fit in its 20 seconds (at most 200). A change across the announced/open line (draft to announced, announced to open, or back) moves only volunteer roles, so it marks only the approved volunteer applicants and the volunteer staff tier (`MarkStatusChangePending`); the marks are made again after the status commits, for anyone given a role while it was in flight.
- Saying "I'm coming" does not change roles either way; an organizer changing the status is what takes a hacker's roles back.
- A person whose roles apply in more than one live edition is synced for the newest, the same one a fresh link uses.

## What the hacker sees

- Accepted and not linked: the dashboard's next step reads "Join the Hacklytics Discord" and the hackathon Overview shows the same card, whether or not they pressed "I'm coming". The button goes to `/api/discord/connect` and, after a successful link, sends them to the server invite. Their flower shows from acceptance, because it is also their meal wave.
- The "I'm coming" button stays on the Overview. It stamps `attendance_confirmed_at` so organizers can see who has answered and free the seats of those who never do. It has no step of its own on the dashboard and does not touch Discord.
- Participants who answered "Yes" to Ramadan fasting see an unticked checkbox: "Add the Ramadan meals role. Others in the server can see your roles." Nobody else sees it.
- Linked: "Linked as @name", their flower, "Update my roles" (runs the same flow again and returns to the portal) and "Unlink".
- Inside Discord the hacker opens the server menu, then Linked Roles, and connects Hacklytics to claim their roles. Without the bot, roles are claimed by the user in Discord and the site cannot hand them out; with it, they are assigned for them.
- Unlink only clears what the site stored. The connection stays in Discord until the user removes it under Settings > Connections.

## What judges and volunteers see

- Judges: a card at the top of the judge page (`/judge`). It reads "Join the Hacklytics Discord. It's required for judges: schedules and room changes are posted there." The approval email and the added-by-organizer email say the same and point to the portal step.
- Volunteers: the same card at the top of the check-in desk (`/scan`): "It's required for volunteers: shifts and desk changes are posted there." There is no volunteer email, because a volunteer is added on the staff page and nothing is sent; the card is the notice.
- A volunteer who was approved without the staff tier sees the same card on their application page (`/hackathons/<slug>/volunteer`) once the application is confirmed, and returns there after linking.
- Someone who is both reads "judges and volunteers". After linking they return to the page the card is on (hackers to the hackathon page, judges to `/judge`, staff-tier volunteers to `/scan`, approved applicants to their application page), or go on to the server invite.
- Judges and volunteers have no flower and no Ramadan choice.

## Flowers

Only hackers have a flower ("Your bloom"). In code and the database it is a food group, because it also decides the meal wave. The eight groups live in one place, `Blooms` in `apps/api/internal/discord/config.go` (mirrored for the browser as `FOOD_GROUPS` in `apps/web/lib/discord-config.ts`). Each has a stable `key` (stored in the database), a `number` (sent to Discord as `food_group`) and a display name. Changing the list needs no migration. Keep numbers stable once server roles point at them.

| Number | Flower |
| --- | --- |
| 1 | Cherry Blossom |
| 2 | Sunflower |
| 3 | Tulip |
| 4 | Lily |
| 5 | Lotus |
| 6 | Daisy |
| 7 | Orchid |
| 8 | Rose |

Assignment is automatic and does not wait for the "I'm coming" answer. Whenever anyone is accepted or checked in (single or bulk status change, acceptance wave, mass acceptance email, event check-in), every accepted participant without a flower gets one right after, oldest registration first. Each takes the flower with the fewest members in that hackathon (ties random). The assignment runs in a transaction that locks the hackathon row, so concurrent assignments stay balanced. Existing flowers are never changed. If the assignment fails, the acceptance still stands and the flower is assigned the first time the participant's Discord card loads or they link.

## Setup

1. In the [Discord developer portal](https://discord.com/developers/applications) create an application.
2. OAuth2: add the redirect `https://datasciencegt.org/api/discord/callback` (the link) and `https://datasciencegt.org/api/auth/callback/discord` (sign-in). Copy the client ID and client secret.
3. General Information: set "Linked Roles Verification URL" to `https://datasciencegt.org/api/discord/connect`. It needs no hackathon parameter; the site picks the newest live edition in which the user holds a role.
4. Register the metadata fields once, from a laptop:

   ```
   DISCORD_CLIENT_ID=... DISCORD_BOT_TOKEN=... node tooling/scripts/src/discord-register-metadata.ts
   ```

   This registers five fields, the most Discord allows: `accepted`, `food_group` (labelled "Bloom"), `ramadan`, `judge` and `volunteer`. The call replaces the whole set, so **re-run it once** after this change ships; the first three are unchanged. The bot token is the application's own credential for this call.
5. In the server, create the roles, then Server Settings > Roles > (role) > Links > add requirement:
   - Flowers: `food_group` equals 1 for Cherry Blossom, up to 8 for Rose (see the table). Role names in the DS@GT server are "Bloom · <flower>".
   - Ramadan meals: `ramadan` equals true.
   - Optional Hacklytics role ("Hacker"): `accepted` equals true. It means a hacker who is accepted (approved or checked in), the moment they are accepted. It does not wait for "I'm coming".
   - "Hacklytics 2027 Judge": `judge` equals true.
   - "Hacklytics 2027 Volunteer": `volunteer` equals true.

   Each requirement is on its own role; give a role only the one requirement it needs. Judges and volunteers are sent `food_group` and `ramadan` as 0, which no flower or Ramadan role matches.
6. Optional, the bot. In the application's Bot page copy the token, then invite the bot to the server with the `bot` scope and the Manage Roles and Create Instant Invite permissions. Move the bot's own role above every role it manages in Server Settings > Roles, or Discord refuses. Set `DISCORD_GUILD_ID`, `DISCORD_BOT_TOKEN` and `DISCORD_ROLE_IDS` (see [Configuration](#configuration)). At startup the backend checks the bot read-only (token, server membership, that every managed role exists, sits below the bot's highest role and is not a Linked Role, and that the bot has Manage Roles) and logs one line: `discord bot ready`, or `discord bot not ready` with each problem. Read it in the Cloud Run logs of `query-backend` before accepting anyone. Once the bot is live, remove the Linked Roles requirement from the roles it manages, so the roles do not depend on people claiming them. Links already in sync are not revisited by themselves: migration `00005_discord_bot_backfill`, shipped after the bot was live, marked them pending once so existing members got their roles at the next daily run. A backfill like it must ship after the bot code is serving, or the old revision syncs the marks away without the bot.
7. Create the client secret in Secret Manager and let the App Hosting backend read it:

   ```
   firebase apphosting:secrets:set discord-client-secret
   firebase apphosting:secrets:grantaccess discord-client-secret --backend query
   ```

## Each new Hacklytics

The bot finds roles by id, not by name, so the same roles serve every year and nothing is redeployed.

1. Mark the finished edition completed. Every Hacker, Judge, Volunteer, Bloom and Ramadan role it gave is taken back.
2. In Discord, rename the year roles ("Hacklytics 2027 Hacker" to "Hacklytics 2028 Hacker", and Judge and Volunteer). Bloom and Ramadan carry no year.
3. Create the new edition in the admin portal. Roles follow as people are accepted and link.

## Configuration

`apphosting.yaml` sets the three runtime variables. The app id and the invite are public and live there as values; only the client secret is a secret.

| Variable | Source | Notes |
| --- | --- | --- |
| `DISCORD_CLIENT_ID` | `apphosting.yaml` value | The application id. |
| `DISCORD_INVITE_URL` | `apphosting.yaml` value | A permanent `https://` invite to the DS@GT server. |
| `DISCORD_CLIENT_SECRET` | secret `discord-client-secret` | Needs the `grantaccess` step above. |
| `DISCORD_GUILD_ID` | optional | The server's id. The bot is on only when this, the token and at least one role are set. |
| `DISCORD_BOT_TOKEN` | optional secret | The bot's token. Also used by the setup script on a laptop. Never logged. |
| `DISCORD_ROLE_IDS` | optional | List of `key=roleId`, separated by spaces (the deploy joins variables with commas) or commas. Keys: `hacker`, `judge`, `volunteer`, `ramadan`, and the eight bloom keys (`cherry_blossom`, `sunflower`, `tulip`, `lily`, `lotus`, `daisy`, `orchid`, `rose`). An unknown key or a non-numeric id turns the whole bot off. |
| `AUTH_SECRET` | existing | Also the source of the key that encrypts stored Discord tokens. No new variable. |

Unless the three app variables are set the feature is hidden and `/api/discord/*` answers 404. Without the bot variables everything works as before, through Linked Roles alone.

## Flow

`GET /api/discord/connect?hackathon=ID&ramadan=1|0&then=invite` checks the user holds a role for that edition (see [Who can link](#who-can-link)), signs a 10 minute `state` (HMAC with `AUTH_SECRET`: user, hackathon, Ramadan choice, destination, nonce, expiry) and redirects to Discord with scopes `identify role_connections.write guilds.join`. The route is a thin wrapper: `DiscordService.StartLink` (`packages/contract/proto/query/v1/discord.proto`, handler `apps/api/internal/rpc/discord`, logic in `apps/api/internal/discord/link.go`) checks the session, the limit of ten attempts an hour and who may link, and signs the state; the route sets it in a cookie and redirects.

`GET /api/discord/callback` calls `DiscordService.CompleteLink`, which verifies the state signature, expiry and signed-in user, exchanges the code, reads `/users/@me`, stores the Discord id, username and time, then `PUT`s `/users/@me/applications/{client id}/role-connection` as the user. The metadata is built by `MetadataFor` (`roles.go`) from the roles the person holds:

| Key | Value |
| --- | --- |
| `accepted` | 1 only for an accepted hacker, else 0 |
| `food_group` | The flower number for an accepted hacker, else 0 |
| `ramadan` | 1 only when opted in and fasting is "Yes", for an accepted hacker, else 0 |
| `judge` | 1 or 0 |
| `volunteer` | 1 or 0 |

All five are always sent, so a role that no longer applies is overwritten. If that `PUT` fails the stored link is rolled back to what it was before (or removed, when the previous account's roles were just cleared). The tokens are stored encrypted, as described under [Taking roles back](#taking-roles-back). Failures return to the page the person's card is on (the hackathon page, `/judge` or `/scan`) with `?discord=error&reason=` (`bad_code`, `rate_limited`, `discord_denied`, `discord_error`, `already_linked`, `not_accepted`, `bad_state`, `cancelled`); success returns `?discord=linked` or goes to the invite.

## Signing in with Discord

`/login` offers Discord next to Google and the email code (`packages/auth/src/discord.ts`). It is registered only when `DISCORD_CLIENT_ID` and `DISCORD_CLIENT_SECRET` are both set, and the button shows under the same condition. `DISCORD_INVITE_URL` is not needed for sign-in.

- It asks for the scopes `identify email`, never `role_connections.write`. A sign-in token cannot publish Linked Roles metadata.
- Nothing on the sign-in path calls Discord's role-connection endpoint or sets `hackathon_participants.discord_*`. Auth.js stores the usual `user` and `account` rows and nothing else. Roles still come only from `/api/discord/connect` and its callback, after a hacker is accepted, and only if they press the button there. The Discord account they signed in with and the one they link may differ.
- Only a verified email counts. Discord's profile has `verified`; the `signIn` callback refuses the sign-in unless it is `true` and an email is present. The provider links to an existing member by email like Google does, so an address Discord has not confirmed must never be used.

## Admin

Attendee details and the CSV export include Discord username, food group and Ramadan opt-in. Bug testers are refused on those reads.
