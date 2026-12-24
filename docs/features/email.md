# Email

The site sends email for sign-in codes, hackathon acceptances and announcements, club decisions, and judging notices. This page covers how mail leaves the app, how mass sends are kept inside what the mail account and the host can take, and which send is resumable. Organisers use the sends. Developers adding a template or a new bulk send should follow the pattern here.

Provider setup (SMTP host, user, password, `EMAIL_FROM`) is in [`@query/auth`](../packages/auth.md) and [Environment](../operations/environment.md).

## Why limits exist

Production sends through a consumer Gmail account, about 500 recipients a day, shared with sign-in codes. A wave sized at the whole quota would leave no room for people signing in for the rest of the day. The host (Cloud Run) also kills a request at 300 seconds. So every bulk send is bounded, concurrent but not unlimited, and recorded per recipient so a killed request can be resumed without mailing anyone twice.

Switching to a bulk provider is a config change. Point `EMAIL_SERVER_*` and `EMAIL_FROM` at it and raise the limits below.

## How a message is sent

`apps/api/internal/mail/` (`mail.go`, `smtp.go`, `templates.go`, `shell.go`).

- `Mailer` owns one process-wide pool of SMTP connections (`mail.FromEnv`), opened on first send and reused. `EMAIL_MAX_CONNECTIONS` (default 5) caps the sends in flight and `EMAIL_MAX_MESSAGES` (default 100) is how many messages a connection carries before it is closed. A connection per message paid a full connect and login for every recipient.
- Every template builds a `mail.Email` (`To`, `Subject`, `Heading`, `Paragraphs`, optional `CTALabel` and `CTAURL`, and `Hacklytics`) and hands it to `Mailer.Send`. That method renders the shared HTML shell (`shell.go`: a white card under a dark header with the homepage's art, everything left-aligned, tables and inline styles only; the sign-in code and link emails use the same look from the TypeScript copy, `packages/auth/src/email-shell.ts`) and a plain-text alternative. The Hacklytics shell (`Email.Hacklytics`, set on every email about an edition whose name starts with "Hacklytics") is the only other look: the event's key art and theme name, and pink for the button. The header's name is text over a background image, so it still reads when a client blocks images, as Gmail does in Spam. The art is in `apps/web/public/email/` (`club-header.jpg`, `digital-bloom-header.jpg`); a new Hacklytics theme needs a new file name, because mail already sent keeps loading the old one. Paragraphs are escaped and wrapped, so a name or an organiser's text cannot become markup. A link is only ever added through `CTAURL`.
- The sender is `EMAIL_FROM`, default `noreply@datasciencegt.org`. It may carry a name (`Name <address>`), which is what an inbox shows.

Templates:

| Function (`mail` package) | Sent when |
| --- | --- |
| `Acceptance` | Participant accepted to a hackathon |
| `Announcement` | Organiser announcement |
| `RegistrationOpen` | Registration opens, to the interest list |
| `JudgeApproved`, `JudgeAdded` | Judge approved or added |
| `VolunteerApproved`, `VolunteerDeclined` | Volunteer application approved or declined |
| `JudgingTimesPosted` | Judging itinerary published |
| `ResultsPublished` | Results published |
| `JudgingClaim` | Claim link for a Devpost-imported team member |
| `InitiativeDecision` | Club project application or proposal decided |
| `SubteamApplication` | Subteam application received, accepted or rejected |

### Sign-in codes are separate

The email sign-in code is sent by the NextAuth Nodemailer provider in `packages/auth/src/config.ts`, not by `Mailer`. It builds its own transport from the same `EMAIL_SERVER_*` settings, so it shares the account but not the pool. The code is 6 digits from `randomInt`, expires in 10 minutes, and replaces any earlier code for that address. One code email goes out per address per minute: a repeat inside that minute sends nothing and the live code stays valid. An advisory lock per address stops parallel requests from each sending one.

Codes are capped per hour in `auth_code_throttle`, in the order a request meets them: the client's network (an IPv4 /24 or IPv6 /48, 40) and the address's domain (20, or 120 for any `.edu` and the big mail providers), both only for an address with no account yet, so made-up addresses at a school cannot lock out the people who sign in there and a venue's shared wifi cannot lock out the people who applied. An address that has an account is held to a network bucket of its own instead (`ip-known:`, 150), which keeps a venue working but stops one network taking the whole 300 an hour with accounts made on a catch-all domain, the address (5), a share of the deployment's hour for addresses with no account (200), then the deployment (300), which leaves at least 100 an hour for people who have signed in before, and last 400 a UTC day for the whole deployment (`*daily*`), because the mailbox sends about 500 a day and shares them with acceptances and reminders. Codes and links count alike. A refused cap rolls back the slots already taken. Only the first caps are about who is asking, so one client reaches its limit before it can spend what everyone else needs. The network comes from the route (`runCodeRequest`, using `resolveClientIp` and `TRUSTED_PROXY_HOPS`), not from a header the caller can set. When any cap refuses, the route answers 429 with the error `CodesBusy` and `/login` says email codes are busy and offers Google or Discord, instead of reporting a code sent.

Guessing is bounded per address, in the same table. A code survives 5 wrong guesses, and 20 wrong guesses across reissued codes lock the address out of `/api/auth/verify-email` and of new codes: first for 15 minutes, then twice as long each time it comes round again, to a day. Failures count afresh after each lock, so the guesses an address allows in a day stay few, and a code is still 6 digits. Anyone can ask for a code for any address and guess at it, so the lock must not outlast the guesser's effort by a day: it ends by itself, and a successful sign-in by any method (the right code, or the Google or Discord sign-in event) clears it and starts the backoff over (`clearFailures`). While an address is locked, asking for a code sends Auth.js's own sign-in link instead of a code (`sendVerificationRequest` gets its `url`): the token in it cannot be guessed, so it needs no guess limit, and it works once for an hour. That email counts against the same hourly caps as a code, the code route stays shut, and the route answers the page with `notice=CodesPaused`, so `/login` and `/verify` say a link was sent instead of waiting for a code. Opening the link signs in and clears the lock, so a stranger cannot keep an owner out of an address they can still read. A mail scanner that opens links before the owner does will spend the link; the owner asks again.

## When the mail account is out of quota

Gmail answers a spent daily quota with `550 5.4.5 Daily user sending quota exceeded`, and a login burst with `454 4.7.0 Too many login attempts`. Every send after that fails the same way until the account recovers, so none of them is a bad address.

`mail.Limited` (`apps/api/internal/mail/limit.go`) reads an SMTP failure (the reply code, its text and the step it failed at) and answers true or false. True is the account: the enhanced status `5.4.5` standing alone (not inside an address the server echoes), wording about the sending quota, limit or rate, "too many login attempts", any `421`, or a `450`, `451`, `452` or `454` at a step other than `RCPT TO`. A refusal at `RCPT TO` is about one recipient (a full mailbox is `452 4.2.2`), so only the wording about our own quota counts there. Everything else, including a wrong password and a refused connection, is false. The tests run it on errors the SMTP client builds from a scripted server (`apps/api/internal/mail/limit_test.go`). The sign-in code hook uses the TypeScript twin, `classifyMailError` in `packages/auth/src/mail-limit.ts` (exported as `@query/auth/mail-limit`).

What each caller does with a limited send:

- **Mass sends** (`HackathonAdminService.SendMassAcceptanceEmails`, `HackathonContentService.SendBatch`, `HackathonService.NotifyRegistrationOpen`, `JudgingHackerService.SendClaimEmails`) pass a `stop` function to `fanout.ForEach`, so no new send starts once one is limited. The response carries `limited: true` beside what did go out, rather than an error, so the page keeps its counts. People not reached are left as they were: acceptance and claim-link rows stay unstamped, and announcement and interest-list rows get their claim handed back. They are not marked failed, which would drop them for good. A retry mails exactly them. `SendMassAcceptanceEmails` also returns `notEmailed`.
- **`HackathonContentService.SendTestToMe`** returns `limited: true` and no `sent_to`.
- **Sign-in codes**: the hook calls `markEmailLimited()` and returns instead of throwing, because Auth.js reduces anything thrown there to `error=Configuration`. The route answers 429 with `error=EmailLimited`, distinct from `CodesBusy`.

A limited send also takes the email code off `/login`, so nobody waits for a code that cannot be sent: for an hour when the reply says the daily quota is spent (`mail.DailyQuota`, `isDailyQuota`), and for 5 minutes for any other limited reply. A shorter pause never cuts a longer one short. `/login` also hides it while the portal's own 400 codes for the UTC day (`*daily*`) are spent; the share for new addresses does not count, since made-up addresses can spend it. The page says "Email codes are paused right now" and to sign in another way or try again later. The flag is the `*mail-limited*` row of `auth_code_throttle` (its `locked_until`), shared by every instance. Go's senders set it through `mail.RecordLimits`, which wraps the mailer the server builds, and the sign-in code hook sets it with `AuthService.MarkEmailLimited`. The login page reads it with `AuthService.GetEmailLimit` (both internal only) and, while it is set, hides the email option and names the other ways in. If the read fails or takes more than 1.5 seconds, the email option is shown. `/verify` does not change, so a code already sent can still be entered.

The admin pages and the login and verify pages show `EmailLimitDialog` (`packages/ui`): "Hey!", "We've hit our email limit for now. Come back in an hour, please.", and a "Let's roll" button. `useEmailLimitDialog` keeps its state locally, so it needs no host. The admin sends show "Sending X of Y" while they run and end with a summary that says who was not mailed and how to finish.

The judging itinerary and results notices and the application reminders (`apps/api/internal/reminders`) do not stop early. They run after a commit with nobody watching, so there is no one to tell, and they log each failure.

## Fan-out

`apps/api/internal/fanout/fanout.go`.

- `fanout.ForEach(items, limit, work, stop)` runs a bounded number of workers at once. `work` must handle its own failures: a panic in it is re-raised in the caller once the other workers finish. `stop` (nil never stops) is asked before each item starts; running items finish.
- `fanout.EmailConcurrency(getenv)` returns `EMAIL_MAX_CONNECTIONS` (default 5, minimum 1), matching the pool. More would only queue inside nodemailer.

Sequential sends outran 300 seconds at a few hundred recipients; the pool width fixes that without opening more connections than the provider tolerates.

## Limits

| Limit | Value | Where |
| --- | --- | --- |
| Recipients per acceptance request | 200 (`MassEmailBatch`) | `max_items` of `participant_ids` in `HackathonAdminService.SendMassAcceptanceEmails` (`hackathon_admin.proto`), `MassEmailBatch` in `apps/api/internal/mail/limit.go`, and `MASS_EMAIL_BATCH` in `apps/web/lib/email-limits.ts`, used by the attendees table, which sends in chunks of this size |
| Recipients per announcement request | 500 | `MaxRecipientsPerCall` in `apps/api/internal/mail/limit.go`, the batch of `HackathonContentService.SendBatch`. `HackathonService.NotifyRegistrationOpen` claims the same number for the registration-open mail |
| Acceptance wave size | 1 to 500 | `size` of `HackathonAdminService.AcceptWave` (`hackathon_admin.proto`). The admin UI limits a wave to 200 (`MASS_EMAIL_BATCH`); the proto comment calling a wave one mailable batch is wrong for the same reason |
| Claim timeout | 15 minutes (`ClaimTimeout`) | A claimed but unsent recipient can be claimed again after this, so a killed request does not strand rows |
| Announcement test sends | 3 burst, then 1 per 10s per admin | `HackathonContentService.SendTestToMe` |
| Subject, heading, body | 200, 200, 5000 characters | `checkMessage` in `apps/api/internal/rpc/hackathoncontent/announce.go` |
| Button label | 60 characters. A button needs both a label and an http(s) link, or neither | `checkMessage` and `requireCompleteCta` in `announce.go` |
| SMTP pool | 5 connections, 100 messages each | `EMAIL_MAX_CONNECTIONS`, `EMAIL_MAX_MESSAGES` |

`MASS_EMAIL_BATCH` (`apps/web/lib/email-limits.ts`) mirrors the Go cap so the browser and the method agree. If the chunk were larger than the method accepts, every send would fail validation.

## Resumable sends

Two of the bulk sends are built so a closed tab, a deploy, or a Cloud Run timeout does not repeat or lose mail.

### Announcements

```mermaid
flowchart LR
  A["Admin composes announcement<br/>HackathonContentService.CreateAnnouncement"] --> B["Audience frozen into<br/>recipient rows"]
  B --> C["sendBatch claims up to 500<br/>unsent rows in one UPDATE"]
  C --> D["fanout.ForEach<br/>width = EMAIL_MAX_CONNECTIONS"]
  D --> E["Mailer pooled SMTP send"]
  E -- ok --> F["sentAt stamped"]
  E -- bad address --> G["failedAt stamped, skipped on retry"]
  E -- out of quota --> L["stop, release the claim,<br/>return limited: true"]
  F --> H{"remaining > 0?"}
  G --> H
  H -- yes --> C
  H -- no --> I["done"]
```

Composing and sending are two steps (`apps/api/internal/rpc/hackathoncontent/announce.go`). `CreateAnnouncement` freezes the message and the audience. `SendBatch` (admin) claims the next batch of unsent rows, sends them, and returns `{ sent, failed, limited, remaining, done }`. The client calls it until `done`. The claim is one atomic UPDATE, so two overlapping requests get different rows rather than the same ones. A failed address is stamped and not retried on every batch, which would stall the loop on a permanent bounce.

Audiences: `interested`, `registered`, `approved`, `checked_in`, `not_accepted`, `waitlisted`, `rejected`, `judges`, `judges_in_person_unanswered` (judges of the edition who are waiting or approved, and of those the ones who have not answered the in-person question), `not_applied` (every member, active or lapsed, and the interest list, without anyone who applied to the edition or is banned; the organizer can add addresses, with or without an account, and leave addresses out; email only) and `unfinished` (everyone with a saved application draft for the edition who did not apply, is not a judge for it and is not banned; addresses can be left out, not added; email only). Rejected and waitlisted participants are left out of `registered` (pending, approved, checked in), `approved` and `checked_in`, so "see you this weekend" never reaches someone turned down. `interested` is the interest list as is. An announcement can be in-app only, which writes recipient rows already marked delivered. Hackers see the latest three announcements on their event page.

### Acceptance and registration-open

`SendMassAcceptanceEmails` stamps `acceptance_email_sent_at` on each participant immediately after their message. A rerun skips stamped people unless `resend` is set, which is how a killed batch is resumed. `NotifyRegistrationOpen` (interest list, admin) claims and stamps per recipient the same way and refuses to send unless the edition is `open` or `in_progress`.

Judging notices (`apps/api/internal/judging/notify.go`, sent after `JudgingAdminService.SetLaunch` and `JudgingResultsService.Publish`) send one message per unique address (`UniqueAddresses`), using the account email for linked people and the Devpost email otherwise. They run after the publish commits, log failures, and never fail the publish. Claim emails stamp `sent_at` per message.

## Rules for any new send

1. Build the message as a `mail.Email` through a new template next to the others in `apps/api/internal/mail/templates.go`. Do not write HTML in a handler.
2. Send after the database write commits, never inside the transaction, and catch the error. Club decision emails (`apps/api/internal/rpc/subteam`, `apps/api/internal/rpc/initiative`) log a failure and keep the decision.
3. For more than a few recipients, use `fanout.ForEach(items, fanout.EmailConcurrency(os.Getenv), work, stop)` and a per-recipient marker written right after each send. On a failed send, check `mail.Limited(err)` first: set a flag, stop starting sends, leave the recipient unmarked, and return `limited` to the page.
4. Cap the request size and say where the cap is documented.

## Code and tests

| What | Where |
| --- | --- |
| Mailer and templates | `apps/api/internal/mail/mail.go`, `smtp.go`, `templates.go` |
| Shared HTML shell | `apps/api/internal/mail/shell.go` (TypeScript copy for sign-in codes: `packages/auth/src/email-shell.ts`) |
| Quota classifier | `apps/api/internal/mail/limit.go` (TypeScript twin: `packages/auth/src/mail-limit.ts`) |
| Popup | `packages/ui/src/EmailLimitDialog.tsx` |
| Sign-in code | `packages/auth/src/config.ts` |
| Fan-out | `apps/api/internal/fanout/fanout.go` |
| Batch size | `apps/api/internal/mail/limit.go`, `apps/web/lib/email-limits.ts` |
| Bulk sends | `apps/api/internal/rpc/hackathoncontent/announce.go`, `apps/api/internal/rpc/hackathonadmin/status.go`, `apps/api/internal/rpc/hackathon/interest.go`, `apps/api/internal/rpc/judginghacker/admin.go`, `apps/api/internal/judging/notify.go` |
| Tests | `apps/api/internal/fanout/fanout_test.go`, `apps/api/internal/mail/` (`limit_test.go`, `smtp_test.go`, `shell_test.go`), `apps/api/internal/rpc/hackathoncontent/announce_test.go`, `apps/api/internal/rpc/hackathon/interest_test.go`, `apps/api/internal/rpc/hackathonadmin/` (`mass_test.go`, `wave_test.go`, `edge_test.go`), `packages/auth/src/__tests__/mail-limit.test.ts`, `packages/auth/src/__tests__/email-shell.test.ts` |
