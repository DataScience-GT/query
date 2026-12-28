"use client";

import type { LevelOfStudy, ShirtSize } from "@/components/hackathon/constants";
import type { ServerDraft } from "@/components/hackathon/registration-draft";
import { useEffect, useMemo, useRef, useState } from "react";
import {
  DIETARY_OPTIONS,
  DIETARY_OTHER,
  DIETARY_OTHER_PREFIX,
  GENDERS,
  LEVELS_OF_STUDY,
  MAJORS,
  REFERRAL_SOURCES,
  REGISTRATION_STEPS,
  SHIRT_SIZES,
  TRAVEL_DISTANCES,
  TRAVEL_METHODS,
  splitDietary,
} from "@/components/hackathon/constants";
import {
  FormErrorAlert,
  FormNavigation,
  StepContainer,
} from "@/components/hackathon/FormComponents";
import {
  clearLocalDraft,
  newestDraft,
  readLocalDraft,
  writeLocalDraft,
} from "@/components/hackathon/registration-draft";
import { useDraftSave } from "@/components/hackathon/use-draft-save";
import { useSchoolOptions } from "@/components/hackathon/use-school-options";
import { ResumeSection } from "@/components/portal/ResumeSection";
import { formatPhoneAsTyped, normalizePhone, phoneDigits } from "@/lib/phone";
import { overlapsRamadan } from "@/lib/ramadan";
import { useSession } from "next-auth/react";

import { MLH_CODE_OF_CONDUCT_URL } from "@query/core";
import {
  body,
  btnPrimary,
  btnSecondary,
  fieldHint,
  meta,
  sectionTitle,
  textLink,
} from "@query/ui/classes";
import { Alert } from "@query/ui/Alert";
import { FormChipSelect, FormMultiChipSelect } from "@query/ui/FormChipSelect";
import { FormInput } from "@query/ui/FormInput";
import { FormTextarea } from "@query/ui/FormTextarea";
import { SearchableSelect } from "@query/ui/SearchableSelect";
import { StepProgress } from "@query/ui/StepProgress";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { ResumeService } from "@query/contract/gen/query/v1/resume_pb";
import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { useQueryClient } from "@tanstack/react-query";
import type { HackathonServiceInterest } from "@query/contract/gen/query/v1/hackathon_pb";
import type { HackathonContentServiceParticipant } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { errorText } from "@/lib/rpc/errors";
import type { DateLike } from "@/lib/rpc/time";

type RegistrationStep = 0 | 1 | 2 | 3 | 4;
const LAST_STEP = 4;

const MLH_PRIVACY_URL = "https://mlh.io/privacy";
const MLH_CONTEST_TERMS_URL =
  "https://github.com/MLH/mlh-policies/blob/main/contest-terms.md";

// The fields that show their own error under the input (the `error` prop in
// the form below). Every other field is only told about in the alert.
const INLINE_ERROR_FIELDS = new Set([
  "firstName",
  "lastName",
  "phone",
  "age",
  "graduationYear",
  "country",
  "whyAttend",
  "techJourney",
  "helpfulFeedback",
  "dreamBuild",
  "travelFromCity",
  "travelFromCountry",
  "dietaryOther",
  "hackathonsAttended",
  "resumeUrl",
  "linkedinUrl",
  "githubUrl",
  "emergencyPhone",
]);

const YES_NO = ["Yes", "No"];
const YES_NO_PREFER = ["Yes", "No", "Prefer not to say"];
const EXCITEMENT_OPTIONS = Array.from({ length: 10 }, (_, i) => String(i + 1));
const NOT_SURE = "Not sure yet";

/** The line under the buttons about the draft. Quiet: nothing until the first save. */
const DRAFT_STATUS_TEXT = {
  idle: "",
  saving: "Saving…",
  saved: "Draft saved",
  failed: "Couldn't save your draft online. It is kept on this device.",
} as const;

/** A saved yes/no answer as the chip that shows it. */
const yesNo = (value: boolean | null | undefined) =>
  value == null ? "" : value ? "Yes" : "No";

// Native checkboxes; the accent colours the tick. The `!` beats the 44px
// minimum globals.css gives every checkbox on a touch screen, which would turn
// the box into a 44px block; the label row carries that target instead.
const checkboxClass =
  "mt-0.5 h-5 w-5 min-h-0! min-w-0! shrink-0 accent-[var(--accent)] cursor-pointer";
const checkboxRow = "flex min-h-11 items-start gap-3 cursor-pointer group";
const checkboxText =
  "text-[15px] leading-relaxed text-[var(--text-muted)] group-hover:text-[var(--text-primary)] transition-colors";

// Relative to now so the range never goes stale: last year's grads up to an
// incoming first-year's eight-year horizon.
const CURRENT_YEAR = new Date().getFullYear();
const MIN_GRAD_YEAR = CURRENT_YEAR - 1;
const MAX_GRAD_YEAR = CURRENT_YEAR + 8;

/** A typed link with https:// added when it has no scheme of its own. */
function withScheme(value: string): string {
  const link = value.trim();
  return !link || /^[a-z][a-z0-9+.-]*:\/\//i.test(link)
    ? link
    : `https://${link}`;
}

/** Whether a link is one the server would refuse, or names no site. */
function badLink(value: string): boolean {
  const link = withScheme(value);
  if (!link) return false;
  try {
    const { protocol, hostname, username, password } = new URL(link);
    return (
      !/^https?:$/.test(protocol) ||
      !hostname.includes(".") ||
      // An email address reads as a user at a site.
      !!(username || password) ||
      link.length > 500
    );
  } catch {
    return true;
  }
}

/** A field that shows `seed` until the person edits it, so a seed that arrives
 *  late still lands and one they have typed over never comes back. `start` is
 *  an answer already in hand, which counts as typed. */
function useSeededField(seed: string, start: string | null) {
  const [edited, setEdited] = useState<string | null>(start);
  return [edited ?? seed, setEdited, edited] as const;
}

/** A stored E.164 number as the form shows it. Only a US number loses its +1
 *  to be formatted; any other keeps its +, or it would be read back as a US
 *  number and saved with the wrong country code. */
function savedPhone(stored: string | null | undefined): string {
  return formatPhoneAsTyped((stored ?? "").replace(/^\+1(?=\d{10}$)/, ""));
}

