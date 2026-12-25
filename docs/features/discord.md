# Discord link

Hacklytics hackers, judges and volunteers connect their Discord account from the portal and get server roles. The site publishes metadata values for the person, which Discord's Linked Roles ties to roles. With the [bot](#setup) on, the backend also adds and removes those roles itself over Discord's REST API. There is no gateway connection and no separate process.

With the bot on, each sync also:

- adds the managed roles the person holds and removes the managed ones they no longer hold. Roles the bot is not configured with are never touched.
- adds a person who is not in the server, using their own token (the `guilds.join` scope). A link made without that scope cannot be added. The sync still counts as done, and they get roles from Linked Roles or by linking again.
- leaves the link pending if the bot call fails (Discord down, a rate limit over 5 seconds), for the daily job to retry.

[Signing in with Discord](#signing-in-with-discord) is separate. It grants no roles and links nothing.

## Who can link

| Role | Who | Joining is |
| --- | --- | --- |
| Hacker | A participant with status `approved` or `checked_in`, from acceptance. A banned email holds no hacker role. "I'm coming" (`attendance_confirmed_at`) only tracks attendance | Optional |
| Judge | A `judge` row for that edition with `is_active` true, which approval sets | Required |
| Volunteer | An active, unexpired `admin` row with role `volunteer` (any edition that is `open`, `closed` or `in_progress`), or an approved volunteer application for that edition (from the announcement until it is over). Full staff are not volunteers | Required |

- One person can hold several roles. Judges cannot compete, so nobody is both a hacker and a judge in one edition.
- Judges and volunteers need no registration.
- The edition is the one in the link (`?hackathon=ID`). Without it, the newest edition that is not cancelled or over in which the person holds a role.
- One Discord account links to one person. `discord_link.discord_user_id` is unique.

The rules are in `apps/api/internal/discord/roles.go` and `link.go`.

`discord_link` holds one row per user: Discord id, username and encrypted tokens. An accepted hacker's link is also copied to their `hackathon_participant` row (`discord_*` columns), which carries the Ramadan choice and feeds the admin roster. The portal reads the participant row first, then `discord_link`.

Unlink removes the roles on Discord first, then clears both. It works even for someone who is no longer eligible.

## Taking roles back

Linked Roles metadata can only be changed with the person's own token. The callback stores the access token, refresh token and expiry in `discord_link`, encrypted with AES-256-GCM. The key comes from `AUTH_SECRET` through HKDF (label `query/discord/token/v1`), and each value is bound to its person. Tokens are never logged or returned by any `DiscordService` method.

Rotating `AUTH_SECRET` makes the stored tokens unreadable. The bot still adds and removes its roles, which needs only the bot token, but the metadata can no longer be changed.

`Discord.SyncRoles(ctx, userID)` (`apps/api/internal/discord/sync.go`) works out the person's roles again and publishes them, all zeros if they hold none. It never fails the change that called it.

- Syncs, links and unlinks for one person take turns under an advisory lock, so two token refreshes cannot race and a stale sync cannot restore roles after an unlink.
- Each Discord call times out after 8 seconds. The lock wait gives up after 30.

It runs after commit on:

| Change | Where |
| --- | --- |
| Judge approved, switched off, added or removed | `JudgeService.SetActive`, `Create`, `Remove` |
| Volunteer staff tier granted, switched off, renewed or removed | `AdminService.Create`, `Update`, `Remove` |
| Volunteer application approved, declined or withdrawn | `VolunteerService.Decide`, `Withdraw` |
| Hacker accepted, moved to another status, banned, withdrawn or checked in | `HackathonAdminService` status changes and bans, `HackathonService.WithdrawRegistration`, the check-in desk |
| Edition status changed | `HackathonService.Update`. To or from `completed` or `cancelled` affects everyone holding a role for it, other role-changing moves only volunteers |
| Unlink | `DiscordService.UnlinkDiscord`. If Discord cannot be reached, it fails and nothing is deleted |
| Linking a different account | The old account is cleared first. If it cannot be, the link does not move |

A batch change (up to 2500 status changes, or bans) marks every linked person pending in the same transaction, then syncs as many as fit in 100 people or 15 seconds. The daily job takes the rest.

### The daily job

`POST /api/cron/application-reminders` also runs `Discord.SweepExpired`. It picks up:

- pending links,
- volunteers still published as volunteers whose `admin` row expired or was switched off.

Each run takes at most 200 people and stops after 20 seconds, oldest attempt first. With the bot off, a link with missing or unreadable tokens is marked `unreachable` and skipped from then on. Linking again repairs it.

If Discord answers `invalid_grant` to a refresh, the person withdrew the connection. The link is deleted and the bot removes its roles. Any other refresh failure keeps the link for a later try.

### By hand

A link with no stored token cannot have its metadata changed. To revoke it, ask the person to remove the Hacklytics connection under Discord Settings > Connections, or to press "Update my roles" in the portal. Removing a server role by hand is not enough while the role still has a Linked Roles requirement, because they can claim it again.

A person with roles in more than one live edition is synced for the newest.

## What hackers see

- Accepted and not linked: the Discord card on the hackathon Overview, and "Join the Hacklytics Discord" as the dashboard's next step. During the event, showing the check-in pass comes first.
- The button goes to `/api/discord/connect`, then to the server invite.
- Hackers who answered "Yes" to Ramadan fasting see a checkbox: "Add the Ramadan meals role. Others in the server can see your roles."
- Linked: "Linked as @name", their flower, "Update my roles" and "Unlink".
- To claim roles by hand: server menu > Linked Roles > connect Hacklytics. With the bot on, roles are added for them.
- Unlink removes the roles and the site's copy. The connection stays in their Discord settings until they remove it.

## What judges and volunteers see

- Judges: a card on `/judge`, "It's required for judges: schedules and room changes are posted there." The approval and added-as-judge emails point to it.
- Staff-tier volunteers: the same card on the check-in desk (`/scan`). No email is sent for the staff tier.
- Approved volunteer applicants: the card on `/hackathons/[id]/volunteer`.
- After linking they return to the page the card is on, or go to the invite.

## Flowers

Only hackers have a flower ("Your bloom"). The code calls it a food group because it also decides the meal wave. The list is `Blooms` in `apps/api/internal/discord/config.go`, mirrored as `FOOD_GROUPS` in `apps/web/lib/discord-config.ts`. The database stores the key and Discord gets the number. Keep numbers stable once server roles point at them.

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

When anyone is accepted or checked in, every accepted participant without a flower gets one, oldest registration first: the flower with the fewest members, ties random. An existing flower never changes. If assignment fails, the acceptance stands and the flower is assigned when their Discord card loads or they link.

## Setup

1. Create an application in the [Discord developer portal](https://discord.com/developers/applications).
2. Under OAuth2 add the redirects `https://datasciencegt.org/api/discord/callback` (link) and `https://datasciencegt.org/api/auth/callback/discord` (sign-in). Copy the client ID and secret.
3. Under General Information set "Linked Roles Verification URL" to `https://datasciencegt.org/api/discord/connect`.
4. Register the metadata fields from a laptop. This needs the token from the application's Bot page, even if you skip the bot in step 6. The call replaces the whole set, so run it again whenever the fields change.

   ```
   DISCORD_CLIENT_ID=... DISCORD_BOT_TOKEN=... node tooling/scripts/src/discord-register-metadata.ts
   ```

   It registers the five fields Discord allows: `accepted`, `food_group` ("Bloom"), `ramadan`, `judge` and `volunteer`.
5. Create the roles in the server, then give each one requirement under Server Settings > Roles > (role) > Links:

   | Role | Requirement |
   | --- | --- |
   | "Bloom · <flower>" | `food_group` equals the flower's number |
   | Ramadan meals | `ramadan` equals true |
   | Hacker (optional) | `accepted` equals true |
   | "Hacklytics 2027 Judge" | `judge` equals true |
   | "Hacklytics 2027 Volunteer" | `volunteer` equals true |

6. Optional, the bot:
   - Copy the token from the application's Bot page.
   - Invite the bot with the `bot` scope and the Manage Roles and Create Instant Invite permissions.
   - Move the bot's role above every role it manages, or Discord refuses.
   - Set `DISCORD_GUILD_ID`, `DISCORD_BOT_TOKEN` and `DISCORD_ROLE_IDS` ([Configuration](#configuration)).
   - Before accepting anyone, find `discord bot ready` or `discord bot not ready` (with the problems) in the `query-backend` Cloud Run logs.
   - Remove the Linked Roles requirement from the roles the bot manages, so they do not depend on people claiming them.
7. Put the client secret in Secret Manager and let both services read it. For App Hosting:

   ```
   firebase apphosting:secrets:set discord-client-secret
   firebase apphosting:secrets:grantaccess discord-client-secret --backend query
   ```

   The Go service also needs `discord-client-secret` and `discord-bot-token` ([Deployment](../operations/deployment.md)).

Turning on the bot does not revisit links that are already in sync. To backfill, ship a migration that marks them pending, like `00005_discord_bot_backfill`. Ship it only after the bot code is serving, or the old revision clears the marks without using the bot.

## Each new Hacklytics

The bot finds roles by id, so the same roles serve every year with no redeploy.

1. Mark the finished edition completed. Its roles are taken back.
2. Rename the year roles in Discord (Hacker, Judge, Volunteer).
3. Create the new edition in the admin portal. Roles follow as people are accepted and link.

## Configuration

| Variable | Set in | Notes |
| --- | --- | --- |
| `DISCORD_CLIENT_ID` | `apphosting.yaml` and `ci.yml` | Application id, public |
| `DISCORD_CLIENT_SECRET` | secret `discord-client-secret`, both services | |
| `DISCORD_INVITE_URL` | `ci.yml` | Permanent `https://` server invite |
| `DISCORD_GUILD_ID` | `ci.yml` | Server id |
| `DISCORD_BOT_TOKEN` | secret `discord-bot-token` | Never logged. Also used by the setup script |
| `DISCORD_ROLE_IDS` | `ci.yml` | `key=roleId` pairs separated by spaces or commas. Keys: `hacker`, `judge`, `volunteer`, `ramadan`, `cherry_blossom`, `sunflower`, `tulip`, `lily`, `lotus`, `daisy`, `orchid`, `rose`. An unknown key or non-numeric id turns the bot off |
| `AUTH_SECRET` | existing | Also the source of the token encryption key |

`ci.yml` is the Go service's deploy step. Linking is off (`/api/discord/*` answers 404) unless the Go service has the client ID, client secret and invite URL. The bot is on only with the guild ID, token and at least one role. Without the bot, roles come from Linked Roles alone.

## Flow

`GET /api/discord/connect?hackathon=ID&ramadan=1|0&then=invite` calls `DiscordService.StartLink`, which checks the session, the limit of ten attempts an hour and that the person holds a role. It signs a 10 minute `state` (HMAC with `AUTH_SECRET`), and the route sets it in a cookie and redirects to Discord with scopes `identify role_connections.write guilds.join`.

`GET /api/discord/callback` calls `DiscordService.CompleteLink`, which:

1. Verifies the state's signature, expiry and signed-in user.
2. Exchanges the code and reads the Discord account.
3. Stores the link and encrypted tokens.
4. Publishes the metadata with the person's token. If that fails, the link is rolled back.

| Key | Value |
| --- | --- |
| `accepted` | 1 for an accepted hacker |
| `food_group` | Flower number for an accepted hacker |
| `ramadan` | 1 for an accepted hacker who opted in and answered "Yes" to fasting |
| `judge` | 1 or 0 |
| `volunteer` | 1 or 0 |

All five are always sent, 0 where they do not apply, so an old role is overwritten.

Success returns `?discord=linked` or goes to the invite. Failure returns `?discord=error&reason=` with `bad_code`, `rate_limited`, `discord_denied`, `discord_error`, `already_linked`, `not_accepted`, `bad_state` or `cancelled`, to the card's page, or `/dashboard` when no edition is known.

## Signing in with Discord

`/login` offers Discord next to Google and the email code (`packages/auth/src/discord.ts`), when `DISCORD_CLIENT_ID` and `DISCORD_CLIENT_SECRET` are set.

- It asks for `identify email` only, so a sign-in token cannot publish role metadata. Nothing on the sign-in path sets roles or `discord_*` columns.
- Only a verified email signs in. The provider links to an existing member by email, so an address Discord has not confirmed must never be used.
- The account used to sign in and the account linked for roles may differ.

## Admin

Attendee details and the CSV export include Discord username, food group and Ramadan opt-in. Bug testers are refused on those reads.
