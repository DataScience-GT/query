"use client";

import { useState } from "react";
import Image from "next/image";
import { useSearchParams } from "next/navigation";
import type { MembershipEdits } from "@/components/portal/MembershipTab";
import { MembershipTab } from "@/components/portal/MembershipTab";
import { ClubWave } from "@/components/portal/page/ClubWave";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { RaisedCard } from "@/components/portal/page/RaisedCard";
import { SectionChips } from "@/components/portal/page/SectionChips";
import { ResumeSection } from "@/components/portal/ResumeSection";
import { StickyActions } from "@/components/portal/StickyActions";
import { isHackathonOnly } from "@/lib/portal-nav";
import { errorText } from "@/lib/rpc/errors";
import { useIsClient } from "@/lib/use-is-client";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import { usePortalContext } from "@/lib/use-portal-context";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Check, LogOut } from "lucide-react";
import { signOut, useSession } from "next-auth/react";
import { useTheme } from "next-themes";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { Alert } from "@query/ui/Alert";
import {
  meta,
  page,
  pillPrimary,
  pillQuiet,
  status as statusClass,
} from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";
import { FormTextarea } from "@query/ui/FormTextarea";
import { Spinner } from "@query/ui/Spinner";

const AVATAR_TYPES = ["image/jpeg", "image/png", "image/webp"];
const AVATAR_MAX_BYTES = 2 * 1024 * 1024;

const TABS = [
  { id: "profile", label: "Profile" },
  { id: "membership", label: "Membership" },
  { id: "appearance", label: "Appearance" },
  { id: "account", label: "Account" },
] as const;

const THEMES = [
  { id: "light", name: "Light" },
  { id: "dark", name: "Dark" },
] as const;

// The member pages' rounder, taller fields.
const fields = "[--radius-sm:14px] [&_input:not([type=file])]:min-h-[52px]";