type Interest = HackathonServiceInterest;
/** The application as saved, which an edit starts from. */
export type SavedRegistration = HackathonContentServiceParticipant;

/** What the fields hold when an edit opens: the saved application, blanks
 *  included, so a seed never fills in what they left empty. */
function startFromRecord(record: SavedRegistration) {
  return {
    firstName: record.firstName ?? "",
    lastName: record.lastName ?? "",
    phone: savedPhone(record.phone),
    age: record.age != null ? String(record.age) : "",
    gender: record.gender ?? "",
    pronouns: record.pronouns ?? "",
    race: record.race ?? "",
    underrepresented: !!record.underrepresented,
    school: record.school ?? "",
    major: record.major ?? "",
    graduationYear:
      record.graduationYear != null ? String(record.graduationYear) : "",
    levelOfStudy: record.levelOfStudy ?? "",
    country: record.country ?? "",
    firstGeneration: !!record.firstGeneration,
    hackathonsAttended:
      record.hackathonsAttended != null
        ? String(record.hackathonsAttended)
        : "",
    resumeUrl: record.resumeUrl ?? "",
    linkedinUrl: record.linkedinUrl ?? "",
    githubUrl: record.githubUrl ?? "",
    whyAttend: record.whyAttend ?? "",
    isGtStudent: yesNo(record.isGtStudent),
    isDsgtMember: yesNo(record.isDsgtMember),
    attendedHacklyticsBefore: yesNo(record.attendedHacklyticsBefore),
    usCitizen: record.usCitizen ?? "",
    travelReimbursement: yesNo(record.travelReimbursement),
    travelFromCity: record.travelFromCity ?? "",
    travelFromState: record.travelFromState ?? "",
    travelFromCountry: record.travelFromCountry ?? "",
    travelDistance: record.travelDistance ?? "",
    travelMethod: record.travelMethod ?? "",
    techJourney: record.techJourney ?? "",
    helpfulFeedback: record.helpfulFeedback ?? "",
    trackInterest: record.trackInterest ?? "",
    dreamBuild: record.dreamBuild ?? "",
    referralSource: record.referralSource ?? "",
    anythingElse: record.anythingElse ?? "",
    favoriteFlower: record.favoriteFlower ?? "",
    favoriteSnack: record.favoriteSnack ?? "",
    excitement: record.excitement != null ? String(record.excitement) : "",
    ramadanFasting: record.ramadanFasting ?? "",
    shirtSize: (record.shirtSize ?? "") as ShirtSize | "",
    dietary: record.dietaryRestrictions ?? [],
    emergencyContact: record.emergencyContact ?? "",
    emergencyPhone: savedPhone(record.emergencyPhone),
    needsHardware: !!record.needsHardware,
    mlhInformationalEmails: !!record.mlhInformationalEmails,
  };
}

/** What the fields hold when a new registration opens. A saved answer beats a
 *  seed; a blank one leaves the seed showing, so a seeded field is null then. */
function startFromDraft(saved: Record<string, unknown>) {
  const text = (key: string) => {
    const value = saved[key];
    return typeof value === "string" ? value : "";
  };
  return {
    firstName: text("firstName") || null,
    lastName: text("lastName") || null,
    phone: text("phone"),
    age: text("age"),
    gender: "",
    pronouns: text("pronouns"),
    race: "",
    underrepresented: saved.underrepresented === true,
    school: text("school") || null,
    major: text("major"),
    graduationYear: text("graduationYear") || null,
    levelOfStudy: LEVELS_OF_STUDY.find((l) => l === saved.levelOfStudy) ?? "",
    country: text("country") || null,
    firstGeneration: saved.firstGeneration === true,
    hackathonsAttended: text("hackathonsAttended"),
    resumeUrl: text("resumeUrl"),
    linkedinUrl: text("linkedinUrl"),
    githubUrl: text("githubUrl"),
    whyAttend: text("whyAttend"),
    isGtStudent: text("isGtStudent"),
    isDsgtMember: text("isDsgtMember"),
    attendedHacklyticsBefore: text("attendedHacklyticsBefore"),
    // Citizenship and fasting are sensitive, so they are not kept in the draft.
    usCitizen: "",
    travelReimbursement: text("travelReimbursement"),
    travelFromCity: text("travelFromCity"),
    travelFromState: text("travelFromState"),
    travelFromCountry: text("travelFromCountry"),
    travelDistance: text("travelDistance"),
    travelMethod: text("travelMethod"),
    techJourney: text("techJourney"),
    helpfulFeedback: text("helpfulFeedback"),
    trackInterest: text("trackInterest"),
    dreamBuild: text("dreamBuild"),
    referralSource: text("referralSource"),
    anythingElse: text("anythingElse"),
    favoriteFlower: text("favoriteFlower"),
    favoriteSnack: text("favoriteSnack"),
    excitement: text("excitement"),
    ramadanFasting: "",
    shirtSize: (SHIRT_SIZES.find((s) => s === saved.shirtSize) ?? "") as
      ShirtSize | "",
    dietary: Array.isArray(saved.dietary)
      ? saved.dietary.filter((d): d is string => typeof d === "string")
      : [],
    emergencyContact: "",
    emergencyPhone: "",
    needsHardware: saved.needsHardware === true,
    mlhInformationalEmails: false,
  };
}

type RegistrationFormProps = {
  hackathonId: string;
  hackathonName: string;
  /** When the event runs. The fasting question is asked only if it overlaps Ramadan. */
  startDate: DateLike;
  endDate: DateLike;
  /** The hackathon's tracks, offered as the track-interest choices. */
  tracks?: readonly string[] | null;
  /** What they told the interest list, offered only where it fits this form. */
  interest?: Interest | null;
  saved?: SavedRegistration;
  onRegistered: () => void;
  onUpdated: () => void;
  onCancel: () => void;
};

/** The registration form, loaded only once someone opens it. Given `saved` it
 *  edits that application; without, it is a new registration that picks up the
 *  draft kept on the server, or on this browser if that is newer. */
