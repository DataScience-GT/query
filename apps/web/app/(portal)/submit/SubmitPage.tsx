"use client";

import type { DateLike } from "@/lib/rpc/time";
import type { ReactNode } from "react";
import { Suspense, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { StickyActions } from "@/components/portal/StickyActions";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { VENUE_TZ } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Check } from "lucide-react";
import { useSession } from "next-auth/react";

import type { Tone } from "@query/ui/classes";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { TeamService } from "@query/contract/gen/query/v1/team_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnDanger,
  btnPrimary,
  chip,
  fieldLabel,
  input,
  itemTitle,
  page,
  status as statusLine,
  textLink,
} from "@query/ui/classes";
import { ConfirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { FormInput } from "@query/ui/FormInput";

/**
 * Deadlines are rendered in the event's own time zone, not the viewer's. Half
 * the field is remote, and a submission deadline shown in the wrong zone is the
 * one rendering mistake that costs someone their entry.
 */
const formatMoment = (moment: Date) =>
  moment.toLocaleString("en-US", {
    weekday: "short",
    month: "short",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    timeZoneName: "short",
    timeZone: VENUE_TZ,
  });

/** A deadline that never breaks across lines: "EST." alone on a line is unreadable. */
const Moment = ({ at }: { at?: DateLike }) =>
  at ? (
    <span className="font-semibold whitespace-nowrap">
      {formatMoment(toDate(at))}
    </span>
  ) : null;

/** A pick-many pill: the check says "on", so it does not read as a single choice. */
const pickChip = (selected: boolean) =>
  `${chip(selected)} inline-flex min-h-11 items-center gap-1.5 px-4 sm:min-h-9 sm:px-3`;

/** Visible at 3:1 against the page in both themes, unlike the browser's grey box. */
const checkBox =
  "peer h-5 w-5 shrink-0 cursor-pointer appearance-none rounded-[4px] border-2 border-accent bg-transparent checked:bg-accent focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

/** A teammate's view of the form: filed values read as values, not empty fields. */
const readOnlyField =
  "read-only:bg-transparent read-only:border-[var(--border-subtle)]";

function SubmitPortalContent() {
  const { data: session, status } = useSession();
  const searchParams = useSearchParams();
  const urlHackathonId = searchParams.get("id");

  const queryClient = useQueryClient();

  // Context & State
  const [selectedHackathonId, setSelectedHackathonId] = useState<string>(
    urlHackathonId || "",
  );
  // The id can come straight from the URL or the picker, so it is encoded
  // wherever it becomes part of a link path.
  const hackathonPath = `/hackathons/${encodeURIComponent(selectedHackathonId)}`;
  const [confirmWithdraw, setConfirmWithdraw] = useState(false);

  const [projectName, setProjectName] = useState("");
  const [projectDesc, setProjectDesc] = useState("");
  const [githubUrl, setGithubUrl] = useState("");
  const [videoUrl, setVideoUrl] = useState("");
  const [demoUrl, setDemoUrl] = useState("");
  // Judge routing filters on exactly these three. A submission without them
  // reaches no track judge and no sponsor judge at all.
  const [tracks, setTracks] = useState<string[]>([]);
  const [challenges, setChallenges] = useState<string[]>([]);
  const [isCreateX, setIsCreateX] = useState(false);

  // Sends a signed-out visitor to sign in and back here.
  useLoginRedirect(status);

  const [error, setError] = useState("");
  const [successMessage, setSuccessMessage] = useState("");
  const [projectSubmitted, setProjectSubmitted] = useState(false);
  // Which hackathon the form below has already been filled from, so a
  // background refetch cannot overwrite what someone is part-way through
  // typing.
  const [prefilledFor, setPrefilledFor] = useState("");

  // Queries
  const { data: myRegs, isLoading: loadingRegs } = useQuery(
    HackathonService.method.myRegistrations,
    undefined,
    {
      enabled: !!session,
      // An accepted attendee gets checked in at the venue, which is what
      // unlocks the form. Poll for it only on the event's days, so the page
      // updates without a reload and idle tabs stay quiet. Day granularity on
      // the viewer's clock, as the event page does: a badge scanned before
      // doors open still counts.
      refetchInterval: (query) => {
        const reg = query.state.data?.items.find(
          (r) => r.hackathonId === selectedHackathonId,
        );
        if (reg?.registrationStatus !== "approved") return false;
        const startOfDay = (d: DateLike) => toDate(d).setHours(0, 0, 0, 0);
        const today = startOfDay(new Date());
        const started =
          !!reg.hackathon?.startDate &&
          startOfDay(reg.hackathon.startDate) <= today;
        const ended =
          !!reg.hackathon?.endDate && today > startOfDay(reg.hackathon.endDate);
        return started && !ended ? 30_000 : false;
      },
    },
  );

  // The project a submit would overwrite — the team's entry, or the solo one
  // this participant filed. Reading it from the team alone leaves every solo
  // hacker staring at a blank form over a live submission.
  const mySubmission = useQuery(
    TeamService.method.mySubmission,
    { hackathonId: selectedHackathonId },
    { enabled: !!session && !!selectedHackathonId },
  );
  // Absent when the caller has no project.
  const submission = mySubmission.data?.value;

  // The event's own track and challenge lists. Offering free text instead
  // would be worse than offering nothing: judge assignment matches these
  // strings exactly, so a typo silently removes a project from a judge's pool.
  const { data: hackathonDetail } = useQuery(
    HackathonService.method.getById,
    { id: selectedHackathonId },
    { enabled: !!session && !!selectedHackathonId },
  );

  // The window the submit mutation gates on. The page never queried it, so the
  // refusal only ever arrived after the form was filled in.
  const submissionWindow = useQuery(
    TeamService.method.submissionWindow,
    { hackathonId: selectedHackathonId },
    { enabled: !!session && !!selectedHackathonId },
  );

  const availableTracks = hackathonDetail?.tracks ?? [];
  const availableChallenges = hackathonDetail?.challenges ?? [];

  const toggle = (
    value: string,
    current: string[],
    set: (next: string[]) => void,
  ) =>
    set(
      current.includes(value)
        ? current.filter((v) => v !== value)
        : [...current, value],
    );

  // We get the specific registration / team context based on selected hackathon
  const currentReg = myRegs?.items.find(
    (r) => r.hackathonId === selectedHackathonId,
  );
  // Same gate as TeamsTab: forming a team needs acceptance, and the server
  // refuses anyone else, so the controls are not offered until then.
  const admitted =
    currentReg?.registrationStatus === "approved" ||
    currentReg?.registrationStatus === "checked_in";
  // A withdrawn project stays as a draft row, so the row alone is not a
  // submission.
  const hasSubmitted =
    (!!submission && submission.status !== "draft") ||
    currentReg?.hasSubmittedProject ||
    projectSubmitted;
  // submitProject and withdrawProject refuse everyone but the captain, so
  // teammates see the entry but cannot change it.
  const readOnly =
    !!currentReg?.team && currentReg.team.captainId !== session?.user?.id;
  // The team list already carries the captain; it is read only to name them.
  const teamRoster = useQuery(
    TeamService.method.list,
    { hackathonId: selectedHackathonId },
    { enabled: readOnly && !!selectedHackathonId },
  );
  const captainName = teamRoster.data?.items.find(
    (t) => t.id === currentReg?.team?.id,
  )?.captain?.name;

  // Mutations
  const submitProject = useMutation(TeamService.method.submitProject, {
    onSuccess: () => {
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonService.method.myRegistrations,
          cardinality: undefined,
        }),
      });
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: TeamService.method.mySubmission,
          cardinality: undefined,
        }),
      });
      setError("");
      setSuccessMessage(
        "Project submitted. Judging is in person: your team presents to judges for each challenge, and the event's Judging tab shows where and when.",
      );
      setProjectSubmitted(true);
    },
    onError: (err) => setError(errorText(err)),
  });

  // Leaving or disbanding a team refuses while a submission stands and tells
  // the user to withdraw it first, so there has to be a way to do that.
  const withdrawProject = useMutation(TeamService.method.withdrawProject, {
    onSuccess: () => {
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonService.method.myRegistrations,
          cardinality: undefined,
        }),
      });
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: TeamService.method.mySubmission,
          cardinality: undefined,
        }),
      });
      setError("");
      setProjectSubmitted(false);
      setConfirmWithdraw(false);
      setSuccessMessage(
        "Submission withdrawn. It is back to draft and no longer entered for judging.",
      );
    },
    // The refusal shows in the withdraw section, beside the button tapped.
    onError: () => setConfirmWithdraw(false),
  });

  // Still submittable: until 12 hours after the event ends. The default pick
  // and the dropdown use the same rule; defaulting to myRegs[0] could select
  // a past edition the dropdown did not even list.
  const isActiveReg = (reg: NonNullable<typeof myRegs>["items"][number]) =>
    reg.hackathon?.endDate
      ? new Date(
          toDate(reg.hackathon.endDate).getTime() + 12 * 60 * 60 * 1000,
        ) >= new Date()
      : true;

  if (!selectedHackathonId && myRegs && myRegs.items.length > 0) {
    const firstReg = myRegs.items.find(isActiveReg);
    if (firstReg) {
      setSelectedHackathonId(firstReg.hackathonId);
    }
  }

  // Fill the form from the existing submission, once per selected event.
  // Clearing when there is none matters as much as filling: the form used to
  // keep the previous event's answers after switching, so a submit could file
  // one hackathon's project against another.
  if (
    selectedHackathonId &&
    !mySubmission.isPending &&
    prefilledFor !== selectedHackathonId
  ) {
    const p = submission;
    setProjectName(p?.name ?? "");
    setProjectDesc(p?.description ?? "");
    setGithubUrl(p?.githubUrl ?? "");
    setVideoUrl(p?.videoUrl ?? "");
    setDemoUrl(p?.demoUrl ?? "");
    setTracks(p?.tracks ?? []);
    setChallenges(p?.challenges ?? []);
    setIsCreateX(p?.isCreateX ?? false);
    setPrefilledFor(selectedHackathonId);
  }

  if (status === "loading" || loadingRegs) return <PageLoading />;
  if (!session) return null;

  const activeRegs = myRegs?.items.filter(isActiveReg) || [];
  // One live event is already named by the kicker; the picker earns its place
  // only when there is something to choose.
  const showEventPicker =
    activeRegs.length > 1 ||
    !activeRegs.some((r) => r.hackathonId === selectedHackathonId);

  // A teammate reads what was filed; a row of dimmed buttons says it badly.
  const filedChips = (picked: string[]) =>
    picked.length > 0 ? (
      picked.map((v) => (
        <span key={v} className={chip(true)}>
          {v}
        </span>
      ))
    ) : (
      <p className="text-[13px] text-[var(--text-muted)]">None picked</p>
    );

  // One line that says where the entry stands, so nobody has to read the form
  // to learn it: filed or not, in judging, and until when it can change.
  const win = submissionWindow.data;
  const standingParts: ReactNode[] = [];
  if (hasSubmitted) {
    if (mySubmission.data?.inJudging) standingParts.push("In judging");
    if (win?.canEditExisting) {
      standingParts.push(
        <>
          {readOnly ? "Your team can edit until" : "Editable until"}{" "}
          <Moment at={win.editsCloseAt} />
        </>,
      );
    } else if (win) {
      standingParts.push(
        <>
          Edits closed <Moment at={win.editsCloseAt} />
        </>,
      );
    }
    if (mySubmission.data?.inJudging) {
      standingParts.push(
        <Link href={`${hackathonPath}?tab=JUDGING`} className={textLink}>
          See where and when you present
        </Link>,
      );
    }
  } else if (win?.cancelled) {
    standingParts.push("This hackathon was cancelled");
  } else if (win?.notYetOpen) {
    standingParts.push(
      <>
        Opens <Moment at={win.opensAt} />
      </>,
    );
  } else if (win) {
    standingParts.push(
      <>
        {win.isOpen ? "Closes" : "Closed"} <Moment at={win.closesAt} />
      </>,
    );
  }
  const standingTone: Tone = hasSubmitted
    ? "success"
    : win && !win.isOpen && !win.notYetOpen
      ? "warning"
      : "neutral";

  return (
    <main className={page}>
      <PageHeader
        title="Submit project"
        kicker={currentReg?.hackathon?.name}
        back={
          currentReg?.hackathon
            ? { href: hackathonPath, label: "Event page" }
            : undefined
        }
      />

      {!myRegs || myRegs.items.length === 0 ? (
        <EmptyState
          title="No hackathon registration yet"
          action={
            <Link href="/hackathons" className={btnPrimary}>
              Browse hackathons
            </Link>
          }
        >
          Once you register for a hackathon, you can submit your project here.
        </EmptyState>
      ) : (
        <div className="space-y-8">
          {currentReg && (
            <p
              data-testid="submission-standing"
              className="flex flex-wrap items-center gap-x-4 gap-y-1 border-y border-[var(--border-subtle)] py-3 text-[15px] text-[var(--text-muted)] sm:gap-x-2.5"
            >
              <span className={statusLine(standingTone)}>
                {hasSubmitted ? "Submitted" : "Not submitted yet"}
              </span>
              {standingParts.map((part, i) => (
                <span key={i} className="flex items-center gap-2.5">
                  <span aria-hidden="true" className="hidden sm:inline">
                    ·
                  </span>
                  <span>{part}</span>
                </span>
              ))}
            </p>
          )}

          <div className="grid grid-cols-1 gap-10 lg:grid-cols-12">
            {/* Context and team */}
            <aside className="space-y-8 lg:col-span-4">
              {showEventPicker && (
                <div>
                  <label htmlFor="event-context" className={fieldLabel}>
                    Hackathon
                  </label>
                  <select
                    id="event-context"
                    className={`${input} min-h-11`}
                    value={selectedHackathonId}
                    onChange={(e) => {
                      setSelectedHackathonId(e.target.value);
                      setError("");
                      setSuccessMessage("");
                      setProjectSubmitted(false);
                      setConfirmWithdraw(false);
                    }}
                  >
                    <option value="" disabled>
                      Select a hackathon…
                    </option>
                    {activeRegs.map((r) => (
                      <option key={r.hackathonId} value={r.hackathonId}>
                        {r.hackathon?.name}
                      </option>
                    ))}
                  </select>
                </div>
              )}

              <div
                className={
                  showEventPicker
                    ? "border-t border-[var(--border-subtle)] pt-6"
                    : undefined
                }
              >
                <h2 className="text-[13px] font-medium text-[var(--text-muted)]">
                  {currentReg?.team ? "Your team" : "Team"}
                </h2>
                {currentReg?.team ? (
                  <>
                    <p className={`mt-1 ${itemTitle}`}>
                      {currentReg.team.name}
                    </p>
                    <p className="mt-1 text-[13px] text-[var(--text-muted)]">
                      {currentReg.team.currentMembers} of{" "}
                      {currentReg.team.maxMembers} members ·{" "}
                      {readOnly
                        ? `${captainName ?? "your captain"} submits for the team`
                        : "you're the captain"}
                    </p>
                  </>
                ) : (
                  <p className={`mt-1 ${body}`}>
                    {admitted
                      ? "You're submitting solo. Create a team or join one from the event's Teams tab."
                      : "You can create or join a team once you have been accepted."}
                  </p>
                )}
                {currentReg && (currentReg.team || admitted) && (
                  <Link
                    href={`${hackathonPath}?tab=TEAMS`}
                    className={`mt-1 min-h-11 ${textLink}`}
                  >
                    {currentReg.team ? "Manage team" : "Create or join a team"}
                  </Link>
                )}
              </div>
            </aside>

            {/* Project submission */}
            <section className="border-t border-[var(--border-subtle)] pt-8 lg:col-span-8 lg:border-t-0 lg:pt-0">
              {/* Admission, said before the form is filled in. Acceptance lets
                you form a team; submitting needs the pass scan, because
                judging happens in person. */}
              {currentReg && currentReg.registrationStatus !== "checked_in" && (
                <p className="mb-8 border-l-2 border-[var(--warning)] pl-3 text-[15px] text-[var(--text-primary)]">
                  {currentReg.registrationStatus === "approved"
                    ? "You're accepted. Check in at the event before submitting: find a volunteer and have your pass scanned."
                    : currentReg.registrationStatus === "pending"
                      ? "Your registration is still being reviewed. You can form a team once you have been accepted."
                      : currentReg.registrationStatus === "waitlisted"
                        ? "You're on the waitlist. If a seat opens, you'll be accepted and can submit."
                        : "Your registration wasn't accepted, so you can't submit to this hackathon."}
                </p>
              )}
              {win?.notYetOpen && !win.cancelled && (
                <p className="mb-8 text-[13px] text-[var(--text-muted)]">
                  The form is here early so you can see what it asks for.
                </p>
              )}

              <form
                onSubmit={(e) => {
                  e.preventDefault();
                  if (readOnly) return;
                  submitProject.mutate({
                    hackathonId: selectedHackathonId,
                    teamId: currentReg?.team?.id,
                    name: projectName,
                    description: projectDesc,
                    githubUrl,
                    demoUrl,
                    videoUrl,
                    tracks,
                    challenges,
                    isCreateX,
                  });
                }}
                className="space-y-10"
              >
                {/* Name & Desc */}
                <div className="space-y-5">
                  <div>
                    <label htmlFor="project-name" className={fieldLabel}>
                      Project name{" "}
                      <span className="font-normal text-[var(--text-muted)]">
                        (required)
                      </span>
                    </label>
                    <input
                      id="project-name"
                      type="text"
                      required
                      readOnly={readOnly}
                      value={projectName}
                      onChange={(e) => setProjectName(e.target.value)}
                      placeholder="e.g. Transit delay predictor"
                      className={`${input} ${readOnlyField}`}
                    />
                  </div>
                  <div>
                    <label htmlFor="project-description" className={fieldLabel}>
                      Description{" "}
                      <span className="font-normal text-[var(--text-muted)]">
                        (required)
                      </span>
                    </label>
                    <textarea
                      id="project-description"
                      required
                      readOnly={readOnly}
                      value={projectDesc}
                      onChange={(e) => setProjectDesc(e.target.value)}
                      placeholder="Explain the problem you solved and how you built it…"
                      rows={5}
                      className={`resize-none ${input} ${readOnlyField} [field-sizing:content] min-h-[8.5rem]`}
                    />
                  </div>
                </div>

                {/* Tracks, challenges and CreateX — what judge assignment
                  routes on. Rendered only when the organizers configured
                  them, so an event without tracks shows nothing rather
                  than an empty box. */}
                {(availableTracks.length > 0 ||
                  availableChallenges.length > 0) && (
                  <div className="border-t border-[var(--border-subtle)] pt-6">
                    <h3 className={itemTitle}>Tracks and challenges</h3>
                    {!readOnly && (
                      <p className={`mt-1 ${body}`}>
                        Your project presents to judges for each challenge you
                        pick, so pick everything you are competing for.
                      </p>
                    )}

                    {availableTracks.length > 0 && (
                      <div className="mt-5">
                        <p id="submit-tracks" className={fieldLabel}>
                          Tracks
                        </p>
                        <div
                          role="group"
                          aria-labelledby="submit-tracks"
                          className="flex flex-wrap gap-2"
                        >
                          {readOnly
                            ? filedChips(tracks)
                            : availableTracks.map((track) => (
                                <button
                                  key={track}
                                  type="button"
                                  onClick={() =>
                                    toggle(track, tracks, setTracks)
                                  }
                                  aria-pressed={tracks.includes(track)}
                                  className={pickChip(tracks.includes(track))}
                                >
                                  {tracks.includes(track) && (
                                    <Check
                                      className="h-3.5 w-3.5"
                                      strokeWidth={2.5}
                                      aria-hidden="true"
                                    />
                                  )}
                                  {track}
                                </button>
                              ))}
                        </div>
                      </div>
                    )}

                    {availableChallenges.length > 0 && (
                      <div className="mt-5">
                        <p id="submit-challenges" className={fieldLabel}>
                          Sponsor challenges
                        </p>
                        <div
                          role="group"
                          aria-labelledby="submit-challenges"
                          className="flex flex-wrap gap-2"
                        >
                          {readOnly
                            ? filedChips(challenges)
                            : availableChallenges.map((challenge) => (
                                <button
                                  key={challenge}
                                  type="button"
                                  onClick={() =>
                                    toggle(challenge, challenges, setChallenges)
                                  }
                                  aria-pressed={challenges.includes(challenge)}
                                  className={pickChip(
                                    challenges.includes(challenge),
                                  )}
                                >
                                  {challenges.includes(challenge) && (
                                    <Check
                                      className="h-3.5 w-3.5"
                                      strokeWidth={2.5}
                                      aria-hidden="true"
                                    />
                                  )}
                                  {challenge}
                                </button>
                              ))}
                        </div>
                      </div>
                    )}

                    {readOnly ? (
                      isCreateX && (
                        <p className={`mt-6 ${body}`}>
                          Entered for the CreateX entrepreneurship prize.
                        </p>
                      )
                    ) : (
                      <label
                        htmlFor="is-createx"
                        className="mt-6 flex min-h-11 cursor-pointer items-start gap-3 py-2.5 text-[15px] text-[var(--text-muted)] transition-colors hover:text-[var(--text-primary)]"
                      >
                        <span className="relative mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center">
                          <input
                            id="is-createx"
                            type="checkbox"
                            checked={isCreateX}
                            onChange={(e) => setIsCreateX(e.target.checked)}
                            className={`${checkBox} absolute inset-0 min-h-0! min-w-0!`}
                          />
                          <Check
                            className="pointer-events-none relative h-3.5 w-3.5 text-[var(--text-on-accent)] opacity-0 peer-checked:opacity-100"
                            strokeWidth={3}
                            aria-hidden="true"
                          />
                        </span>
                        We are competing for the CreateX entrepreneurship prize
                      </label>
                    )}
                  </div>
                )}

                {/* Links */}
                <div className="border-t border-[var(--border-subtle)] pt-6">
                  <h3 className={itemTitle}>Links</h3>

                  <div className="mt-4 space-y-5">
                    <FormInput
                      label="GitHub repository"
                      id="github-url"
                      type="url"
                      readOnly={readOnly}
                      value={githubUrl}
                      onChange={(e) => setGithubUrl(e.target.value)}
                      placeholder="https://github.com/…"
                      className={readOnlyField}
                    />
                    <FormInput
                      label="Demo video"
                      id="video-url"
                      type="url"
                      readOnly={readOnly}
                      value={videoUrl}
                      onChange={(e) => setVideoUrl(e.target.value)}
                      placeholder="https://youtube.com/…"
                      className={readOnlyField}
                    />
                    <FormInput
                      label="Live demo URL"
                      id="demo-url"
                      type="url"
                      readOnly={readOnly}
                      value={demoUrl}
                      onChange={(e) => setDemoUrl(e.target.value)}
                      placeholder="https://…"
                      className={readOnlyField}
                    />
                  </div>
                </div>

                <div className="space-y-4 border-t border-[var(--border-subtle)] pt-6 empty:hidden">
                  {/* Feedback lands beside the button that was tapped, not in
                    the notices above the form. */}
                  {error && <Alert rule>{error}</Alert>}

                  {successMessage && (
                    <div
                      role="status"
                      className="space-y-2 border-l-2 border-[var(--success)] pl-3"
                    >
                      <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                        {successMessage}
                      </p>
                      {/* A withdrawn project is out of judging, so only a
                        submit points there. */}
                      {projectSubmitted ? (
                        <Link
                          href={`${hackathonPath}?tab=JUDGING`}
                          className={textLink}
                        >
                          Go to Judging
                        </Link>
                      ) : (
                        <Link href="/dashboard" className={textLink}>
                          Back to Home
                        </Link>
                      )}
                    </div>
                  )}

                  {hasSubmitted && !readOnly && !successMessage && (
                    <p className="text-[13px] text-[var(--text-muted)]">
                      Saving replaces your current entry.
                    </p>
                  )}
                </div>

                {/* A direct child of the form, so it has the whole form to stick through
                  on a phone and the form's one action stays in reach. */}
                {!readOnly && (
                  <StickyActions>
                    <button
                      type="submit"
                      disabled={submitProject.isPending}
                      className={`${btnPrimary} min-h-11 w-full sm:w-auto`}
                    >
                      {submitProject.isPending
                        ? "Submitting…"
                        : hasSubmitted
                          ? "Save changes"
                          : "Submit project"}
                    </button>
                  </StickyActions>
                )}
              </form>

              {/* Apart from Save on purpose: a thumb on Save must not land here. */}
              {hasSubmitted && !readOnly && (
                <section
                  aria-labelledby="withdraw-heading"
                  className="mt-14 border-t border-[var(--border-subtle)] pt-6"
                >
                  <h3 id="withdraw-heading" className={itemTitle}>
                    Withdraw submission
                  </h3>
                  <p className={`mt-1 max-w-xl ${body}`}>
                    It goes back to draft and is no longer entered for judging.
                    You can submit again while submissions are open.
                  </p>
                  {withdrawProject.isError && (
                    <Alert rule className="mt-4">
                      {errorText(withdrawProject.error)}
                    </Alert>
                  )}
                  <button
                    type="button"
                    onClick={() => {
                      setError("");
                      setSuccessMessage("");
                      setConfirmWithdraw(true);
                    }}
                    className={`mt-4 ${btnDanger}`}
                  >
                    Withdraw submission
                  </button>
                </section>
              )}
            </section>
          </div>
        </div>
      )}

      {confirmWithdraw && (
        <ConfirmDialog
          title="Withdraw your submission?"
          body="It goes back to draft and is no longer entered for judging."
          confirmLabel="Withdraw"
          tone="danger"
          busy={withdrawProject.isPending}
          onConfirm={() =>
            withdrawProject.mutate({ hackathonId: selectedHackathonId })
          }
          onCancel={() => setConfirmWithdraw(false)}
        />
      )}
    </main>
  );
}

export default function SubmitPortalPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <SubmitPortalContent />
    </Suspense>
  );
}