export default function SettingsPage() {
  const { data: session, status, update: updateSession } = useSession();
  const { theme, setTheme } = useTheme();
  const mounted = useIsClient();
  // ?tab=membership opens that tab, for the Club page's link to it.
  const searchParams = useSearchParams();
  const [activeTab, setActiveTab] = useState<
    "profile" | "membership" | "appearance" | "account"
  >(searchParams.get("tab") === "membership" ? "membership" : "profile");
  const [isSaving, setIsSaving] = useState(false);
  const [saved, setSaved] = useState(false);
  const [isUploadingImage, setIsUploadingImage] = useState(false);
  const [avatarError, setAvatarError] = useState<string | null>(null);

  const {
    data: userData,
    isError: meFailed,
    refetch: refetchMe,
  } = useQuery(UserService.method.me, undefined, { enabled: !!session });
  const updateProfile = useMutation(UserService.method.updateProfile);
  const updateProfileImage = useMutation(UserService.method.updateProfileImage);
  const queryClient = useQueryClient();

  const { data: portalContext } = usePortalContext();
  const { data: myRegs } = useQuery(
    HackathonService.method.myRegistrations,
    undefined,
    { enabled: !!session },
  );
  const hackathonOnly = isHackathonOnly(portalContext, myRegs?.items);
  // A link to the tab still opens it: joining can need the form.
  const tabs = TABS.filter(
    (t) =>
      t.id !== "membership" ||
      !hackathonOnly ||
      searchParams.get("tab") === "membership",
  );
  const [memberEdits, setMemberEdits] = useState<MembershipEdits>({});
  const [nameMissing, setNameMissing] = useState(false);

  const handleImageUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;

    if (!AVATAR_TYPES.includes(file.type)) {
      setAvatarError("Use a JPG, PNG or WebP image.");
      return;
    }
    if (file.size > AVATAR_MAX_BYTES) {
      setAvatarError("That image is over 2 MB. Pick a smaller one.");
      return;
    }

    setAvatarError(null);
    setIsUploadingImage(true);

    try {
      // 1. Read file as Data URL
      const reader = new FileReader();
      reader.onload = async () => {
        try {
          const originalBase64 = reader.result as string;

          // 2. Client-side compression via Canvas to avoid overkilling the database
          const img = new window.Image();
          img.src = originalBase64;

          await new Promise((resolve, reject) => {
            img.onload = resolve;
            img.onerror = reject;
          });

          // Max dimensions for an avatar
          const MAX_SIZE = 400;
          let width = img.width;
          let height = img.height;

          if (width > height && width > MAX_SIZE) {
            height *= MAX_SIZE / width;
            width = MAX_SIZE;
          } else if (height > MAX_SIZE) {
            width *= MAX_SIZE / height;
            height = MAX_SIZE;
          }

          const canvas = document.createElement("canvas");
          canvas.width = width;
          canvas.height = height;

          const ctx = canvas.getContext("2d");
          if (!ctx) throw new Error("Could not get canvas context");

          ctx.drawImage(img, 0, 0, width, height);

          // Compress to WebP at 80% quality
          const compressedBase64 = canvas.toDataURL("image/webp", 0.8);

          // 3. Upload the tiny payload
          await updateProfileImage.mutateAsync({
            base64Image: compressedBase64,
          });
          await queryClient.invalidateQueries({
            queryKey: createConnectQueryKey({
              schema: UserService.method.me,
              cardinality: undefined,
            }),
          });
          // The top bar draws the photo from the session.
          await updateSession();
        } catch (err) {
          console.error("Failed to process and upload image:", err);
          setAvatarError("Couldn't upload that photo. Try again.");
        } finally {
          setIsUploadingImage(false);
        }
      };

      reader.onerror = () => {
        console.error("FileReader failed");
        setAvatarError("Couldn't read that file. Try another image.");
        setIsUploadingImage(false);
      };

      reader.readAsDataURL(file);
    } catch (e) {
      console.error(e);
      setAvatarError("Couldn't upload that photo. Try again.");
      setIsUploadingImage(false);
    }
  };

  // Only what has been typed. The rest follows the server, so a refetch (a new
  // photo) cannot wipe an unsaved field.
  const [edits, setEdits] = useState<
    Partial<Record<"name" | "bio" | "website" | "location" | "gtEmail", string>>
  >({});
  const form = {
    name: userData?.name || "",
    bio: userData?.bio || "",
    website: userData?.website || "",
    location: userData?.location || "",
    gtEmail: userData?.gtEmail || "",
    ...edits,
  };

  useLoginRedirect(status);

  const handleSave = async () => {
    const sent = edits;
    // Left out of the save, so it would report "Saved" and keep the old name.
    if (sent.name !== undefined && !sent.name.trim()) {
      setNameMissing(true);
      return;
    }
    setNameMissing(false);
    setIsSaving(true);
    try {
      // Sent as-is, not `|| undefined`: an emptied field means "clear it", and
      // collapsing it to undefined made the server skip it while the UI still
      // reported a save.
      await updateProfile.mutateAsync({
        name: form.name || undefined,
        bio: form.bio,
        website: form.website,
        location: form.location,
        gtEmail: form.gtEmail.trim(),
      });
      // The top bar draws the name from the session.
      void updateSession();
      // Shows what the server kept. After a failed read the typed text stays.
      const reread = await refetchMe();
      // Text typed while the save was in flight is not saved yet, so it stays.
      if (!reread.isError) {
        setEdits((now) =>
          Object.fromEntries(
            Object.entries(now).filter(
              ([key, value]) => sent[key as keyof typeof sent] !== value,
            ),
          ),
        );
      }
      setSaved(true);
      setTimeout(() => setSaved(false), 3000);
    } catch (e) {
      console.error(e);
    } finally {
      setIsSaving(false);
    }
  };

  // Refreshing the session reports "loading" too, with the old one still there.
  if (status === "loading" && !session) return <PageLoading />;
  if (!session) return null;

  return (
    <main className={page}>
      <ClubWave crop="settings" />
      <PageHeader title="Settings" />
      <SectionChips
        label="Settings sections"
        items={tabs.map((t) => ({
          label: t.label,
          current: activeTab === t.id,
          onClick: () => setActiveTab(t.id),
        }))}
      />

      {activeTab === "profile" && (
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-[minmax(0,1fr)_340px] lg:items-start lg:gap-x-16 xl:grid-cols-[minmax(0,1fr)_400px]">
          <h2 className="sr-only">Profile</h2>

          {/* Photo: a row above the form on a phone, a card beside it from lg. */}
          <div className="flex min-w-0 items-center gap-[18px] lg:col-start-2 lg:row-start-1 lg:flex-col lg:items-start lg:gap-5 lg:rounded-[24px] lg:bg-[var(--bg-raised)] lg:p-[30px]">
            <div className="relative h-[72px] w-[72px] shrink-0 overflow-hidden rounded-full bg-[var(--bg-chip)] lg:h-[120px] lg:w-[120px]">
              <Image
                unoptimized
                src={userData?.image || "/avatars/default.svg"}
                alt="Avatar"
                width={120}
                height={120}
                className={`h-full w-full object-cover ${isUploadingImage ? "opacity-50" : ""}`}
              />
              {isUploadingImage && (
                <div className="absolute inset-0 flex items-center justify-center">
                  <div className="h-5 w-5 animate-spin rounded-full border-2 border-[var(--border-medium)] border-t-[var(--text-primary)] motion-reduce:animate-none" />
                </div>
              )}
            </div>
            <div className="min-w-0">
              <p className="hidden text-base font-semibold text-[var(--text-primary)] lg:block">
                Photo
              </p>
              <p className={`${meta} mt-1 hidden lg:block`}>
                JPG, PNG or WebP, up to 2 MB.
              </p>
              <label
                htmlFor="avatar-upload"
                className={`${pillQuiet} has-[:focus-visible]:outline-accent cursor-pointer has-[:disabled]:opacity-50 has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 lg:mt-5`}
              >
                <input
                  id="avatar-upload"
                  type="file"
                  accept="image/jpeg,image/png,image/webp"
                  className="sr-only"
                  onChange={handleImageUpload}
                  disabled={isUploadingImage}
                />
                <span className="lg:hidden">Edit photo</span>
                <span className="hidden lg:inline">Edit</span>
              </label>
              {avatarError && (
                <Alert size={13} className="mt-2">
                  {avatarError}
                </Alert>
              )}
            </div>
          </div>

          <div
            className={`${fields} min-w-0 space-y-6 lg:col-start-1 lg:row-start-1`}
          >
            <FormInput
              label="Display name"
              id="display-name"
              type="text"
              value={form.name}
              onChange={(e) => setEdits({ ...edits, name: e.target.value })}
            />
            {nameMissing && !form.name.trim() && (
              <Alert size={13}>Enter a display name.</Alert>
            )}

            {/* Most people sign in with a personal Google account, and the club
                needs the school address on file. */}
            <FormInput
              label="Georgia Tech email"
              id="gt-email"
              type="email"
              autoComplete="off"
              spellCheck={false}
              value={form.gtEmail}
              onChange={(e) => setEdits({ ...edits, gtEmail: e.target.value })}
              placeholder="gburdell3@gatech.edu"
            />

            <div className="grid grid-cols-1 gap-x-5 gap-y-6 md:grid-cols-2">
              <FormInput
                label="Location"
                id="location"
                type="text"
                value={form.location}
                onChange={(e) =>
                  setEdits({ ...edits, location: e.target.value })
                }
                placeholder="City, State"
              />
              <FormInput
                label="Website"
                id="website"
                type="url"
                value={form.website}
                onChange={(e) =>
                  setEdits({ ...edits, website: e.target.value })
                }
                placeholder="https://yoursite.com"
              />
            </div>

            <FormTextarea
              label="Bio"
              id="bio"
              value={form.bio}
              onChange={(e) => setEdits({ ...edits, bio: e.target.value })}
              rows={4}
            />

            {updateProfile.error && (
              <Alert size={13}>
                {errorText(updateProfile.error) ||
                  "Could not save your profile. Check your connection and try again."}
              </Alert>
            )}

            {meFailed && !userData && (
              <div className="flex flex-col items-start gap-4">
                <Alert size={13}>Couldn&apos;t load your profile</Alert>
                <button
                  type="button"
                  onClick={() => refetchMe()}
                  className={pillQuiet}
                >
                  Try again
                </button>
              </div>
            )}

            <StickyActions>
              <button
                type="button"
                onClick={handleSave}
                // Before the profile is read, the boxes are empty and would
                // save that way.
                disabled={isSaving || !userData}
                className={`w-full md:w-auto ${pillPrimary}`}
              >
                {isSaving ? (
                  <>
                    <Spinner />
                    <span className="sr-only">Saving</span>
                  </>
                ) : saved ? (
                  <>
                    <Check className="h-4 w-4" strokeWidth={1.75} /> Saved
                  </>
                ) : (
                  "Save changes"
                )}
              </button>
            </StickyActions>

            <ResumeSection hackathonOnly={hackathonOnly} />
          </div>
        </div>
      )}

      {activeTab === "membership" && (
        <div className={`${fields} max-w-3xl`}>
          <MembershipTab edits={memberEdits} setEdits={setMemberEdits} />
        </div>
      )}

      {activeTab === "appearance" && (
        <div>
          <h2 className="sr-only">Appearance</h2>

          {mounted && (
            <div
              role="radiogroup"
              aria-label="Theme"
              className="grid max-w-xl grid-cols-1 gap-4 sm:grid-cols-2"
            >
              {THEMES.map((t) => {
                const selected = theme === t.id;
                return (
                  <button
                    key={t.id}
                    type="button"
                    role="radio"
                    aria-checked={selected}
                    onClick={() => setTheme(t.id)}
                    className={`focus-visible:outline-accent rounded-[20px] border p-3 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 ${
                      selected
                        ? "border-accent"
                        : "border-[var(--border-subtle)] hover:border-[var(--border-hover)]"
                    }`}
                  >
                    {/* Each swatch sets its own theme class, so it is drawn with
                        that theme's tokens whichever theme the page is in. */}
                    <div
                      className={`${t.id} space-y-2 rounded-[12px] border border-[var(--border-subtle)] bg-[var(--bg-primary)] p-3`}
                      aria-hidden
                    >
                      <div className="h-2.5 w-2/3 rounded-full bg-[var(--text-primary)]" />
                      <div className="h-1.5 w-full rounded-full bg-[var(--text-subtle)] opacity-50" />
                      <div className="h-1.5 w-4/5 rounded-full bg-[var(--text-subtle)] opacity-50" />
                      <div className="h-3 w-12 rounded-full bg-[var(--accent)]" />
                    </div>
                    <div className="mt-3 flex items-baseline justify-between gap-3">
                      <span className="text-base font-semibold text-[var(--text-primary)]">
                        {t.name}
                      </span>
                      {selected && (
                        <span className={statusClass("accent")}>In use</span>
                      )}
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}

      {activeTab === "account" && (
        <div className="max-w-2xl space-y-6">
          <h2 className="sr-only">Account</h2>

          <RaisedCard>
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--border-subtle)] pb-4">
              <div className="min-w-0">
                <p className="text-base font-semibold text-[var(--text-primary)]">
                  Sign-in email
                </p>
                <p className={`${meta} mt-0.5 break-all`}>
                  {session.user?.email}
                </p>
              </div>
            </div>
            <div className="pt-4">
              <p className="text-base font-semibold text-[var(--text-primary)]">
                User ID
              </p>
              <p className="mt-0.5 font-mono text-[13px] break-all text-[var(--text-subtle)]">
                {userData?.id || "…"}
              </p>
            </div>
          </RaisedCard>

          <button
            type="button"
            onClick={() => signOut({ callbackUrl: "/login" })}
            className={`w-full md:w-auto ${pillQuiet}`}
          >
            <LogOut className="h-4 w-4" strokeWidth={1.75} /> Sign out
          </button>
        </div>
      )}
    </main>
  );
}