export function RegistrationForm(props: RegistrationFormProps) {
  const editing = props.saved !== undefined;
  const { data: session } = useSession();
  // Per account too, so someone else signing in on this browser never gets
  // these answers back. The first account seen is kept: a session being read
  // again is briefly empty.
  const userId = session?.user?.id;
  const [draftKey, setDraftKey] = useState("");
  if (!draftKey && userId) {
    setDraftKey(`reg-draft:${props.hackathonId}:${userId}`);
  }
  // Once the form is up it is never swapped out, which would lose what was
  // typed and not kept in a draft.
  const [opened, setOpened] = useState(false);
  const [useLocal, setUseLocal] = useState(false);
  // The form reads its draft once, as it opens, so it has to be here first. A
  // failed read offers to read again: a blank form, or an older copy on this
  // browser, could be saved over the draft on the server.
  // Dropped once unmounted and never refetched while open, so reopening asks the
  // server again and never starts from an older answer than the last save.
  const draft = useQuery(
    HackathonService.method.getMyDraft,
    { hackathonId: props.hackathonId },
    {
      enabled: !editing,
      gcTime: 0,
      staleTime: Infinity,
      retry: false,
    },
  );
  const loading = <p className={body}>Loading…</p>;
  if (!opened && !editing) {
    if (!draftKey || draft.isPending) return loading;
  }
  if (!opened && !editing && draft.isError && !useLocal) {
    return (
      <div className="space-y-4">
        <Alert>We couldn&apos;t load your saved application.</Alert>
        <div className="flex flex-wrap gap-3">
          <button
            type="button"
            onClick={() => void draft.refetch()}
            className={`min-h-11 ${btnPrimary}`}
          >
            Try again
          </button>
          {readLocalDraft(draftKey) && (
            <button
              type="button"
              onClick={() => setUseLocal(true)}
              className={`min-h-11 ${btnSecondary}`}
            >
              Use the copy on this device
            </button>
          )}
          <button
            type="button"
            onClick={props.onCancel}
            className={`min-h-11 ${btnSecondary}`}
          >
            Cancel
          </button>
        </div>
      </div>
    );
  }
  if (!opened) setOpened(true);
  const found = draft.data?.value;
  const serverDraft =
    found?.data && found.updatedAt
      ? { data: found.data, updatedAt: found.updatedAt }
      : null;
  return (
    <RegistrationFormBody
      {...props}
      draftKey={draftKey}
      serverDraft={serverDraft}
    />
  );
}

