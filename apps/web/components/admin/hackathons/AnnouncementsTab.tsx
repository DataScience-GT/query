"use client";

import React, { useState } from "react";
import { SendProgress } from "@/components/admin/SendProgress";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { Alert } from "@query/ui/Alert";
import {
  body as bodyText,
  btnPrimary,
  btnSecondary,
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  label,
  meta,
  sectionRule,
  sectionTitle,
  table,
  tableRow,
  tableWrap,
  td,
  textLink,
  th,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { useEmailLimitDialog } from "@query/ui/EmailLimitDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { FormInput } from "@query/ui/FormInput";

const AUDIENCES = [
  {
    id: "interested" as const,
    label: "Interest list",
    hint: "Signed up to hear when this edition opens",
  },
  {
    id: "registered" as const,
    label: "All registered",
    hint: "Under review, accepted and checked in",
  },
  {
    id: "approved" as const,
    label: "Accepted only",
    hint: "Accepted but not yet arrived",
  },
  {
    id: "checked_in" as const,
    label: "On site",
    hint: "Checked in at the door",
  },
  {
    id: "waitlisted" as const,
    label: "Waitlisted",
    hint: "Still waiting on a seat — left out of the registered audiences",
  },
  {
    id: "rejected" as const,
    label: "Rejected",
    hint: "Turned down — left out of the registered audiences",
  },
  {
    id: "not_accepted" as const,
    label: "Rejected and waitlisted",
    hint: "Both groups in one send, so the message has to fit both",
  },
  {
    id: "judges" as const,
    label: "All judges",
    hint: "Judges waiting for approval or approved. Not shown on event pages",
  },
  {
    id: "judges_in_person_unanswered" as const,
    label: "Judges who haven't answered in person",
    hint: "Judges who never said whether they can attend in person. Not shown on event pages",
  },
  {
    id: "not_applied" as const,
    label: "Not applied yet",
    hint: "Members and the interest list, without anyone who applied",
  },
  {
    id: "unfinished" as const,
    label: "Started, not finished",
    hint: "Saved an application and never submitted it",
  },
];

type Audience = (typeof AUDIENCES)[number]["id"];

/**
 * Starting points for the messages that are hard to write, and easy to get
 * wrong by sending the wrong tone from a blank box. Entirely editable — they
 * are prefilled only when the audience is selected and nothing has been typed
 * yet. Waitlisted and rejected differ on purpose: telling someone still in line
 * for a seat that there is no place for them is the mistake. The combined
 * audience has none, because no one message is right for both. A cta is the
 * label of a button to the edition's application page.
 */
const TEMPLATES: Partial<
  Record<
    Audience,
    { subject: string; heading: string; body: string; cta?: string }
  >
> = {
  waitlisted: {
    subject: "You are on the waitlist",
    heading: "You are on our waitlist",
    body: [
      "Thank you for applying. We have more applications than places, so you are on our waitlist for now rather than accepted.",
      "Places open up as people confirm or drop out. If one opens for you we will email you straight away, so please keep an eye on this address.",
      "You do not need to do anything. If you can no longer attend, let us know so we can offer your place to someone else.",
    ].join("\n\n"),
  },
  rejected: {
    subject: "An update on your application",
    heading: "An update on your application",
    body: [
      "Thank you for applying. We had far more applications than places this year, and we were not able to offer you one.",
      "This is not a judgement of you or your work — the numbers simply did not allow it, and turning people down is the part of running this we like least.",
      "We would genuinely welcome an application from you next time, and our other events are open to everyone in the meantime.",
    ].join("\n\n"),
  },
  unfinished: {
    subject: "Finish your application",
    heading: "Finish your application",
    body: [
      "You started an application but have not submitted it yet. Your answers are saved, so you can pick up where you left off.",
      "Applications are still open. If you have changed your mind, you can ignore this email.",
    ].join("\n\n"),
    cta: "Finish your application",
  },
};

// The server's address check, plus a dot in the domain to catch a cut-off one.
const EMAIL =
  /^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+$/;

/** The addresses in a box, one per line or separated by commas. */
const addresses = (text: string) => {
  const all = text
    .split(/[\n,]/)
    .map((part) => part.trim())
    .filter(Boolean);
  return { all, bad: all.filter((a) => a.length > 320 || !EMAIL.test(a)) };
};

// The audience an organizer most likely wants at each stage of an edition.
const defaultAudience = (status: string): Audience =>
  status === "draft" || status === "announced"
    ? "interested"
    : status === "in_progress"
      ? "checked_in"
      : "registered";

/**
 * What the message will look like in an inbox, before anything is sent. The
 * email's own shell (apps/api/internal/mail/shell.go) is in Go, so this
 * mirrors it: same header and palette, the body split on blank lines into paragraphs,
 * single line breaks kept, and the button only when it has a label and a link.
 * React escapes the text the way the email does, so markup typed into the box
 * shows as typed.
 */
const CLUB_LOOK = {
  art: "/email/club-header.jpg",
  title: "DATA SCIENCE",
  subtitle: "@ GT",
  subtitleStyle: {},
  dark: "#050505",
  accent: "#00a8a8",
  onAccent: "#031313",
};
const HACKLYTICS_LOOK = {
  art: "/email/digital-bloom-header.jpg",
  title: "HACKLYTICS",
  subtitle: "DIGITAL BLOOM",
  subtitleStyle: { fontSize: 16, fontWeight: 700, color: "#ffbfcf" },
  dark: "#0e0f13",
  accent: "#ffbfcf",
  onAccent: "#1a0a10",
};

function EmailPreview({
  hackathonName,
  subject,
  heading,
  body,
  ctaLabel,
  ctaUrl,
}: {
  hackathonName: string;
  subject: string;
  heading: string;
  body: string;
  ctaLabel: string;
  ctaUrl: string;
}) {
  // isHacklytics in apps/api/internal/mail/templates.go.
  const look = /^hacklytics/i.test(hackathonName) ? HACKLYTICS_LOOK : CLUB_LOOK;
  return (
    <div>
      <p className={label}>Preview</p>
      <p className={`mt-1 ${meta}`}>Subject: {subject.trim() || "—"}</p>
      <div
        className="mt-2 max-w-[560px] p-6"
        style={{ background: "#ffffff", borderRadius: 8 }}
      >
        <div
          style={{
            padding: "40px 32px",
            backgroundColor: look.dark,
            backgroundImage: `url(${look.art})`,
            backgroundPosition: "right center",
            backgroundSize: "cover",
            borderBottom: `3px solid ${look.accent}`,
            borderRadius: "12px 12px 0 0",
            color: "#ffffff",
            fontSize: 26,
            fontWeight: 800,
            lineHeight: "30px",
          }}
        >
          {look.title}
          <br />
          <span style={look.subtitleStyle}>{look.subtitle}</span>
        </div>
        <div
          style={{
            padding: 32,
            background: "#ffffff",
            border: "1px solid #dfe5e4",
            borderTop: 0,
            borderRadius: "0 0 12px 12px",
          }}
        >
          <p
            style={{
              color: "#111827",
              fontSize: 26,
              fontWeight: 700,
              lineHeight: "32px",
              margin: "0 0 12px",
            }}
          >
            {heading.trim()}
          </p>
          <div style={{ color: "#374151", fontSize: 16, lineHeight: "26px" }}>
            {body
              .trim()
              .split(/\n{2,}/)
              .map((paragraph, index) => (
                <p
                  key={index}
                  style={{ margin: "0 0 16px 0", whiteSpace: "pre-line" }}
                >
                  {paragraph}
                </p>
              ))}
          </div>
          {ctaLabel.trim() && ctaUrl.trim() && (
            <span
              style={{
                display: "inline-block",
                marginTop: 8,
                padding: "12px 24px",
                background: look.accent,
                color: look.onAccent,
                fontWeight: 600,
                fontSize: 15,
                borderRadius: 6,
              }}
            >
              {ctaLabel.trim()}
            </span>
          )}
        </div>
      </div>
    </div>
  );
}

export function AnnouncementsTab({
  hackathonId,
  hackathonName,
  status,
}: {
  hackathonId: string;
  hackathonName: string;
  status: string;
}) {
  const [audience, setAudience] = useState<Audience>(() =>
    defaultAudience(status),
  );
  const [subject, setSubject] = useState("");
  const [heading, setHeading] = useState("");
  const [body, setBody] = useState("");
  const [ctaLabel, setCtaLabel] = useState("");
  const [ctaUrl, setCtaUrl] = useState("");
  const [inAppOnly, setInAppOnly] = useState(false);
  const [extraText, setExtraText] = useState("");
  const [leaveOutText, setLeaveOutText] = useState("");
  // The boxes as they were last left: what the recipient list is for.
  const [applied, setApplied] = useState({ extra: "", leaveOut: "" });

  const [sending, setSending] = useState(false);
  const [testNote, setTestNote] = useState<string | null>(null);
  const [progress, setProgress] = useState<string | null>(null);
  /** How far a running send has got; null when none is running. */
  const [run, setRun] = useState<{ done: number; total: number } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const emailLimit = useEmailLimitDialog();
  const [showInterest, setShowInterest] = useState(true);

  // The four questions the public form collects were shown to no organizer at
  // all — the data was gathered and then only ever read as a recipient count.
  const { data: interestRows } = useQuery(
    HackathonService.method.listInterest,
    { hackathonId },
    { enabled: showInterest },
  );

  const { data: counts } = useQuery(
    HackathonContentService.method.audienceCounts,
    {
      hackathonId,
    },
  );

  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const { data: announcements } = useQuery(
    HackathonContentService.method.listAnnouncements,
    {
      hackathonId,
    },
  );

  const createAnnouncement = useMutation(
    HackathonContentService.method.createAnnouncement,
  );
  const sendBatch = useMutation(HackathonContentService.method.sendBatch);
  const sendTest = useMutation(HackathonContentService.method.sendTestToMe);

  const byName = audience === "not_applied" || audience === "unfinished";
  const canAdd = audience === "not_applied";
  const extra = addresses(canAdd ? applied.extra : "");
  const leaveOut = addresses(applied.leaveOut);
  const badAddresses = [...extra.bad, ...leaveOut.bad];
  const tooMany = extra.all.length > 2000 || leaveOut.all.length > 2000;
  const addressError =
    badAddresses.length > 0
      ? `Not an email address: ${badAddresses.join(", ")}`
      : tooMany
        ? "Each box takes at most 2000 addresses."
        : null;
  const notApplied = useQuery(
    HackathonContentService.method.listNotApplied,
    {
      hackathonId,
      audience: byName ? audience : "",
      extraEmails: extra.all,
      leaveOutEmails: leaveOut.all,
    },
    {
      enabled: byName && !addressError,
      // Who has applied changes by the minute, and this is who gets mailed.
      staleTime: 0,
    },
  );
  const listReady =
    applied.extra === extraText &&
    applied.leaveOut === leaveOutText &&
    !addressError &&
    !notApplied.isFetching &&
    !notApplied.isError;
  const people = listReady ? notApplied.data?.items : undefined;
  const listError =
    addressError ??
    (notApplied.isError
      ? errorText(notApplied.error) || "Could not load the list"
      : null);

  const recipientCount = byName
    ? (people?.length ?? 0)
    : (counts?.counts[audience] ?? 0);
  const recipients = `${recipientCount} ${recipientCount === 1 ? "recipient" : "recipients"}`;
  const reminded = people?.filter((p) => p.remindedAt).length ?? 0;

  const unfinished = announcements?.items.filter((a) => a.pending > 0) ?? [];
  const composed =
    subject.trim().length > 0 &&
    heading.trim().length > 0 &&
    body.trim().length > 0;
  const canSend = composed && recipientCount > 0 && !sending;

  // What createAnnouncement and sendTestToMe both receive.
  const message = () => ({
    subject: subject.trim(),
    heading: heading.trim(),
    body: body.trim(),
    ctaLabel: ctaLabel.trim() || undefined,
    ctaUrl: ctaUrl.trim() || undefined,
  });

  /**
   * Walks an announcement's remaining recipients until the server reports none.
   *
   * Sequential rather than concurrent: this is one provider account being asked
   * for thousands of sends, and firing batches in parallel is how an
   * announcement gets throttled into a partial delivery nobody notices.
   *
   * Every recipient is marked server-side as their message goes out, so closing
   * the tab half-way through loses nothing — reopening offers to resume, and
   * nobody is mailed twice.
   */
  const drain = async (announcementId: string, total: number) => {
    setSending(true);
    setError(null);
    setProgress(null);
    setRun({ done: 0, total });
    let sent = 0;
    let failed = 0;
    let limited = false;

    // Bounded rather than `while (true)`: a server that stopped decreasing
    // `remaining` would otherwise loop forever, mailing the same batch.
    for (let guard = 0; guard < 100; guard++) {
      try {
        const result = await sendBatch.mutateAsync({ announcementId });

        sent += result.sent;
        failed += result.failed.length;
        // Counted off what is left, not off this run's sends, so resuming a
        // half-finished announcement starts the bar where it stopped.
        setRun({ done: Math.max(0, total - result.remaining), total });

        // The mail account is out of quota: every batch after this one would
        // fail the same way. The server left the rest unsent, so resuming
        // later mails exactly them.
        if (result.limited) {
          limited = true;
          break;
        }
        if (result.done) break;
        // Nothing moved and nothing is left to try: stop rather than spin.
        if (result.sent === 0 && result.failed.length === 0) break;
      } catch (e) {
        setError(errorText(e) || "Announcement failed");
        break;
      }
    }

    setRun(null);
    if (limited) emailLimit.show();
    setProgress(
      limited
        ? `Paused at the email limit. ${sent} delivered${failed > 0 ? `, ${failed} rejected` : ""}. In an hour, press Resume sending under Unfinished sends: only the people not yet emailed are sent.`
        : `Done. ${sent} delivered${failed > 0 ? `, ${failed} failed` : ""}.`,
    );
    setSending(false);
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: HackathonContentService.method.listAnnouncements,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });
  };

  /**
   * Picks the audience and, when the form is untouched, its template. Untouched
   * means blank or still an unedited template from the previous card, so moving
   * from Waitlisted to Rejected swaps the wording instead of leaving the wrong
   * message behind. An organizer part-way through writing something must never
   * have it overwritten.
   */
  const selectAudience = (next: Audience) => {
    setAudience(next);
    // People without an account have no event page to read it on.
    if (next === "not_applied" || next === "unfinished") setInAppOnly(false);
    const untouched =
      (!subject.trim() && !heading.trim() && !body.trim()) ||
      Object.values(TEMPLATES).some(
        (t) =>
          t.subject === subject && t.heading === heading && t.body === body,
      );
    if (!untouched) return;
    const template = TEMPLATES[next];
    // The button follows the template too, unless the organizer typed their own.
    const applyUrl = `https://datasciencegt.org/hackathons/${hackathonId}`;
    const ownButton =
      (ctaLabel || ctaUrl) &&
      !(
        ctaUrl === applyUrl &&
        Object.values(TEMPLATES).some((t) => t.cta === ctaLabel)
      );
    if (!ownButton) {
      setCtaLabel(template?.cta ?? "");
      setCtaUrl(template?.cta ? applyUrl : "");
    }
    setSubject(template?.subject ?? "");
    setHeading(template?.heading ?? "");
    setBody(template?.body ?? "");
  };

  /**
   * One email to the signed-in organizer, so the real thing can be read in an
   * inbox first. Writes no announcement and touches no recipient.
   */
  const handleTest = async () => {
    setError(null);
    setTestNote(null);

    try {
      const result = await sendTest.mutateAsync({ ...message(), hackathonId });
      if (result.limited) emailLimit.show();
      else setTestNote(`Test sent to ${result.sentTo}.`);
    } catch (e) {
      setError(errorText(e) || "Test email failed");
    }
  };

  const handleSend = async () => {
    // People apply and join while a message is being written, and the server
    // mails whoever fits now, so what was read must still be the list.
    if (byName) {
      const emails = (list = people) => list?.map((p) => p.email).join();
      const fresh = await notApplied.refetch();
      if (fresh.isError || emails(fresh.data?.items) !== emails()) {
        setError("The list has just changed. Check it, then send again.");
        return;
      }
    }

    const audienceLabel = AUDIENCES.find((a) => a.id === audience)?.label;
    if (
      !(await confirmDialog(
        inAppOnly
          ? `Publish "${subject}" on the event page of ${recipients} (${audienceLabel})?\n\nNo email is sent. This cannot be unpublished.`
          : `Send "${subject}" to ${recipients} (${audienceLabel})?\n\nThis cannot be unsent.`,
      ))
    )
      return;

    setSending(true);
    setError(null);
    setTestNote(null);

    try {
      const created = await createAnnouncement.mutateAsync({
        hackathonId,
        audience,
        inAppOnly,
        ...(byName && {
          extraEmails: extra.all,
          leaveOutEmails: leaveOut.all,
        }),
        ...message(),
      });

      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonContentService.method.listAnnouncements,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });

      // Nothing to send: the rows are written already delivered.
      if (created.inAppOnly) {
        setProgress(
          `Published on the event page of ${created.totalRecipients}. No email sent.`,
        );
        setSending(false);
        return;
      }

      await drain(created.announcementId, created.totalRecipients);
    } catch (e) {
      setError(errorText(e) || "Announcement failed");
      setSending(false);
    }
  };

  return (
    <div className="space-y-12">
      {emailLimit.dialog}
      {/* A send that stopped part-way — a closed tab, a lost connection, a
          timeout. The remaining recipients are recorded server-side, so this
          continues rather than starting a second announcement. */}
      {unfinished.length > 0 && (
        <section className="border-l-2 border-[var(--warning)] pl-4">
          <h2 className="mb-3 text-[15px] font-semibold text-[var(--warning)]">
            Unfinished sends
          </h2>
          <div className="divide-y divide-[var(--border-subtle)]">
            {unfinished.map((announcement) => (
              <div
                key={announcement.id}
                className="flex flex-col justify-between gap-3 py-3 sm:flex-row sm:items-center"
              >
                <div>
                  <p className="text-[15px] text-[var(--text-primary)]">
                    {announcement.subject}
                  </p>
                  <p className={`mt-1 tabular-nums ${meta}`}>
                    {announcement.sent} sent · {announcement.pending} remaining
                    {announcement.failed > 0
                      ? ` · ${announcement.failed} rejected`
                      : ""}
                  </p>
                </div>
                <button
                  type="button"
                  disabled={readOnly || sending}
                  title={readOnly ? READ_ONLY_TITLE : undefined}
                  onClick={() => drain(announcement.id, announcement.total)}
                  className={btnSecondary}
                >
                  Resume sending
                </button>
              </div>
            ))}
          </div>
        </section>
      )}

      <section>
        <h2 className={sectionTitle}>Send an announcement</h2>
        <p className={`mt-1 ${meta}`}>
          Plain text only. Sent exactly as typed, no HTML.
        </p>

        <fieldset className="mt-6">
          <legend className={`${label} mb-3`}>Audience</legend>
          <div className="grid grid-cols-1 gap-x-5 sm:grid-cols-2 lg:grid-cols-4">
            {AUDIENCES.map((option) => (
              <button
                key={option.id}
                type="button"
                onClick={() => selectAudience(option.id)}
                aria-pressed={audience === option.id}
                className={`focus-visible:outline-accent flex h-full flex-col border-t-2 py-3 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 ${
                  audience === option.id
                    ? "border-accent"
                    : "border-[var(--border-subtle)] hover:border-[var(--border-hover)]"
                }`}
              >
                <p
                  className={`text-[15px] ${audience === option.id ? "font-semibold text-[var(--text-primary)]" : "text-[var(--text-muted)]"}`}
                >
                  {option.label}
                </p>
                <p className={`mt-0.5 ${meta}`}>{option.hint}</p>
                <p className="mt-auto pt-3 font-[family-name:var(--font-display)] text-[22px] leading-none font-semibold text-[var(--text-primary)] tabular-nums">
                  {counts?.counts[option.id] ?? "—"}
                </p>
              </button>
            ))}
          </div>
        </fieldset>

        {byName && (
          <div className="mt-8 max-w-2xl space-y-4">
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              {[
                {
                  id: "ann-extra",
                  title: "Also send to",
                  value: extraText,
                  set: setExtraText,
                  hidden: !canAdd,
                },
                {
                  id: "ann-leave-out",
                  title: "Leave out",
                  value: leaveOutText,
                  set: setLeaveOutText,
                },
              ].map((box) => (
                <div key={box.id} hidden={box.hidden}>
                  <label htmlFor={box.id} className={fieldLabel}>
                    {box.title}
                  </label>
                  <textarea
                    id={box.id}
                    value={box.value}
                    onChange={(e) => box.set(e.target.value)}
                    onBlur={() =>
                      setApplied({ extra: extraText, leaveOut: leaveOutText })
                    }
                    rows={4}
                    className={`${input} resize-y`}
                  />
                  <p className={fieldHint}>
                    One email per line, or separated by commas.
                  </p>
                </div>
              ))}
            </div>

            {listError ? (
              <Alert rule>{listError}</Alert>
            ) : !people ? (
              <p className={meta}>Loading the list…</p>
            ) : (
              <>
                <p className={`tabular-nums ${meta}`}>
                  {recipients}
                  {audience === "unfinished" &&
                    `. ${reminded} already got the automatic reminder, which said we won't send another.`}
                </p>
                <div className={`${tableWrap} max-h-96 overflow-y-auto`}>
                  <table className={table}>
                    <thead>
                      <tr className="border-b border-[var(--border-subtle)]">
                        <th className={th}>Name</th>
                        <th className={th}>Email</th>
                        {audience === "unfinished" && (
                          <>
                            <th className={th}>Last saved</th>
                            <th className={th}>Reminder sent</th>
                          </>
                        )}
                      </tr>
                    </thead>
                    <tbody className="text-[var(--text-muted)]">
                      {people.map((person) => (
                        <tr key={person.email} className={tableRow}>
                          <td className={`${td} text-[var(--text-primary)]`}>
                            {person.name ?? "—"}
                          </td>
                          <td className={td}>{person.email}</td>
                          {audience === "unfinished" && (
                            <>
                              <td className={td}>
                                {person.savedAt &&
                                  toDate(person.savedAt).toLocaleString()}
                              </td>
                              <td className={td}>
                                {person.remindedAt
                                  ? toDate(person.remindedAt).toLocaleString()
                                  : "No"}
                              </td>
                            </>
                          )}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </>
            )}
          </div>
        )}

        <div className="mt-8 max-w-2xl space-y-5">
          <FormInput
            label="Subject line"
            id="ann-subject"
            type="text"
            value={subject}
            onChange={(e) => setSubject(e.target.value)}
            maxLength={200}
            placeholder="Registration for Hacklytics is now open"
          />

          <FormInput
            label="Heading inside the email"
            id="ann-heading"
            type="text"
            value={heading}
            onChange={(e) => setHeading(e.target.value)}
            maxLength={200}
            placeholder="Registration is open"
          />

          <div>
            <label htmlFor="ann-body" className={fieldLabel}>
              Message
            </label>
            <textarea
              id="ann-body"
              value={body}
              onChange={(e) => setBody(e.target.value)}
              maxLength={5000}
              rows={8}
              placeholder={"Hey,\n\nApplications are open until…"}
              className={`${input} resize-y`}
            />
            <p className={`${fieldHint} tabular-nums`}>
              {body.length}/5000. Blank lines become paragraphs.
            </p>
          </div>

          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <FormInput
              label="Button label (optional)"
              id="ann-cta-label"
              type="text"
              value={ctaLabel}
              onChange={(e) => setCtaLabel(e.target.value)}
              maxLength={60}
              placeholder="Apply now"
            />
            <FormInput
              label="Button link"
              id="ann-cta-url"
              type="url"
              value={ctaUrl}
              onChange={(e) => setCtaUrl(e.target.value)}
              maxLength={500}
              placeholder="https://datasciencegt.org/hackathons"
            />
          </div>

          {composed && (
            <EmailPreview
              hackathonName={hackathonName}
              subject={subject}
              heading={heading}
              body={body}
              ctaLabel={ctaLabel}
              ctaUrl={ctaUrl}
            />
          )}

          <label className="flex cursor-pointer items-start gap-3">
            <input
              type="checkbox"
              checked={inAppOnly}
              onChange={(e) => setInAppOnly(e.target.checked)}
              // Mid-send it would only relabel a send already under way.
              disabled={sending || byName}
              className="mt-1 h-4 w-4 shrink-0 cursor-pointer accent-[var(--accent)] disabled:cursor-not-allowed"
            />
            <span className={bodyText}>
              In app only. Show it on each recipient&apos;s event page and send
              no email.
            </span>
          </label>

          <div className="flex flex-col gap-3 sm:flex-row">
            <button
              type="button"
              onClick={handleSend}
              disabled={readOnly || !canSend}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={`${btnPrimary} w-full sm:w-auto`}
            >
              {sending
                ? inAppOnly
                  ? "Publishing…"
                  : "Sending…"
                : inAppOnly
                  ? `Publish to ${recipients}`
                  : `Send to ${recipients}`}
            </button>
            <button
              type="button"
              onClick={handleTest}
              disabled={readOnly || !composed || sending || sendTest.isPending}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={`${btnSecondary} w-full sm:w-auto`}
            >
              {sendTest.isPending ? "Sending test…" : "Send test to me"}
            </button>
          </div>

          {testNote && (
            <p
              role="status"
              className="border-accent border-l-2 pl-3 text-[15px] text-[var(--text-primary)]"
            >
              {testNote}
            </p>
          )}

          {error && <Alert rule>{error}</Alert>}

          {run && <SendProgress done={run.done} total={run.total} />}

          {progress && (
            <p
              role="status"
              className="border-accent border-l-2 pl-3 text-[15px] text-[var(--text-primary)] tabular-nums"
            >
              {progress}
            </p>
          )}
        </div>
      </section>

      <section className={sectionRule}>
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div>
            <h2 className={itemTitle}>Who is on the interest list</h2>
            <p className={`mt-1 max-w-2xl ${meta}`}>
              School, country, graduation year and experience: the answers the
              public form collects.
            </p>
          </div>
          <button
            type="button"
            onClick={() => setShowInterest((open) => !open)}
            className={textLink}
          >
            {showInterest ? "Hide list" : "Show list"}
          </button>
        </div>

        {showInterest && (
          <div className="mt-4">
            {(interestRows?.items.length ?? 0) === 0 ? (
              <EmptyState>
                Nobody has registered interest yet. People join the list from
                the edition&apos;s public page.
              </EmptyState>
            ) : (
              <div className={tableWrap}>
                <table className={`${table} min-w-[640px]`}>
                  <thead>
                    <tr className="border-b border-[var(--border-subtle)]">
                      <th className={th}>Name</th>
                      <th className={th}>Email</th>
                      <th className={th}>School</th>
                      <th className={th}>Country</th>
                      <th className={`${th} text-right`}>Grad year</th>
                      <th className={th}>Experience</th>
                    </tr>
                  </thead>
                  <tbody className="text-[var(--text-muted)]">
                    {interestRows?.items.map((row) => (
                      <tr key={row.userId} className={tableRow}>
                        <td className={`${td} text-[var(--text-primary)]`}>
                          {row.name ?? "—"}
                        </td>
                        <td className={td}>{row.email}</td>
                        <td className={td}>{row.school ?? "—"}</td>
                        <td className={td}>{row.country ?? "—"}</td>
                        <td className={`${td} text-right tabular-nums`}>
                          {row.graduationYear ?? "—"}
                        </td>
                        <td className={td}>{row.experience ?? "—"}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </div>
        )}
      </section>
    </div>
  );
}
