# Email

The site emails sign-in codes, hackathon acceptances and announcements, club decisions and judging notices. SMTP settings (`EMAIL_SERVER_*`, `EMAIL_FROM`) are in [`@query/auth`](../packages/auth.md) and [Environment](../operations/environment.md).

## Why sends are limited

- Production sends through a consumer Gmail account: about 500 recipients a day, shared with sign-in codes.
- Cloud Run kills a request at 300 seconds.

So every bulk send is bounded, runs several at once, and records each recipient, so a killed request can resume without mailing anyone twice. Moving to a bulk provider means pointing `EMAIL_SERVER_*` and `EMAIL_FROM` at it and raising the limits below.

## How a message is sent

`apps/api/internal/mail/`.

- `Mailer` keeps one pool of SMTP connections per process. `EMAIL_MAX_CONNECTIONS` (default 5) caps sends in flight. `EMAIL_MAX_MESSAGES` (default 100) is how many messages a connection carries before it closes.
- A template builds a `mail.Email`, and `Mailer.Send` renders the shared HTML shell (`shell.go`) plus a plain-text copy.
- Paragraphs are escaped, so a name or an organizer's text cannot become markup. Add links only through `CTAURL`.
- Emails about an edition whose name starts with "Hacklytics" use the Hacklytics look. Art is in `apps/web/public/email/`. A new theme needs a new file name, because mail already sent keeps loading the old file.
- The sender is `EMAIL_FROM`, default `noreply@datasciencegt.org`. `Name <address>` sets the name shown.

| Template (`templates.go`) | Sent when |
| --- | --- |
| `Acceptance` | Participant accepted to a hackathon |
| `Announcement` | Organizer announcement |
| `RegistrationOpen` | Registration opens, to the interest list |
| `ApplicationReminder` | Someone started a hackathon application and stopped |
| `JudgeApproved`, `JudgeAdded` | Judge approved or added |
| `VolunteerApproved`, `VolunteerDeclined` | Volunteer application approved or declined |
| `JudgingTimesPosted` | Judging times published |
| `ResultsPublished` | Results published |
| `JudgingClaim` | Claim link for a Devpost-imported team member |
| `InitiativeDecision` | Club project application or proposal decided |
| `SubteamApplication` | Subteam application received, accepted or rejected |

### Sign-in codes are separate

The Auth.js Nodemailer provider in `packages/auth/src/config.ts` sends the code over its own connection, with the same `EMAIL_SERVER_*` account. The Go `AuthService` (`apps/api/internal/rpc/authjs/`) stores codes and enforces the limits.

- A code is 6 digits, expires in 10 minutes and replaces any earlier code for the address.
- One code email per address per minute. A repeat inside the minute sends nothing and the live code stays valid.

Caps on code requests, in `auth_code_throttle`:

| Cap | Per hour unless noted | Applies to |
| --- | --- | --- |
| Network (IPv4 /24, IPv6 /48) | 40 | addresses with no account |
| Network | 100 a UTC day | addresses with no account |
| Network | 150 | addresses with an account |
| Email domain | 20, or 120 for `.edu` and large providers | addresses with no account |
| Address, from one network | 5 | everyone |
| Address, from all networks | 20 | everyone |
| Address, from one network | 15 a UTC day | everyone |
| Address, from all networks | 60 a UTC day | everyone |
| New addresses, deployment-wide | 200, and 200 a UTC day | addresses with no account |
| Deployment | 300 | everyone |
| Deployment | 400 a UTC day | everyone |
| One client IP (rate limiter, not `auth_code_throttle`) | 300 | every request |

The daily 400 is there because the same mailbox sends the other mail. A refused request spends none of the caps. The client IP comes from the route (`TRUSTED_PROXY_HOPS`), not from a header the caller can set. A refusal answers 429 `CodesBusy`, and `/login` offers Google or Discord.

Guessing:

