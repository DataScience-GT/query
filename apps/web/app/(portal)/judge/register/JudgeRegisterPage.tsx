"use client";

import React, { useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { DIETARY_OPTIONS } from "@/components/hackathon/constants";
import {
  FormErrorAlert,
  FormNavigation,
  StepContainer,
} from "@/components/hackathon/FormComponents";
import { LoadingScreen } from "@/components/portal/LoadingScreen";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { hackathonPathSegment } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { JudgeService } from "@query/contract/gen/query/v1/judge_pb";
import {
  btnPrimary,
  btnSecondary,
  fieldHint,
  meta,
  page,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { FormChipSelect, FormMultiChipSelect } from "@query/ui/FormChipSelect";
import { FormInput } from "@query/ui/FormInput";
import { FormTextarea } from "@query/ui/FormTextarea";
import { StepProgress } from "@query/ui/StepProgress";

const JUDGE_REGISTRATION_STEPS = [
  "Event",
  "About you",
  "Experience",
  "Logistics",
];

export default function JudgeRegisterPage() {
  const router = useRouter();
  const { data: session, status: authStatus } = useSession();
  // Null until the judge moves, so the first step can depend on data that has
  // not loaded yet.
  const [pickedStep, setStep] = useState<number | null>(null);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState(false);

  const { data: hackathons, isLoading } = useQuery(
    HackathonService.method.list,
    {},
  );
  // An application or a participant registration for the edition means the
  // form would only end in a refusal from judge.register.
  const signedIn = authStatus === "authenticated";
  const { data: applications, isLoading: applicationsLoading } = useQuery(
    JudgeService.method.myApplications,
    undefined,
    { enabled: signedIn },
  );
  const { data: registrations, isLoading: registrationsLoading } = useQuery(
    HackathonService.method.myRegistrations,
    undefined,
    { enabled: signedIn },
  );
  const queryClient = useQueryClient();
  const registerMutation = useMutation(JudgeService.method.register, {
    onSuccess: () => {
      setSuccess(true);
      // Or /judge still offers "Apply to Judge", which now throws "already
      // applied".
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgeService.method.myApplications,
          cardinality: undefined,
        }),
      });
    },
    onError: (e) => setError(errorText(e)),
  });

  // Form State
  // /judge links here with the edition already chosen; starting step 0 empty
  // made the judge pick it again.
  const searchParams = useSearchParams();
  const [linkedHackathonId] = useState(
    () => searchParams.get("hackathonId") ?? "",
  );
  const [hackathonId, setHackathonId] = useState(linkedHackathonId);
  // ?edit=1 reopens the form on the judge's saved application.
  const editRequested = searchParams.get("edit") === "1" && !!linkedHackathonId;
  const { data: saved, isLoading: savedLoading } = useQuery(
    JudgeService.method.myApplication,
    { hackathonId: linkedHackathonId },
    { enabled: signedIn && editRequested },
  );
  const savedApplication = saved?.value;
  // With no application to edit (an ?edit=1 link for an edition they never
  // applied to), fall back to the ordinary form instead of waiting forever.
  const editing = editRequested && (savedLoading || !!savedApplication);
  const updateMutation = useMutation(JudgeService.method.updateMyApplication, {
    onSuccess: () => {
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgeService.method.myApplications,
          cardinality: undefined,
        }),
      });
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: JudgeService.method.myApplication,
          cardinality: undefined,
        }),
      });
      router.push("/judge");
    },
    onError: (e) => setError(errorText(e)),
  });
  const [preferredTrack, setPreferredTrack] = useState("");
  // Null until edited, so the session's name and email fill in whenever it
  // arrives without an effect to copy them over.
  const [typedName, setName] = useState<string | null>(null);
  const [typedEmail, setEmail] = useState<string | null>(null);
  const name = typedName ?? session?.user?.name ?? "";
  const email = typedEmail ?? session?.user?.email ?? "";
  const [phone, setPhone] = useState("");
  const [company, setCompany] = useState("");
  const [title, setTitle] = useState("");
  const [specialty, setSpecialty] = useState("");
  const [linkedinUrl, setLinkedinUrl] = useState("");
  const [githubUrl, setGithubUrl] = useState("");
  const [previousExperience, setPreviousExperience] = useState("");
  const [whyJudge, setWhyJudge] = useState("");
  const [dietary, setDietary] = useState<string[]>([]);
  const [canAttend, setCanAttend] = useState("");
  const [prefilled, setPrefilled] = useState(false);

  // Copy the saved answers in once. Done during render, not in an effect, so
  // the first paint of the form already shows them.
  if (editing && savedApplication && !prefilled) {
    setPrefilled(true);
    setName(savedApplication.name ?? "");
    setEmail(savedApplication.email ?? "");
    setPhone(savedApplication.phone ?? "");
    setCompany(savedApplication.company ?? "");
    setTitle(savedApplication.title ?? "");
    setSpecialty(savedApplication.specialty ?? "");
    setLinkedinUrl(savedApplication.linkedinUrl ?? "");
    setGithubUrl(savedApplication.githubUrl ?? "");
    setPreviousExperience(savedApplication.previousExperience ?? "");
    setWhyJudge(savedApplication.whyJudge ?? "");
    setDietary(savedApplication.dietaryRestrictions);
    setPreferredTrack(savedApplication.preferredTrack ?? "");
    setCanAttend(
      savedApplication.canAttendInPerson == null
        ? ""
        : savedApplication.canAttendInPerson
          ? "Yes"
          : "No",
    );
  }

  // judge.register is protected, so an outside professional following a shared
  // link filled in all four steps and only then got "Not authenticated".
  useLoginRedirect(authStatus);

  if (authStatus === "loading" || authStatus === "unauthenticated") {
    return <LoadingScreen message="Checking your session…" />;
  }

  if (
    isLoading ||
    applicationsLoading ||
    registrationsLoading ||
    (editRequested && savedLoading)
  ) {
    return <LoadingScreen message="Loading hackathons…" />;
  }

  // `closed` belongs here: closing participant registration is the natural step
  // *before* recruiting judges, and leaving it out emptied this page with no
  // explanation exactly when organisers were sending the link out.
  const activeHackathons =
    hackathons?.items.filter(
      // Announced too: judges are recruited before registration opens.
      (h) =>
        h.status === "announced" ||
        h.status === "open" ||
        h.status === "closed" ||
        h.status === "in_progress",
    ) || [];

  const selectedHackathon = activeHackathons.find((h) => h.id === hackathonId);
  // Volunteering is its own application, per edition. Offered once the
  // edition is known: the one picked, or the only one there is.
  const volunteerEdition =
    selectedHackathon ??
    (activeHackathons.length === 1 ? activeHackathons[0] : undefined);
  const trackOptions = [
    ...(selectedHackathon?.tracks ?? []),
    ...(selectedHackathon?.challenges ?? []),
  ];

  // A link from /judge already chose the edition, so a valid one skips the
  // picker; a stale or unknown id still lands on it.
  const step =
    pickedStep ??
    (activeHackathons.some((h) => h.id === linkedHackathonId) ? 1 : 0);

  const application = applications?.items.find(
    (a) => a.hackathonId === hackathonId,
  );
  const isParticipant = !!registrations?.items.some(
    (r) => r.hackathonId === hackathonId,
  );

  function validateStep(s: number): boolean {
    setError("");
    if (s === 0) {
      if (!selectedHackathon) {
        setError("Pick a hackathon to judge.");
        return false;
      }
    } else if (s === 1) {
      if (!name.trim()) {
        setError("Enter your full name.");
        return false;
      }
      if (!email.trim() || !email.includes("@")) {
        setError("Enter a valid email address.");
        return false;
      }
    } else if (s === 2) {
      if (!previousExperience.trim()) {
        setError("Tell us about your judging experience (or say none).");
        return false;
      }
      if (!whyJudge.trim()) {
        setError("Tell us why you want to judge.");
        return false;
      }
    } else if (s === 3) {
      if (!canAttend) {
        setError("Tell us whether you can attend in person.");
        return false;
      }
    }
    return true;
  }

  function handleNext() {
    if (!validateStep(step)) return;
    setStep(Math.min(step + 1, JUDGE_REGISTRATION_STEPS.length - 1));
  }

  function handleBack() {
    setError("");
    setStep(Math.max(step - 1, editing ? 1 : 0));
  }

  function handleSubmit() {
    if (!validateStep(3)) return;
    setError("");
    const payload = {
      hackathonId,
      name: name.trim(),
      email: email.trim(),
      phone: phone.trim() || undefined,
      company: company.trim() || undefined,
      title: title.trim() || undefined,
      specialty: specialty.trim() || undefined,
      linkedinUrl: linkedinUrl.trim() || undefined,
      githubUrl: githubUrl.trim() || undefined,
      previousExperience: previousExperience.trim(),
      whyJudge: whyJudge.trim(),
      dietaryRestrictions: dietary.length ? dietary : undefined,
      canAttendInPerson: canAttend === "Yes",
      preferredTrack: preferredTrack || undefined,
    };
    if (editing) updateMutation.mutate(payload);
    else registerMutation.mutate(payload);
  }

  if (success && !editing) {
    return (
      <main className={page}>
        <div className="max-w-xl">
          {/* judge.setActive sends the approval email on the transition. */}
          <PageHeader
            kicker="Application received"
            title="Judge registration"
            dek="An organizer will review it. You'll get an email once you're approved."
          />
          <Link href="/judge" className={`${btnPrimary} min-h-11`}>
            See your application
          </Link>
        </div>
      </main>
    );
  }

  // Shown instead of the form: the edition is already settled one way or the
  // other, and submitting would be refused.
  const full = !!selectedHackathon?.judgeApplicationsClosed;
  if (!editing && selectedHackathon && (application || isParticipant || full)) {
    return (
      <main className={page}>
        <div className="max-w-xl">
          <PageHeader
            kicker={
              application
                ? application.approved
                  ? `You're judging ${selectedHackathon.name}`
                  : "Application received"
                : full
                  ? selectedHackathon.name
                  : `You're registered for ${selectedHackathon.name}`
            }
            title="Judge registration"
            dek={
              application
                ? application.approved
                  ? application.spotAcceptedAt
                    ? "You accepted your spot. On judging day, open the hackathon from your judging page."
                    : application.canAttendInPerson === false
                      ? "You told us you can't make it. If that changes, accept your spot on your judging page."
                      : "An organizer approved your application. Accept your spot on your judging page."
                  : `An organizer will review your application to judge ${selectedHackathon.name}. You'll get an email once you're approved.`
                : full
                  ? "Judge applications are closed. We already have the maximum number of judges."
                  : "People registered as participants can't judge the same event."
            }
          />
          <div className="flex flex-wrap gap-3">
            {application ? (
              <Link href="/judge" className={`${btnPrimary} min-h-11`}>
                See your application
              </Link>
            ) : (
              <Link href="/hackathons" className={`${btnSecondary} min-h-11`}>
                Back to hackathons
              </Link>
            )}
            <button
              type="button"
              onClick={() => {
                setHackathonId("");
                setStep(0);
              }}
              className={`${btnSecondary} min-h-11`}
            >
              Choose another event
            </button>
          </div>
        </div>
      </main>
    );
  }

  return (
    <main className={page}>
      <PageHeader
        back={{ href: "/judge", label: "Judging" }}
        kicker={editing ? "Edit your application" : undefined}
        title="Judge registration"
        dek={
          editing ? (
            "Update your answers. Your approval status does not change."
          ) : (
            <>
              Pick a hackathon, tell us about yourself, and choose a track.
              Takes about five minutes.
              {volunteerEdition && (
                <>
                  {" "}
                  Want to run the weekend instead?{" "}
                  <Link
                    href={`/hackathons/${hackathonPathSegment(volunteerEdition.name, volunteerEdition.id)}/volunteer`}
                    className={textLink}
                  >
                    Apply to volunteer
                  </Link>
                  .
                </>
              )}
            </>
          )
        }
      />

      <div className="max-w-3xl border-t border-[var(--border-subtle)] pt-6">
        <StepProgress steps={JUDGE_REGISTRATION_STEPS} current={step} />

        {step === 0 && (
          <StepContainer title="Which event will you judge?">
            {activeHackathons.length === 0 ? (
              <EmptyState
                title="No hackathon is taking judges yet"
                action={
                  <Link
                    href="/hackathons"
                    className={`${btnSecondary} min-h-11`}
                  >
                    See hackathons
                  </Link>
                }
              >
                Judge applications open before each event. Check back closer to
                the next one.
              </EmptyState>
            ) : (
              <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                {activeHackathons.map((h) => (
                  <button
                    key={h.id}
                    type="button"
                    aria-pressed={hackathonId === h.id}
                    onClick={() => setHackathonId(h.id)}
                    className={`min-h-11 rounded-[var(--radius-md)] border p-5 text-left transition-colors ${
                      hackathonId === h.id
                        ? "border-accent bg-[var(--accent-dim)]"
                        : "border-[var(--border-subtle)] bg-[var(--bg-card)] hover:border-[var(--border-hover)]"
                    }`}
                  >
                    <span className="block text-[17px] font-semibold text-[var(--text-primary)]">
                      {h.name}
                    </span>
                    {h.description && (
                      <span className={`mt-1 line-clamp-2 block ${meta}`}>
                        {h.description}
                      </span>
                    )}
                  </button>
                ))}
              </div>
            )}
          </StepContainer>
        )}

        {step === 1 && (
          <StepContainer title="About you">
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="Full name"
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="Jane Doe"
              />
              <FormInput
                label="Email"
                required
                type="email"
                autoComplete="email"
                spellCheck={false}
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="jane@example.com"
              />
            </div>
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="Company or organization"
                value={company}
                onChange={(e) => setCompany(e.target.value)}
                placeholder="Acme Corp"
              />
              <FormInput
                label="Title or role"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder="Senior Software Engineer"
              />
            </div>
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="Phone"
                value={phone}
                onChange={(e) => setPhone(e.target.value)}
                placeholder="(555) 123-4567"
              />
              <FormInput
                label="Specialty"
                value={specialty}
                onChange={(e) => setSpecialty(e.target.value)}
                placeholder="e.g. AI, Web3, Design, Product"
              />
            </div>
          </StepContainer>
        )}

        {step === 2 && (
          <StepContainer title="Experience">
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="LinkedIn URL"
                type="url"
                value={linkedinUrl}
                onChange={(e) => setLinkedinUrl(e.target.value)}
                placeholder="https://linkedin.com/in/…"
              />
              <FormInput
                label="GitHub URL"
                type="url"
                value={githubUrl}
                onChange={(e) => setGithubUrl(e.target.value)}
                placeholder="https://github.com/…"
              />
            </div>
            <FormTextarea
              label="Judging or mentoring you have done"
              required
              value={previousExperience}
              onChange={(e) => setPreviousExperience(e.target.value)}
              placeholder="Hackathons you have judged, students you have mentored…"
              rows={3}
            />
            <FormTextarea
              label="Why do you want to judge?"
              required
              value={whyJudge}
              onChange={(e) => setWhyJudge(e.target.value)}
              placeholder="What excites you about being a judge for this event?"
              rows={3}
            />
          </StepContainer>
        )}

        {step === 3 && (
          <StepContainer title="Logistics">
            {/* The chosen edition's own labels, not free text, so organisers
                placing judges in rooms see a track that exists. Leaving it
                unset means "any project", which is a real and common answer. */}
            {trackOptions.length > 0 ? (
              <>
                <FormChipSelect
                  label="Track you would like to judge"
                  options={trackOptions}
                  value={preferredTrack}
                  onChange={setPreferredTrack}
                  allowDeselect
                />
                <p className={`mt-2 ${fieldHint}`}>
                  Tracks aren&apos;t final yet and may change.
                </p>
              </>
            ) : (
              <p className={fieldHint}>
                This hackathon has no tracks published yet. You can apply
                without one.
              </p>
            )}
            <div className="mt-6">
              <FormChipSelect
                label="Can you attend in person?"
                required
                options={["Yes", "No"]}
                value={canAttend}
                onChange={setCanAttend}
              />
              <p className={`mt-2 ${fieldHint}`}>
                Judging is in person at Georgia Tech in Atlanta, on Sunday only.
                We can&apos;t pay for travel or lodging. You&apos;re welcome to
                join us earlier in the weekend, but nothing is scheduled for
                judges before Sunday.
              </p>
            </div>
            <div className="mt-6">
              <FormMultiChipSelect
                label="Dietary restrictions"
                options={[...DIETARY_OPTIONS]}
                selected={dietary}
                onChange={setDietary}
                noneOption="None"
              />
            </div>
          </StepContainer>
        )}

        <FormErrorAlert message={error} />
        <FormNavigation
          step={step}
          totalSteps={JUDGE_REGISTRATION_STEPS.length}
          onBack={handleBack}
          onNext={handleNext}
          onSubmit={handleSubmit}
          onCancel={() => router.push(editing ? "/judge" : "/hackathons")}
          isSubmitting={registerMutation.isPending || updateMutation.isPending}
          submitLabel={editing ? "Save changes" : undefined}
        />
      </div>
    </main>
  );
}
