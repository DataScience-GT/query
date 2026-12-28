"use client";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import {
  editionStatus,
  localTimeZone,
  splitList,
  toInputDate,
} from "@/components/admin/hackathons/constants";
import { HACKATHON_STATUSES } from "@/lib/db-constants";
import { errorText } from "@/lib/rpc/errors";
import {
  READ_ONLY_TITLE,
  usePortalContext,
  useReadOnly,
} from "@/lib/use-portal-context";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { Alert } from "@query/ui/Alert";
import {
  btnDanger,
  btnPrimary,
  btnSecondary,
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  object,
  sectionTitle,
} from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";
import { FormTextarea } from "@query/ui/FormTextarea";
import { Skeleton } from "@query/ui/Skeleton";

export function EditHackathonForm({
  hackathonId,
  onClose,
  onSaved,
}: {
  hackathonId: string;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { data: hackathon, isLoading } = useQuery(
    HackathonService.method.getById,
    {
      id: hackathonId,
    },
  );

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [location, setLocation] = useState("");
  const [startDate, setStartDate] = useState("");
  const [endDate, setEndDate] = useState("");
  const [hackingStartTime, setHackingStartTime] = useState("");
  const [regDeadline, setRegDeadline] = useState("");
  const [maxParticipants, setMaxParticipants] = useState("");
  const [theme, setTheme] = useState("");
  const [status, setStatus] = useState("draft");
  // Tracks and challenges decide which judges see which project, so they have
  // to be editable after creation — the setup wizard only wrote them once, at
  // create time, and InfoTab rendered all five of these as blank sections.
  const [tracks, setTracks] = useState("");
  const [challenges, setChallenges] = useState("");
  const [rules, setRules] = useState("");
  const [websiteUrl, setWebsiteUrl] = useState("");
  const [error, setError] = useState("");
  // What the boxes were filled with, so a save sends only what was changed here.
  const [seed, setSeed] = useState<Record<string, string> | null>(null);

  // Seed the form once, during render rather than in an effect, so the empty
  // form never paints.
  if (hackathon && !seed) {
    const values = {
      name: hackathon.name,
      description: hackathon.description || "",
      location: hackathon.location || "",
      startDate: hackathon.startDate ? toInputDate(hackathon.startDate) : "",
      endDate: hackathon.endDate ? toInputDate(hackathon.endDate) : "",
      hackingStartTime: hackathon.hackingStartTime
        ? toInputDate(hackathon.hackingStartTime)
        : "",
      regDeadline: hackathon.registrationDeadline
        ? toInputDate(hackathon.registrationDeadline)
        : "",
      maxParticipants: hackathon.maxParticipants?.toString() || "",
      theme: hackathon.theme || "",
      tracks: (hackathon.tracks ?? []).join(", "),
      challenges: (hackathon.challenges ?? []).join(", "),
      rules: hackathon.rules || "",
      websiteUrl: hackathon.websiteUrl || "",
      status: hackathon.status,
    };
    setName(values.name);
    setDescription(values.description);
    setLocation(values.location);
    setStartDate(values.startDate);
    setEndDate(values.endDate);
    setHackingStartTime(values.hackingStartTime);
    setRegDeadline(values.regDeadline);
    setMaxParticipants(values.maxParticipants);
    setTheme(values.theme);
    setTracks(values.tracks);
    setChallenges(values.challenges);
    setRules(values.rules);
    setWebsiteUrl(values.websiteUrl);
    setStatus(values.status);
    setSeed(values);
  }

  const readOnly = useReadOnly();
  const router = useRouter();
  const queryClient = useQueryClient();
  const { data: portalContext } = usePortalContext();
  // hackathon.delete is super-admin only; other staff would only meet the refusal.
  const canDelete = portalContext?.role === "super_admin";
  const [deleting, setDeleting] = useState(false);
  const [confirmName, setConfirmName] = useState("");
  const updateMutation = useMutation(HackathonService.method.update, {
    onSuccess: () => onSaved(),
    onError: (e) => setError(errorText(e)),
  });
  // A mistyped name and a blocking membership reference both come back as an
  // error here; it shows in the form, so a refusal never reads as "deleted".
  const deleteMutation = useMutation(HackathonService.method.delete, {
    onSuccess: () => {
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: HackathonService.method.listAll,
          cardinality: undefined,
        }),
      });
      onClose();
      router.push("/admin/hackathons");
    },
    onError: (e) => setError(errorText(e)),
  });

  // Escape closes the dialog. The backdrop handles pointers; this covers keyboards.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [onClose]);

  // A start or end date cannot be removed, only changed.
  const startMissing = !!seed?.startDate && !startDate;
  const endMissing = !!seed?.endDate && !endDate;

  function handleSubmit() {
    if (!name.trim()) {
      setError("Name is required.");
      return;
    }
    if (startMissing || endMissing) {
      setError("Dates are required.");
      return;
    }
    setError("");
    const trackList = splitList(tracks);
    const challengeList = splitList(challenges);
    // Sending an untouched box would undo another admin's change to it.
    const changed = (key: string, value: string) => value !== seed?.[key];
    const at = (value: string) =>
      value ? timestampFromDate(new Date(value)) : undefined;
    // "" empties the text fields, and blank dates and lists set the clear flag:
    // undefined means "leave unchanged".
    updateMutation.mutate({
      id: hackathonId,
      ...(changed("name", name) && { name: name.trim() }),
      ...(changed("description", description) && {
        description: description.trim(),
      }),
      ...(changed("location", location) && { location: location.trim() }),
      ...(changed("startDate", startDate) && { startDate: at(startDate) }),
      ...(changed("endDate", endDate) && { endDate: at(endDate) }),
      ...(changed("hackingStartTime", hackingStartTime) && {
        hackingStartTime: at(hackingStartTime),
        clearHackingStartTime: !hackingStartTime,
      }),
      ...(changed("regDeadline", regDeadline) && {
        registrationDeadline: at(regDeadline),
        clearRegistrationDeadline: !regDeadline,
      }),
      ...(changed("maxParticipants", maxParticipants) && {
        maxParticipants: maxParticipants
          ? parseInt(maxParticipants)
          : undefined,
        clearMaxParticipants: !maxParticipants,
      }),
      ...(changed("theme", theme) && { theme: theme.trim() }),
      ...(changed("tracks", tracks) && {
        tracks: trackList ? { items: trackList } : undefined,
        clearTracks: !trackList,
      }),
      ...(changed("challenges", challenges) && {
        challenges: challengeList ? { items: challengeList } : undefined,
        clearChallenges: !challengeList,
      }),
      ...(changed("rules", rules) && {
        rules: rules.trim() || undefined,
        clearRules: !rules.trim(),
      }),
      ...(changed("websiteUrl", websiteUrl) && {
        websiteUrl: websiteUrl.trim() || undefined,
        clearWebsiteUrl: !websiteUrl.trim(),
      }),
      ...(changed("status", status) && { status }),
    });
  }

  if (isLoading || !hackathon) {
    return <Skeleton className="mt-6 h-40 rounded-[var(--radius-md)]" />;
  }

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
      {/* Decorative backdrop. Clicking it closes the modal, but it is not a
          control — keyboard users get Escape instead (see the effect above). */}
      <div
        aria-hidden="true"
        className="absolute inset-0 bg-[var(--bg-primary)]/85"
        onClick={onClose}
      />
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="edit-hackathon-title"
        className="relative z-10 max-h-[90vh] w-full max-w-2xl overflow-y-auto"
      >
        <div className={`${object} p-6`}>
          <div className="mb-6 flex items-baseline justify-between">
            <h3 id="edit-hackathon-title" className={sectionTitle}>
              Edit hackathon
            </h3>
            <button
              type="button"
              onClick={onClose}
              aria-label="Close edit hackathon dialog"
              className="text-[13px] text-[var(--text-subtle)] transition-colors hover:text-[var(--text-primary)]"
            >
              Close
            </button>
          </div>

          <div className="space-y-5">
            <div>
              <label htmlFor="edit-status" className={fieldLabel}>
                Status
              </label>
              <select
                id="edit-status"
                value={status}
                onChange={(e) => setStatus(e.target.value)}
                className={input}
              >
                {HACKATHON_STATUSES.map((s) => (
                  <option key={s} value={s}>
                    {editionStatus(s).label}
                  </option>
                ))}
              </select>
              {status !== "open" && (
                <p className="mt-1.5 text-[13px] text-[var(--warning)]">
                  Participants can only register while status is{" "}
                  {editionStatus("open").label}.
                </p>
              )}
            </div>

            <FormInput
              label="Name"
              required
              id="edit-name"
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
            <FormTextarea
              label="Description"
              id="edit-description"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              rows={3}
            />
            <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
              <FormInput
                label="Location"
                id="edit-location"
                type="text"
                value={location}
                onChange={(e) => setLocation(e.target.value)}
              />
              <FormInput
                label="Theme"
                id="edit-theme"
                type="text"
                value={theme}
                onChange={(e) => setTheme(e.target.value)}
              />
            </div>

            <div className="border-t border-[var(--border-subtle)] pt-5">
              <h4 className={`mb-4 ${itemTitle}`}>Judging and info</h4>
              <div className="space-y-5">
                <FormInput
                  label="Tracks"
                  id="edit-tracks"
                  type="text"
                  value={tracks}
                  onChange={(e) => setTracks(e.target.value)}
                  placeholder="AI, Healthcare, Finance"
                  hint="Comma separated. Judges are matched on these."
                />
                <FormInput
                  label="Sponsor challenges"
                  id="edit-challenges"
                  type="text"
                  value={challenges}
                  onChange={(e) => setChallenges(e.target.value)}
                  placeholder="AWS, MongoDB, Capital One"
                />
                <FormInput
                  label="Website"
                  id="edit-website"
                  type="url"
                  value={websiteUrl}
                  onChange={(e) => setWebsiteUrl(e.target.value)}
                  placeholder="https://hacklytics.io"
                />
                <div>
                  <label htmlFor="edit-rules" className={fieldLabel}>
                    Rules
                  </label>
                  <textarea
                    id="edit-rules"
                    value={rules}
                    onChange={(e) => setRules(e.target.value)}
                    rows={5}
                    maxLength={10000}
                    className={`resize-y ${input}`}
                  />
                </div>
              </div>
            </div>

            <div className="border-t border-[var(--border-subtle)] pt-5">
              <h4 className={`mb-1 ${itemTitle}`}>Timing</h4>
              <p className={`mb-4 ${fieldHint}`}>
                Times are entered in your local time zone ({localTimeZone()}).
              </p>
              <div className="mb-5 grid grid-cols-1 gap-5 sm:grid-cols-2">
                <FormInput
                  label="Start date"
                  id="edit-start-date"
                  type="datetime-local"
                  value={startDate}
                  onChange={(e) => setStartDate(e.target.value)}
                  error={startMissing ? "Required" : undefined}
                  hint="Doors open."
                />
                <FormInput
                  label="End date"
                  id="edit-end-date"
                  type="datetime-local"
                  value={endDate}
                  onChange={(e) => setEndDate(e.target.value)}
                  error={endMissing ? "Required" : undefined}
                />
              </div>
              <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
                <FormInput
                  label="Hacking start time"
                  id="edit-hacking-start-time"
                  type="datetime-local"
                  value={hackingStartTime}
                  onChange={(e) => setHackingStartTime(e.target.value)}
                  hint="Defaults to the start date; must fall within the event. Clear to reset."
                />
                <FormInput
                  label="Registration deadline"
                  id="edit-registration-deadline"
                  type="datetime-local"
                  value={regDeadline}
                  onChange={(e) => setRegDeadline(e.target.value)}
                />
              </div>
            </div>

            {/* The cap counts SEATS: approved and checked-in people only
                (assertSeats). Pending applications do not use one. */}
            <FormInput
              label="Max participants"
              id="edit-max-participants"
              type="number"
              value={maxParticipants}
              onChange={(e) => setMaxParticipants(e.target.value)}
              placeholder="Leave blank for no cap"
              hint="Counts accepted people, not applications."
            />

            {error && <Alert rule>{error}</Alert>}

            <div className="flex flex-wrap items-center gap-3 pt-2">
              <button
                type="button"
                onClick={handleSubmit}
                disabled={readOnly || updateMutation.isPending}
                title={readOnly ? READ_ONLY_TITLE : undefined}
                className={btnPrimary}
              >
                {updateMutation.isPending ? "Saving…" : "Save changes"}
              </button>
              <button type="button" onClick={onClose} className={btnSecondary}>
                Cancel
              </button>
            </div>

            {/* Last on the page and folded, so it is not one tap from Save. */}
            {canDelete && (
              <div className="border-t border-[var(--border-subtle)] pt-5">
                <h4 className={itemTitle}>Delete this hackathon</h4>
                <p className={`mt-1 ${fieldHint}`}>
                  Removes the edition and every participant, team, project and
                  judge vote attached to it. It cannot be undone.
                </p>
                {deleting ? (
                  <div className="mt-4 space-y-3">
                    <FormInput
                      label={`Type "${hackathon.name}" to confirm`}
                      id="delete-confirm-name"
                      type="text"
                      autoComplete="off"
                      value={confirmName}
                      onChange={(e) => setConfirmName(e.target.value)}
                    />
                    <div className="flex flex-wrap items-center gap-3">
                      <button
                        type="button"
                        onClick={() =>
                          deleteMutation.mutate({
                            hackathonId,
                            confirmName,
                          })
                        }
                        disabled={
                          readOnly ||
                          deleteMutation.isPending ||
                          confirmName !== hackathon.name
                        }
                        title={readOnly ? READ_ONLY_TITLE : undefined}
                        className={
                          confirmName === hackathon.name
                            ? btnDanger
                            : btnSecondary
                        }
                      >
                        {deleteMutation.isPending
                          ? "Deleting…"
                          : "Delete hackathon"}
                      </button>
                      <button
                        type="button"
                        onClick={() => {
                          setDeleting(false);
                          setConfirmName("");
                        }}
                        className={btnSecondary}
                      >
                        Keep it
                      </button>
                    </div>
                  </div>
                ) : (
                  <button
                    type="button"
                    onClick={() => setDeleting(true)}
                    disabled={readOnly}
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={`mt-4 ${btnDanger}`}
                  >
                    Delete this hackathon…
                  </button>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