- A code allows 5 wrong guesses.
- 20 wrong guesses across codes lock the address: 15 minutes first, doubling each time, up to a day.
- While locked, asking for a code sends a one-time sign-in link (valid one hour) instead, so a stranger cannot keep an owner out. `/login` and `/verify` say a link was sent (`CodesPaused`).
- A successful sign-in by any method clears the lock. A mail scanner that opens the link first spends it, and the owner asks again.

## When the mail account is out of quota

Gmail answers a spent daily quota with `550 5.4.5 Daily user sending quota exceeded` and a login burst with `454 4.7.0 Too many login attempts`. Every later send fails the same way, so none of these means a bad address.

`mail.Limited` (`apps/api/internal/mail/limit.go`) decides which failures are the account's. It counts: quota wording or `5.4.5`, `421`, and `450`, `451`, `452` or `454` at any step but `RCPT TO` (a refusal there is about one recipient). A wrong password or refused connection is not limited: that is `mail.AccountWide` (see below). Sign-in mail uses the TypeScript copy in `packages/auth/src/mail-limit.ts`.

On a limited send:

- **Mass sends** (`SendMassAcceptanceEmails`, `SendBatch`, `NotifyRegistrationOpen`, `SendClaimEmails`) start no new sends and return `limited: true` with what did go out. People not reached are not marked failed, so a retry mails exactly them.
- **`SendTestToMe`** returns `limited: true` and no `sent_to`.
- **Sign-in codes** answer 429 `EmailLimited`.
- **Judging notices and application reminders** run in the background and do not stop early. Judging notices log failures; reminders are retried on a later run.

`mail.AccountWide` is a failure before the address is named: connecting, logging in, the sender. `SendMassAcceptanceEmails`, `SendBatch` and `NotifyRegistrationOpen` stop on it the same way and return `unreachable: true`. Nobody is marked failed, so running the send again picks them up.

A limited send also hides the email code option on `/login`: one hour for a spent daily quota, 5 minutes otherwise. It is hidden too while the 400 daily codes are used up. `/verify` still accepts a code already sent. The flag is the `*mail-limited*` row of `auth_code_throttle`, read through `AuthService.GetEmailLimit`; if that read fails or takes over 1.5 seconds, the option is shown.

The login, verify and admin send pages show `EmailLimitDialog` (`packages/ui`). Admin sends show progress and end with what was not mailed and how to finish.

## Fan-out

`fanout.ForEach(items, limit, work, stop)` (`apps/api/internal/fanout/fanout.go`) runs a bounded number of workers. `work` must handle its own errors. A panic in it is re-raised after the other workers finish. `stop` is checked before each item starts; `nil` never stops.

`fanout.EmailConcurrency` is `EMAIL_MAX_CONNECTIONS` (default 5, minimum 1), matching the pool.

## Limits

| Limit | Value | Where |
| --- | --- | --- |
| Recipients per acceptance request | 200 | `MassEmailBatch` (`mail/limit.go`), `max_items` in `hackathon_admin.proto`, `MASS_EMAIL_BATCH` (`apps/web/lib/email-limits.ts`). Keep them equal, or sends fail validation |
| Recipients per announcement or registration-open request | 500 | `MaxRecipientsPerCall` (`mail/limit.go`) |
| Acceptance wave | 1 to 500 on the server, 200 in the admin page | `HackathonAdminService.AcceptWave` |
| Claim timeout | 15 minutes | `ClaimTimeout`. A claimed, unsent recipient can then be claimed again |
| Announcement test sends | 3 at once, then 1 per 10s per admin | `SendTestToMe` |
| Subject, heading, body | 200, 200, 5000 characters | `checkMessage` in `rpc/hackathoncontent/announce.go` |
| Button | Label up to 60, plus an http(s) link, or neither | same file |

## Resumable sends

A closed tab, a deploy or a timeout does not repeat or lose these.

### Announcements