function RegistrationFormBody({
  hackathonId,
  hackathonName,
  startDate,
  endDate,
  tracks,
  interest,
  saved,
  draftKey,
  serverDraft,
  onRegistered,
  onUpdated,
  onCancel,
}: RegistrationFormProps & {
  draftKey: string;
  serverDraft: ServerDraft | null;
}) {
  const editing = saved !== undefined;
  const askRamadan = overlapsRamadan(startDate, endDate);
  const [step, setStep] = useState<RegistrationStep>(0);
  const [error, setError] = useState("");
  // Field errors show only after a failed Continue, then follow the values.
  const [attempted, setAttempted] = useState(false);
  const formTop = useRef<HTMLDivElement>(null);

  const { data: session } = useSession();

  // Read once, as the form opens.
  const [start] = useState(() =>
    saved
      ? startFromRecord(saved)
      : startFromDraft(newestDraft(readLocalDraft(draftKey), serverDraft)),
  );

  // The account's name stands in until they type their own. The first one seen is
  // kept: a session being read again is briefly empty.
  const sessionName = session?.user?.name ?? "";
  const [accountName, setAccountName] = useState(sessionName);
  if (!accountName && sessionName) setAccountName(sessionName);
  const [accountFirst = "", ...accountRest] = accountName.trim().split(/\s+/);

  // Step 1: Personal Info
  const [firstName, setFirstName, typedFirstName] = useSeededField(
    accountFirst,
    start.firstName,
  );
  const [lastName, setLastName, typedLastName] = useSeededField(
    accountRest.join(" "),
    start.lastName,
  );
  const [phone, setPhone] = useState(start.phone);
  const [age, setAge] = useState(start.age);
  const [gender, setGender] = useState(start.gender);
  const [pronouns, setPronouns] = useState(start.pronouns);
  const [race, setRace] = useState(start.race);
  const [underrepresented, setUnderrepresented] = useState(
    start.underrepresented,
  );
  const [usCitizen, setUsCitizen] = useState(start.usCitizen);

  // Step 2: Academic
  // 12k schools / ~450KB, so it loads on the academic step rather than in the
  // bundle. A failed fetch leaves the short list, which still works.
  const schoolOptions = useSchoolOptions(step === 1);
  // What they told the interest list, offered only where it fits this form:
  // a school that is in the list, a graduation year that is in range.
  const interestSchool = interest?.school?.trim().toLowerCase();
  const seedSchool = useMemo(
    () =>
      interestSchool
        ? (schoolOptions.find((s) => s.toLowerCase() === interestSchool) ?? "")
        : "",
    [interestSchool, schoolOptions],
  );
  const interestYear = interest?.graduationYear;
  const seedYear =
    interestYear &&
    interestYear >= MIN_GRAD_YEAR &&
    interestYear <= MAX_GRAD_YEAR
      ? String(interestYear)
      : "";
  const [school, setSchool, typedSchool] = useSeededField(
    seedSchool,
    start.school,
  );
  const [major, setMajor] = useState(start.major);
  const [graduationYear, setGraduationYear, typedYear] = useSeededField(
    seedYear,
    start.graduationYear,
  );
  const [levelOfStudy, setLevelOfStudy] = useState(start.levelOfStudy);
  const [country, setCountry, typedCountry] = useSeededField(
    interest?.country?.trim() || "United States",
    start.country,
  );
  const [firstGeneration, setFirstGeneration] = useState(start.firstGeneration);
  const [isGtStudent, setIsGtStudent] = useState(start.isGtStudent);
  const [isDsgtMember, setIsDsgtMember] = useState(start.isDsgtMember);

  // Step 3: Experience
  const [hackathonsAttended, setHackathonsAttended] = useState(
    start.hackathonsAttended,
  );
  const [resumeUrl, setResumeUrl] = useState(start.resumeUrl);
  // A resume is required: the upload above the link field, or the link.
  const { data: resumeOnFile } = useQuery(ResumeService.method.me);
  const [linkedinUrl, setLinkedinUrl] = useState(start.linkedinUrl);
  const [githubUrl, setGithubUrl] = useState(start.githubUrl);
  const [whyAttend, setWhyAttend] = useState(start.whyAttend);
  const [attendedHacklyticsBefore, setAttendedHacklyticsBefore] = useState(
    start.attendedHacklyticsBefore,
  );
  const [techJourney, setTechJourney] = useState(start.techJourney);
  const [helpfulFeedback, setHelpfulFeedback] = useState(start.helpfulFeedback);
  const [trackInterest, setTrackInterest] = useState(start.trackInterest);
  const [dreamBuild, setDreamBuild] = useState(start.dreamBuild);
  const [referralSource, setReferralSource] = useState(start.referralSource);
  const [anythingElse, setAnythingElse] = useState(start.anythingElse);

  // Step 4: Logistics
  const [shirtSize, setShirtSize] = useState<ShirtSize | "">(start.shirtSize);
  const [dietary, setDietary] = useState<string[]>(
    () => splitDietary(start.dietary).chips,
  );
  const [dietaryOther, setDietaryOther] = useState(
    () => splitDietary(start.dietary).other,
  );
  const [ramadanFasting, setRamadanFasting] = useState(start.ramadanFasting);
  const [travelReimbursement, setTravelReimbursement] = useState(
    start.travelReimbursement,
  );
  const [travelFromCity, setTravelFromCity] = useState(start.travelFromCity);
  const [travelFromState, setTravelFromState] = useState(start.travelFromState);
  const [travelFromCountry, setTravelFromCountry] = useState(
    start.travelFromCountry,
  );
  const [travelDistance, setTravelDistance] = useState(start.travelDistance);
  const [travelMethod, setTravelMethod] = useState(start.travelMethod);
  const [emergencyContact, setEmergencyContact] = useState(
    start.emergencyContact,
  );
  const [emergencyPhone, setEmergencyPhone] = useState(start.emergencyPhone);
  const [needsHardware, setNeedsHardware] = useState(start.needsHardware);

  // Step 5: Just for fun
  const [favoriteFlower, setFavoriteFlower] = useState(start.favoriteFlower);
  const [favoriteSnack, setFavoriteSnack] = useState(start.favoriteSnack);
  const [excitement, setExcitement] = useState(start.excitement);
  const [agreeToCoC, setAgreeToCoC] = useState(false);
  const [mlhCodeOfConduct, setMlhCodeOfConduct] = useState(false);
  const [mlhDataSharing, setMlhDataSharing] = useState(false);
  const [mlhInformationalEmails, setMlhInformationalEmails] = useState(
    start.mlhInformationalEmails,
  );

  // Leaving the page unmounts this one, so the answers are kept as they change.
  // The consents are left out on purpose: they are ticked fresh at submit.
  // So are phone, age, gender, race and the emergency contact: this portal is used on
  // shared and borrowed laptops, and sensitive personal details should not
  // sit in localStorage in clear text.
  const kept = {
    firstName,
    lastName,
    pronouns,
    underrepresented,
    school,
    major,
    graduationYear,
    levelOfStudy,
    country,
    firstGeneration,
    hackathonsAttended,
    resumeUrl,
    linkedinUrl,
    githubUrl,
    whyAttend,
    isGtStudent,
    isDsgtMember,
    attendedHacklyticsBefore,
    travelReimbursement,
    travelFromCity,
    travelFromState,
    travelFromCountry,
    travelDistance,
    travelMethod,
    techJourney,
    helpfulFeedback,
    trackInterest,
    dreamBuild,
    referralSource,
    anythingElse,
    favoriteFlower,
    favoriteSnack,
    excitement,
    shirtSize,
    dietary,
    needsHardware,
  };
  const draft = JSON.stringify(kept);

  // Nothing is kept until the person changes something: opening the form, or a
  // seed arriving late, must not stamp a copy newer than the one saved.
  const typed = JSON.stringify({
    ...kept,
    firstName: typedFirstName,
    lastName: typedLastName,
    school: typedSchool,
    graduationYear: typedYear,
    country: typedCountry,
  });
  const [opened] = useState(typed);
  const [changed, setChanged] = useState(false);
  if (!changed && typed !== opened) setChanged(true);

  useEffect(() => {
    // An edit starts from the saved application, so it must not overwrite the
    // draft kept for a first submission.
    if (editing || !changed) return;
    writeLocalDraft(draftKey, draft);
  }, [editing, changed, draftKey, draft]);

  // The form stands in for the overview, but the header and tabs are still
  // above it, so bring it into view on open and the new step's heading on
  // every step change.
  useEffect(() => {
    formTop.current?.scrollIntoView({ block: "start" });
  }, [step]);

  // The hackathon's tracks, plus a way out for anyone who has not picked.
  const trackOptions = useMemo(() => {
    const named = (tracks ?? []).filter(
      (t) => t.trim() && t.trim().toUpperCase() !== "NONE",
    );
    return named.length > 0 ? [...named, NOT_SURE] : [];
  }, [tracks]);

  const queryClient = useQueryClient();
  const registerMutation = useMutation(HackathonService.method.register, {
    onSuccess: () => {
      clearLocalDraft(draftKey);
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonService.method.myRegistrations,
          cardinality: undefined,
        }),
      });
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonService.method.list,
          cardinality: undefined,
        }),
      });
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonService.method.getById,
          input: { id: hackathonId },
          cardinality: undefined,
        }),
      });
      onRegistered();
    },
    onError: (e) => setError(errorText(e)),
  });

  const updateMutation = useMutation(
    HackathonService.method.updateMyRegistration,
    {
      onSuccess: () => {
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonService.method.myRegistrations,
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: HackathonContentService.method.myParticipantRecord,
            input: { hackathonId },
            cardinality: undefined,
          }),
        });
        onUpdated();
      },
      onError: (e) => setError(errorText(e)),
    },
  );

  // Kept on the server a moment after the last change, so an application left
  // half done follows the person to another device and can be reminded about.
  // Stops once the application is on its way: the server drops the draft then.
  const { status: draftStatus, flush: flushDraft } = useDraftSave({
    hackathonId,
    answersKey: draft,
    enabled:
      !editing &&
      changed &&
      !registerMutation.isPending &&
      !registerMutation.isSuccess,
  });

  // Every field that fails on a step, in form order, as [field, message].
  function stepProblems(s: RegistrationStep): [string, string][] {
    const problems: [string, string][] = [];
    const need = (field: string, failed: boolean, message: string) => {
      if (failed) problems.push([field, message]);
    };
    if (s === 0) {
      need("firstName", !firstName.trim(), "First name is required.");
      need("lastName", !lastName.trim(), "Last name is required.");
      need(
        "firstName",
        firstName.trim().length > 100,
        "First name must be 100 characters or fewer.",
      );
      need(
        "lastName",
        lastName.trim().length > 100,
        "Last name must be 100 characters or fewer.",
      );
      need(
        "phone",
        // "+1" and too few digits still adds up to ten.
        phoneDigits(phone).length < 10 ||
          /^\+1\d{0,9}$/.test(normalizePhone(phone)),
        phone.trim()
          ? "Please enter a complete phone number."
          : "Phone number is required.",
      );
      need(
        "phone",
        normalizePhone(phone).length > 30,
        "Phone number is too long.",
      );
      need(
        "age",
        !age || parseInt(age) < 18 || parseInt(age) > 120,
        parseInt(age) < 18
          ? "You must be 18 or older."
          : "Please enter a valid age.",
      );
      need("usCitizen", !usCitizen, "Tell us if you are a U.S. citizen.");
    } else if (s === 1) {
      need("school", !school.trim(), "School / university is required.");
      need(
        "school",
        school.trim().length > 300,
        "School / university must be 300 characters or fewer.",
      );
      need("major", !major.trim(), "Major / field of study is required.");
      need(
        "major",
        major.trim().length > 300,
        "Major / field of study must be 300 characters or fewer.",
      );
      need(
        "graduationYear",
        !graduationYear ||
          parseInt(graduationYear) < MIN_GRAD_YEAR ||
          parseInt(graduationYear) > MAX_GRAD_YEAR,
        "Please enter a valid graduation year.",
      );
      need("levelOfStudy", !levelOfStudy, "Level of study is required.");
      need("country", !country.trim(), "Country is required.");
      need(
        "country",
        country.trim().length > 100,
        "Country must be 100 characters or fewer.",
      );
      need(
        "isGtStudent",
        !isGtStudent,
        "Tell us if you are a student at Georgia Tech.",
      );
      need(
        "isDsgtMember",
        !isDsgtMember,
        "Tell us if you are a member of Data Science @ Georgia Tech.",
      );
    } else if (s === 2) {
      need(
        "attendedHacklyticsBefore",
        !attendedHacklyticsBefore,
        "Tell us if you have been to Hacklytics before.",
      );
      need(
        "whyAttend",
        !whyAttend.trim(),
        "Please tell us what you hope to learn or gain.",
      );
      need(
        "techJourney",
        !techJourney.trim(),
        "Please tell us about your journey in tech.",
      );
      need(
        "helpfulFeedback",
        !helpfulFeedback.trim(),
        "Please tell us about the most helpful feedback you've gotten.",
      );
      need(
        "trackInterest",
        !trackInterest.trim(),
        "Pick the track you are most interested in.",
      );
      need(
        "dreamBuild",
        !dreamBuild.trim(),
        "Please tell us what you would build.",
      );
      need(
        "referralSource",
        !referralSource,
        "Tell us how you heard about us.",
      );
      need(
        "resume",
        !resumeOnFile?.file && !resumeUrl.trim(),
        "Upload your resume or paste a link to it.",
      );
      need(
        "resumeUrl",
        badLink(resumeUrl),
        "Check your resume link. It is not a valid web address.",
      );
      need(
        "linkedinUrl",
        badLink(linkedinUrl),
        "Check your LinkedIn link. It is not a valid web address.",
      );
      need(
        "githubUrl",
        badLink(githubUrl),
        "Check your GitHub link. It is not a valid web address.",
      );
      const attended = Number(hackathonsAttended);
      need(
        "hackathonsAttended",
        !Number.isInteger(attended) || attended < 0 || attended > 100,
        "Hackathons attended must be a whole number from 0 to 100.",
      );
    } else if (s === 3) {
      need(
        "emergencyContact",
        emergencyContact.trim().length > 200,
        "Emergency contact must be 200 characters or fewer.",
      );
      need(
        "emergencyPhone",
        normalizePhone(emergencyPhone).length > 20,
        "Emergency phone is too long.",
      );
      need(
        "dietaryOther",
        dietary.includes(DIETARY_OTHER) && !dietaryOther.trim(),
        "Tell us your dietary restriction.",
      );
      need(
        "ramadanFasting",
        askRamadan && !ramadanFasting,
        "Tell us if you will be fasting during the event.",
      );
      need(
        "travelReimbursement",
        !travelReimbursement,
        "Tell us if you will request travel reimbursement.",
      );
      need("travelFromCity", !travelFromCity.trim(), "City is required.");
      need(
        "travelFromCountry",
        !travelFromCountry.trim(),
        "The country you are coming from is required.",
      );
      need(
        "travelDistance",
        !travelDistance,
        "Tell us how far you will travel.",
      );
      need("travelMethod", !travelMethod, "Tell us how you will get here.");
    } else if (s === 4) {
      need("excitement", !excitement, "Tell us how excited you are.");
      // Already agreed to when the application was sent, so not asked again.
      if (!editing) {
        need(
          "agreeToCoC",
          !agreeToCoC,
          "You must agree to the Code of Conduct.",
        );
        need(
          "mlhCodeOfConduct",
          !mlhCodeOfConduct,
          "You must agree to the MLH Code of Conduct.",
        );
        need(
          "mlhDataSharing",
          !mlhDataSharing,
          "You must agree to the MLH Data Sharing provision.",
        );
      }
    }
    return problems;
  }
  const fieldErrors: Record<string, string> = attempted
    ? Object.fromEntries(stepProblems(step))
    : {};

  function validateStep(s: RegistrationStep): boolean {
    const problems = stepProblems(s);
    // A field that prints its own message is not repeated in the alert, which
    // then only points at it. A step other than the one on screen has no
    // field to point at, so its messages stay in the alert.
    const unmarked = problems
      .filter(([field]) => s !== step || !INLINE_ERROR_FIELDS.has(field))
      .map(([, message]) => message);
    setError(
      unmarked.length
        ? unmarked.join(" ")
        : problems.length === 1
          ? "Fix the field marked above."
          : problems.length
            ? "Fix the fields marked above."
            : "",
    );
    setAttempted(problems.length > 0);
    return problems.length === 0;
  }

  function handleNext() {
    if (!validateStep(step)) return;
    flushDraft();
    setStep((s) => Math.min(s + 1, LAST_STEP) as RegistrationStep);
  }

  function handleBack() {
    flushDraft();
    setError("");
    setAttempted(false);
    setStep((s) => Math.max(s - 1, 0) as RegistrationStep);
  }

  function handleSubmit() {
    // Every step: the last one is reachable by Back-then-Next.
    for (const s of [0, 1, 2, 3, 4] as const) {
      if (!validateStep(s)) {
        if (s !== step) setStep(s);
        return;
      }
    }
    setError("");
    const answers = {
      hackathonId,
      firstName: firstName.trim(),
      lastName: lastName.trim(),
      phone: normalizePhone(phone),
      age: parseInt(age),
      gender: gender || undefined,
      school: school.trim(),
      major: major.trim(),
      graduationYear: parseInt(graduationYear),
      levelOfStudy: levelOfStudy as LevelOfStudy,
      country: country.trim(),
      hackathonsAttended: hackathonsAttended
        ? Number(hackathonsAttended)
        : undefined,
      resumeUrl: withScheme(resumeUrl) || undefined,
      linkedinUrl: withScheme(linkedinUrl) || undefined,
      githubUrl: withScheme(githubUrl) || undefined,
      whyAttend: whyAttend.trim(),
      isGtStudent: isGtStudent === "Yes",
      isDsgtMember: isDsgtMember === "Yes",
      attendedHacklyticsBefore: attendedHacklyticsBefore === "Yes",
      usCitizen: usCitizen as "Yes" | "No" | "Prefer not to say",
      travelReimbursement: travelReimbursement === "Yes",
      travelFromCity: travelFromCity.trim(),
      travelFromState: travelFromState.trim() || undefined,
      travelFromCountry: travelFromCountry.trim(),
      travelDistance: travelDistance as (typeof TRAVEL_DISTANCES)[number],
      travelMethod: travelMethod as (typeof TRAVEL_METHODS)[number],
      techJourney: techJourney.trim(),
      helpfulFeedback: helpfulFeedback.trim(),
      trackInterest: trackInterest.trim(),
      dreamBuild: dreamBuild.trim(),
      referralSource: referralSource as (typeof REFERRAL_SOURCES)[number],
      anythingElse: anythingElse.trim() || undefined,
      ramadanFasting: askRamadan
        ? (ramadanFasting as "Yes" | "No" | "Prefer not to say")
        : undefined,
      favoriteFlower: favoriteFlower.trim() || undefined,
      favoriteSnack: favoriteSnack.trim() || undefined,
      excitement: parseInt(excitement),
      shirtSize: shirtSize || undefined,
      dietaryRestrictions: dietary.length
        ? dietary.map((d) =>
            d === DIETARY_OTHER
              ? `${DIETARY_OTHER_PREFIX}${dietaryOther.trim()}`
              : d,
          )
        : undefined,
      emergencyContact: emergencyContact.trim() || undefined,
      emergencyPhone: normalizePhone(emergencyPhone) || undefined,
      needsHardware,
      mlhInformationalEmails,
      pronouns: pronouns.trim() || undefined,
      race: race.trim() || undefined,
      underrepresented,
      firstGeneration,
    };
    if (editing) {
      updateMutation.mutate(answers);
      return;
    }
    registerMutation.mutate({
      ...answers,
      agreeToCodeOfConduct: agreeToCoC,
      mlhCodeOfConduct,
      mlhDataSharing,
    });
  }

  return (
    <section>
      <div ref={formTop} className="scroll-mt-6">
        <h2 className={`mb-6 ${sectionTitle}`}>
          {editing ? "Edit application" : "Register"}
        </h2>
        <StepProgress steps={REGISTRATION_STEPS} current={step} />

        {/* Step 1: Personal Info */}
        {step === 0 && (
          <StepContainer title="Personal information">
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="First name"
                required
                value={firstName}
                onChange={(e) => setFirstName(e.target.value)}
                error={fieldErrors.firstName}
                maxLength={100}
                placeholder="John"
              />
              <FormInput
                label="Last name"
                required
                value={lastName}
                onChange={(e) => setLastName(e.target.value)}
                error={fieldErrors.lastName}
                maxLength={100}
                placeholder="Doe"
              />
            </div>
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="Phone number"
                required
                type="tel"
                autoComplete="tel"
                value={phone}
                onChange={(e) => setPhone(formatPhoneAsTyped(e.target.value))}
                error={fieldErrors.phone}
                placeholder="(555) 123-4567"
              />
              <FormInput
                label="Age"
                required
                type="number"
                value={age}
                onChange={(e) => setAge(e.target.value)}
                error={fieldErrors.age}
                placeholder="21"
                min={18}
                max={120}
              />
            </div>
            <FormChipSelect
              label="Gender"
              options={[...GENDERS]}
              value={gender}
              onChange={setGender}
              allowDeselect
            />
            <div className="mt-5 grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="Pronouns"
                value={pronouns}
                onChange={(e) => setPronouns(e.target.value)}
                maxLength={50}
                placeholder="they/them"
              />
              <FormInput
                label="Race / ethnicity"
                value={race}
                onChange={(e) => setRace(e.target.value)}
                maxLength={100}
                placeholder="e.g. Asian, Hispanic, White, etc."
              />
            </div>
            <div className="mt-5">
              <FormChipSelect
                label="Are you a U.S. citizen?"
                required
                options={YES_NO_PREFER}
                value={usCitizen}
                onChange={setUsCitizen}
              />
            </div>
            <div className="pt-4">
              <label className={checkboxRow}>
                <input
                  type="checkbox"
                  checked={underrepresented}
                  onChange={(e) => setUnderrepresented(e.target.checked)}
                  className={checkboxClass}
                />
                <span className={checkboxText}>
                  I consider myself part of an underrepresented group in
                  technology.
                </span>
              </label>
            </div>
          </StepContainer>
        )}

        {/* Step 2: Academic Info */}
        {step === 1 && (
          <StepContainer title="Academic information">
            <SearchableSelect
              label="School / university"
              required
              value={school}
              onChange={setSchool}
              options={schoolOptions}
              placeholder="Start typing to search schools…"
              hint="Not listed? Type it in."
            />
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <SearchableSelect
                label="Major / field of study"
                required
                value={major}
                onChange={setMajor}
                options={MAJORS}
                placeholder="Start typing to search majors…"
              />
              <FormInput
                label="Graduation year"
                required
                type="number"
                value={graduationYear}
                onChange={(e) => setGraduationYear(e.target.value)}
                error={fieldErrors.graduationYear}
                placeholder={String(CURRENT_YEAR)}
                min={MIN_GRAD_YEAR}
                max={MAX_GRAD_YEAR}
              />
            </div>
            <FormChipSelect
              label="Level of study"
              required
              options={[...LEVELS_OF_STUDY]}
              value={levelOfStudy}
              onChange={setLevelOfStudy}
            />
            <FormInput
              label="Country"
              required
              value={country}
              onChange={(e) => setCountry(e.target.value)}
              error={fieldErrors.country}
              maxLength={100}
              placeholder="United States"
            />
            <FormChipSelect
              label="Are you a student at Georgia Tech?"
              required
              options={YES_NO}
              value={isGtStudent}
              onChange={setIsGtStudent}
            />
            <FormChipSelect
              label="Are you a member of Data Science @ Georgia Tech?"
              required
              options={YES_NO}
              value={isDsgtMember}
              onChange={setIsDsgtMember}
            />
            <div className="pt-4">
              <label className={checkboxRow}>
                <input
                  type="checkbox"
                  checked={firstGeneration}
                  onChange={(e) => setFirstGeneration(e.target.checked)}
                  className={checkboxClass}
                />
                <span className={checkboxText}>
                  I am a first-generation college student.
                </span>
              </label>
            </div>
          </StepContainer>
        )}

        {/* Step 3: Experience */}
        {step === 2 && (
          <StepContainer title="Experience and links">
            <FormInput
              label="How many hackathons have you attended?"
              type="number"
              value={hackathonsAttended}
              onChange={(e) => setHackathonsAttended(e.target.value)}
              placeholder="0"
              error={fieldErrors.hackathonsAttended}
              min={0}
              max={100}
            />
            <FormChipSelect
              label={`Have you been to Hacklytics before?`}
              required
              options={YES_NO}
              value={attendedHacklyticsBefore}
              onChange={setAttendedHacklyticsBefore}
            />
            <FormTextarea
              label="What do you hope to learn or gain from Hacklytics?"
              required
              value={whyAttend}
              onChange={(e) => setWhyAttend(e.target.value)}
              error={fieldErrors.whyAttend}
              maxLength={2000}
              rows={4}
            />
            <FormTextarea
              label="Tell us about your journey in tech. Is this your first hackathon? Have you coded before?"
              required
              value={techJourney}
              onChange={(e) => setTechJourney(e.target.value)}
              error={fieldErrors.techJourney}
              maxLength={2000}
              rows={4}
            />
            <FormTextarea
              label="What's the most helpful feedback you've ever gotten about yourself, and how does it shape you today?"
              required
              value={helpfulFeedback}
              onChange={(e) => setHelpfulFeedback(e.target.value)}
              error={fieldErrors.helpfulFeedback}
              maxLength={2000}
              rows={4}
            />
            {trackOptions.length > 0 ? (
              <div>
                <FormChipSelect
                  label="Which track are you most interested in?"
                  required
                  options={trackOptions}
                  value={trackInterest}
                  onChange={setTrackInterest}
                />
                <p className={fieldHint}>
                  Tracks aren&apos;t final yet and may change.
                </p>
              </div>
            ) : (
              <div>
                <FormInput
                  label="Which track are you most interested in?"
                  required
                  value={trackInterest}
                  onChange={(e) => setTrackInterest(e.target.value)}
                  maxLength={100}
                />
                <p className={fieldHint}>
                  Tracks aren&apos;t final yet and may change.
                </p>
              </div>
            )}
            <FormTextarea
              label="If you could build any app, website or tool, what problem would it solve?"
              required
              value={dreamBuild}
              onChange={(e) => setDreamBuild(e.target.value)}
              error={fieldErrors.dreamBuild}
              maxLength={2000}
              rows={4}
            />
            <FormChipSelect
              label="How did you hear about us?"
              required
              options={[...REFERRAL_SOURCES]}
              value={referralSource}
              onChange={setReferralSource}
            />
            <FormTextarea
              label="Anything else you'd like us to know?"
              value={anythingElse}
              onChange={(e) => setAnythingElse(e.target.value)}
              maxLength={2000}
              rows={3}
            />
            <ResumeSection />
            <FormInput
              label="Or a resume link (one is required)"
              type="url"
              value={resumeUrl}
              onChange={(e) => setResumeUrl(e.target.value)}
              error={fieldErrors.resumeUrl}
              placeholder="https://…"
            />
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="LinkedIn"
                type="url"
                value={linkedinUrl}
                onChange={(e) => setLinkedinUrl(e.target.value)}
                error={fieldErrors.linkedinUrl}
                placeholder="https://linkedin.com/in/…"
              />
              <FormInput
                label="GitHub"
                type="url"
                value={githubUrl}
                onChange={(e) => setGithubUrl(e.target.value)}
                error={fieldErrors.githubUrl}
                placeholder="https://github.com/…"
              />
            </div>
          </StepContainer>
        )}

        {/* Step 4: Logistics */}
        {step === 3 && (
          <StepContainer title="Logistics">
            <FormChipSelect
              label="T-shirt size"
              options={[...SHIRT_SIZES]}
              value={shirtSize}
              onChange={(v) => setShirtSize(v as ShirtSize | "")}
            />
            <FormMultiChipSelect
              label="Dietary restrictions"
              options={[...DIETARY_OPTIONS]}
              selected={dietary}
              onChange={setDietary}
              noneOption="None"
            />
            {dietary.includes(DIETARY_OTHER) && (
              <FormInput
                label="Your dietary restriction"
                required
                value={dietaryOther}
                onChange={(e) => setDietaryOther(e.target.value)}
                error={fieldErrors.dietaryOther}
                maxLength={80}
                placeholder="e.g. no shellfish"
              />
            )}
            {askRamadan && (
              <FormChipSelect
                label={`${hackathonName} falls during Ramadan. Will you be fasting? Used to plan suhoor and iftar.`}
                required
                options={YES_NO_PREFER}
                value={ramadanFasting}
                onChange={setRamadanFasting}
              />
            )}
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="Emergency contact"
                value={emergencyContact}
                onChange={(e) => setEmergencyContact(e.target.value)}
                maxLength={200}
                placeholder="Full name"
              />
              <FormInput
                label="Emergency phone"
                type="tel"
                autoComplete="tel"
                value={emergencyPhone}
                onChange={(e) =>
                  setEmergencyPhone(formatPhoneAsTyped(e.target.value))
                }
                error={fieldErrors.emergencyPhone}
                placeholder="(555) 123-4567"
              />
            </div>
            <div className="pt-4">
              <label className={checkboxRow}>
                <input
                  type="checkbox"
                  checked={needsHardware}
                  onChange={(e) => setNeedsHardware(e.target.checked)}
                  className={checkboxClass}
                />
                <span className={checkboxText}>
                  I require hardware provided by the hackathon to participate
                  (e.g., laptop).
                </span>
              </label>
            </div>
            <FormChipSelect
              label={`${hackathonName} is fully in person. Will you request travel reimbursement?`}
              required
              options={YES_NO}
              value={travelReimbursement}
              onChange={setTravelReimbursement}
            />
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-3">
              <FormInput
                label="Where are you coming from? City"
                required
                value={travelFromCity}
                onChange={(e) => setTravelFromCity(e.target.value)}
                error={fieldErrors.travelFromCity}
                maxLength={100}
              />
              <FormInput
                label="State / province"
                value={travelFromState}
                onChange={(e) => setTravelFromState(e.target.value)}
                maxLength={100}
              />
              <FormInput
                label="Country"
                required
                value={travelFromCountry}
                onChange={(e) => setTravelFromCountry(e.target.value)}
                error={fieldErrors.travelFromCountry}
                maxLength={100}
              />
            </div>
            <FormChipSelect
              label="How far will you travel?"
              required
              options={[...TRAVEL_DISTANCES]}
              value={travelDistance}
              onChange={setTravelDistance}
            />
            <FormChipSelect
              label="How will you get here?"
              required
              options={[...TRAVEL_METHODS]}
              value={travelMethod}
              onChange={setTravelMethod}
            />
          </StepContainer>
        )}

        {/* Step 5: Just for fun, then the consents, so they come last. */}
        {step === 4 && (
          <StepContainer title="Just for fun">
            <FormInput
              label="What's your favorite flower?"
              value={favoriteFlower}
              onChange={(e) => setFavoriteFlower(e.target.value)}
              maxLength={60}
            />
            <FormInput
              label="What's your favorite hackathon snack?"
              value={favoriteSnack}
              onChange={(e) => setFavoriteSnack(e.target.value)}
              maxLength={60}
            />
            <div>
              <FormChipSelect
                label={`How excited are you for ${hackathonName}?`}
                required
                options={EXCITEMENT_OPTIONS}
                value={excitement}
                onChange={setExcitement}
              />
              <p className={fieldHint}>1 = a little, 10 = can&apos;t wait</p>
            </div>
            {/* Agreed to when the application was sent; not asked again. */}
            {!editing && (
              <>
                <div className="pt-4">
                  <label className={checkboxRow}>
                    <input
                      type="checkbox"
                      checked={agreeToCoC}
                      onChange={(e) => setAgreeToCoC(e.target.checked)}
                      className={checkboxClass}
                    />
                    <span className={checkboxText}>
                      I agree to the{" "}
                      <span className="font-semibold text-[var(--text-primary)]">
                        Code of Conduct
                      </span>{" "}
                      and acknowledge that my information will be used for event
                      organization purposes. *
                    </span>
                  </label>
                </div>
                <div className="pt-2">
                  <label className={checkboxRow}>
                    <input
                      type="checkbox"
                      checked={mlhCodeOfConduct}
                      onChange={(e) => setMlhCodeOfConduct(e.target.checked)}
                      className={checkboxClass}
                    />
                    <span className={checkboxText}>
                      I have read and agree to the{" "}
                      <a
                        href={MLH_CODE_OF_CONDUCT_URL}
                        target="_blank"
                        rel="noopener noreferrer"
                        className={textLink}
                      >
                        MLH Code of Conduct
                      </a>
                      . *
                    </span>
                  </label>
                </div>
                <div className="pt-2">
                  <label className={checkboxRow}>
                    <input
                      type="checkbox"
                      checked={mlhDataSharing}
                      onChange={(e) => setMlhDataSharing(e.target.checked)}
                      className={checkboxClass}
                    />
                    <span className={checkboxText}>
                      I authorize you to share my application/registration
                      information with Major League Hacking for event
                      administration, ranking, and MLH administration in-line
                      with the{" "}
                      <a
                        href={MLH_PRIVACY_URL}
                        target="_blank"
                        rel="noopener noreferrer"
                        className={textLink}
                      >
                        MLH Privacy Policy
                      </a>
                      . I further agree to the terms of both the{" "}
                      <a
                        href={MLH_CONTEST_TERMS_URL}
                        target="_blank"
                        rel="noopener noreferrer"
                        className={textLink}
                      >
                        MLH Contest Terms and Conditions
                      </a>{" "}
                      and the{" "}
                      <a
                        href={MLH_PRIVACY_URL}
                        target="_blank"
                        rel="noopener noreferrer"
                        className={textLink}
                      >
                        MLH Privacy Policy
                      </a>
                      . *
                    </span>
                  </label>
                </div>
              </>
            )}
            <div className="pt-2">
              <label className={checkboxRow}>
                <input
                  type="checkbox"
                  checked={mlhInformationalEmails}
                  onChange={(e) => setMlhInformationalEmails(e.target.checked)}
                  className={checkboxClass}
                />
                <span className={checkboxText}>
                  I authorize MLH to send me occasional emails about relevant
                  events, career opportunities, and community announcements.
                </span>
              </label>
            </div>
          </StepContainer>
        )}

        <FormErrorAlert message={error} />
        <FormNavigation
          step={step}
          totalSteps={REGISTRATION_STEPS.length}
          onBack={handleBack}
          onNext={handleNext}
          onSubmit={handleSubmit}
          onCancel={() => {
            flushDraft();
            onCancel();
          }}
          isSubmitting={registerMutation.isPending || updateMutation.isPending}
          submitLabel={editing ? "Save changes" : undefined}
        />
        {!editing && (
          <p role="status" className={`mt-3 min-h-5 ${meta}`}>
            {DRAFT_STATUS_TEXT[draftStatus]}
          </p>
        )}
      </div>
    </section>
  );
}