```mermaid
flowchart LR
  A["Admin composes announcement<br/>HackathonContentService.CreateAnnouncement"] --> B["Audience frozen into<br/>recipient rows"]
  B --> C["sendBatch claims up to 500<br/>unsent rows in one UPDATE"]
  C --> D["fanout.ForEach<br/>width = EMAIL_MAX_CONNECTIONS"]
  D --> E["Mailer pooled SMTP send"]
  E -- ok --> F["sentAt stamped"]
  E -- bad address --> G["failedAt stamped, skipped on retry"]
  E -- out of quota or server not reached --> L["stop, release the claim,<br/>return limited or unreachable"]
  F --> H{"remaining > 0?"}
  G --> H
  H -- yes --> C
  H -- no --> I["done"]
```

`CreateAnnouncement` freezes the message and audience. The page then calls `SendBatch` until `done`. Each call claims rows in one UPDATE, so overlapping calls never get the same rows.

| Audience | Who |
| --- | --- |
| `interested` | The interest list |
| `registered` | Pending, approved and checked in |
| `approved`, `checked_in` | That status |
| `not_accepted` | Waitlisted and rejected |
| `waitlisted`, `rejected` | That status |
| `judges` | Judges waiting or approved |
| `judges_in_person_unanswered` | Those judges who have not answered the in-person question |
| `not_applied` | Members (active or lapsed) and the interest list who did not apply and are not banned. Addresses can be added or left out. Email only |
| `unfinished` | People with a saved draft who did not apply, are not judges and are not banned. Addresses can be left out. Email only |

Rejected and waitlisted people are never in `registered`, `approved` or `checked_in`. An announcement can be in-app only, which sends no email. Hackers see the latest three on the event page.

### Acceptance and registration-open

- `SendMassAcceptanceEmails` stamps `acceptance_email_sent_at` just before each message, in an `UPDATE` that succeeds only while the stamp is unchanged, so two sends at once mail each person once. A mail that did not go has the stamp put back. A rerun skips stamped people unless `resend` is set. The send goes on if the caller hangs up, until 4 minutes after the call started.
- Someone who shows as emailed but got nothing (the server stopped between the stamp and the mail) is mailed again only by calling `SendMassAcceptanceEmails` with `resend` set. The admin pages have no button for it.
- Do not send mass email during a deploy.
- `NotifyRegistrationOpen` claims its batch first and stamps each person after their message. It refuses unless the edition is `open` or `in_progress`.

Judging notices (`apps/api/internal/judging/notify.go`) go out after `SetLaunch` and `Publish` commit, one per unique address. A failure never fails the publish. Claim emails stamp `sent_at` per message.

## Rules for a new send

1. Add a template in `apps/api/internal/mail/templates.go`. Do not write HTML in a handler.
2. Send after the database write commits, never inside the transaction, and catch the error. The club decision emails log a failure and keep the decision.
3. For more than a few recipients, use `fanout.ForEach(items, fanout.EmailConcurrency(os.Getenv), work, stop)` and mark each recipient right after their send. On a failure, check `mail.Limited(err)` first: stop starting sends, leave the recipient unmarked and return `limited`.
4. Cap the request size.

## Code and tests

| What | Where |
| --- | --- |
| Mailer, templates, shell, quota check | `apps/api/internal/mail/` |
| Sign-in code | `packages/auth/src/config.ts`, `apps/api/internal/rpc/authjs/`, shell copy in `packages/auth/src/email-shell.ts` |
| Popup | `packages/ui/src/EmailLimitDialog.tsx` |
| Fan-out | `apps/api/internal/fanout/` |
| Bulk sends | `apps/api/internal/rpc/hackathoncontent/announce.go`, `rpc/hackathonadmin/status.go`, `rpc/hackathon/interest.go`, `rpc/judginghacker/admin.go`, `judging/notify.go` |
| Tests | Next to the code, plus `packages/auth/src/__tests__/` |
