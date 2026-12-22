"use client";

import { useState } from "react";
import Image from "next/image";
import { useSearchParams } from "next/navigation";
import { MembershipTab } from "@/components/portal/MembershipTab";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { ResumeSection } from "@/components/portal/ResumeSection";
import { StickyActions } from "@/components/portal/StickyActions";
import { errorText } from "@/lib/rpc/errors";
import { useIsClient } from "@/lib/use-is-client";
import { useLoginRedirect } from "@/lib/use-login-redirect";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { Check, LogOut } from "lucide-react";
import { signOut, useSession } from "next-auth/react";
import { useTheme } from "next-themes";

import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnPrimary,
  btnSecondary,
  fieldHint,
  fieldLabel,
  meta,
  page,
  sectionRule,
  sectionTitle,
  status as statusClass,
  tab as tabClass,
  tabList,
} from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";
import { FormTextarea } from "@query/ui/FormTextarea";
import { Spinner } from "@query/ui/Spinner";

const AVATAR_TYPES = ["image/jpeg", "image/png", "image/webp"];
const AVATAR_MAX_BYTES = 2 * 1024 * 1024;

export default function SettingsPage() {
  const { data: session, status } = useSession();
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

  const { data: userData } = useQuery(UserService.method.me, undefined, {
    enabled: !!session,
  });
  const updateProfile = useMutation(UserService.method.updateProfile);
  const updateProfileImage = useMutation(UserService.method.updateProfileImage);
  const queryClient = useQueryClient();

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

  const [form, setForm] = useState({
    name: "",
    bio: "",
    website: "",
    location: "",
    gtEmail: "",
  });

  useLoginRedirect(status);

  // Refill the form whenever new user data arrives. Done during render rather
  // than in an effect, so the stale form never paints.
  const [filledFrom, setFilledFrom] = useState<typeof userData>(undefined);
  if (userData && userData !== filledFrom) {
    setFilledFrom(userData);
    setForm({
      name: userData.name || "",
      bio: userData.bio || "",
      website: userData.website || "",
      location: userData.location || "",
      gtEmail: userData.gtEmail || "",
    });
  }

  const handleSave = async () => {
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
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: UserService.method.me,
          cardinality: undefined,
        }),
      });
      setSaved(true);
      setTimeout(() => setSaved(false), 3000);
    } catch (e) {
      console.error(e);
    } finally {
      setIsSaving(false);
    }
  };

  if (status === "loading") return <PageLoading />;
  if (!session) return null;

  const tabs = [
    { id: "profile", label: "Profile", desc: "Name, photo, bio and resume" },
    // The club member profile: school, major, skills, interests, socials. The
    // columns and the procedures existed with no screen behind them.
    {
      id: "membership",
      label: "Membership",
      desc: "School, links and history",
    },
    { id: "appearance", label: "Appearance", desc: "Light or dark" },
    { id: "account", label: "Account", desc: "Google sign-in and sign out" },
  ] as const;

  // Each swatch sets its own theme class so it is drawn with that theme's
  // tokens, whichever theme the page is in.
  const themes = [
    {
      id: "light",
      name: "Light",
      desc: "Light ground, dark text",
      scope: "light",
    },
    {
      id: "dark",
      name: "Dark",
      desc: "Dark ground, light text",
      scope: "dark",
    },
  ] as const;

  return (
    <main className={page}>
      <PageHeader
        title="Settings"
        dek="Your profile, club membership, theme and account."
      />

      <div className="grid grid-cols-1 gap-8 lg:grid-cols-4 lg:gap-12">
        {/* Tabs: horizontal on small screens, a vertical list from lg up */}
        <div className={`${tabList} lg:hidden`}>
          {tabs.map((t) => (
            <button
              key={t.id}
              type="button"
              onClick={() => setActiveTab(t.id)}
              aria-current={activeTab === t.id ? "true" : undefined}
              className={tabClass(activeTab === t.id)}
            >
              {t.label}
            </button>
          ))}
        </div>
        <nav
          aria-label="Settings sections"
          className="hidden lg:col-span-1 lg:block"
        >
          <ul className="space-y-1">
            {tabs.map((t) => (
              <li key={t.id}>
                <button
                  type="button"
                  onClick={() => setActiveTab(t.id)}
                  aria-current={activeTab === t.id ? "true" : undefined}
                  className={`w-full border-l-2 py-2 pl-4 text-left transition-colors ${
                    activeTab === t.id
                      ? "border-accent font-semibold text-[var(--text-primary)]"
                      : "border-transparent text-[var(--text-muted)] hover:text-[var(--text-primary)]"
                  }`}
                >
                  <span className="block text-[15px]">{t.label}</span>
                  <span className={`mt-0.5 block font-normal ${meta}`}>
                    {t.desc}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </nav>

        {/* Content */}
        <div className="min-w-0 lg:col-span-3">
          {/* Profile Tab */}
          {activeTab === "profile" && (
            <div className="space-y-8">
              <h2 className={sectionTitle}>Profile</h2>

              {/* Avatar */}
              <div className="flex items-center gap-5">
                <label
                  htmlFor="avatar-upload"
                  className="group has-[:focus-visible]:outline-accent relative flex-shrink-0 cursor-pointer rounded-full has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2"
                >
                  <input
                    id="avatar-upload"
                    type="file"
                    accept="image/jpeg,image/png,image/webp"
                    className="sr-only"
                    onChange={handleImageUpload}
                    disabled={isUploadingImage}
                  />
                  <div className="group-hover:border-accent relative h-[72px] w-[72px] overflow-hidden rounded-full border border-[var(--border-medium)] transition-colors">
                    <Image
                      unoptimized
                      src={userData?.image || "/avatars/default.svg"}
                      alt="Avatar"
                      width={72}
                      height={72}
                      className={`h-full w-full object-cover ${isUploadingImage ? "opacity-50" : ""}`}
                    />
                    <div className="pointer-events-none absolute inset-0 flex items-center justify-center bg-[var(--ui-scrim)] opacity-0 transition-opacity group-hover:opacity-100">
                      <span className="text-[13px] font-semibold text-[var(--text-on-accent)]">
                        Edit
                      </span>
                    </div>
                    {isUploadingImage && (
                      <div className="absolute inset-0 flex items-center justify-center">
                        <div className="h-5 w-5 animate-spin rounded-full border-2 border-[var(--border-medium)] border-t-[var(--text-primary)]" />
                      </div>
                    )}
                  </div>
                </label>
                <div className="min-w-0">
                  <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                    {userData?.name || "Your name"}
                  </p>
                  <p className={`${meta} mt-1`}>
                    Click your photo to upload a new one. JPG, PNG or WebP, up
                    to 2 MB.
                  </p>
                  {avatarError && (
                    <Alert size={13} className="mt-1.5">
                      {avatarError}
                    </Alert>
                  )}
                </div>
              </div>

              <div
                className={`${sectionRule} grid grid-cols-1 gap-x-5 gap-y-6 md:grid-cols-2`}
              >
                {/* Display Name */}
                <FormInput
                  label="Display name"
                  id="display-name"
                  type="text"
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })}
                  placeholder="Your full name"
                />

                {/* Email: text, not a disabled field that looks editable. */}
                <div>
                  <p className={fieldLabel}>Email</p>
                  <p className="text-[15px] break-all text-[var(--text-primary)]">
                    {userData?.email || "—"}
                  </p>
                  <p className={fieldHint}>Managed by your Google account</p>
                </div>

                {/* GT Email — editable, since most people sign in with a
                    personal Google account and the club needs the school
                    address on file. */}
                <FormInput
                  label="Georgia Tech email"
                  id="gt-email"
                  type="email"
                  autoComplete="off"
                  spellCheck={false}
                  value={form.gtEmail}
                  onChange={(e) =>
                    setForm({ ...form, gtEmail: e.target.value })
                  }
                  placeholder="gburdell3@gatech.edu"
                  hint="Any gatech.edu address. Leave blank to remove."
                />

                {/* Location */}
                <FormInput
                  label="Location"
                  id="location"
                  type="text"
                  value={form.location}
                  onChange={(e) =>
                    setForm({ ...form, location: e.target.value })
                  }
                  placeholder="City, State"
                />

                {/* Website */}
                <FormInput
                  label="Website"
                  id="website"
                  type="url"
                  value={form.website}
                  onChange={(e) =>
                    setForm({ ...form, website: e.target.value })
                  }
                  placeholder="https://yoursite.com"
                />
              </div>

              {/* Bio */}
              <FormTextarea
                label="Bio"
                id="bio"
                value={form.bio}
                onChange={(e) => setForm({ ...form, bio: e.target.value })}
                placeholder="A short bio about yourself…"
                rows={4}
              />

              <ResumeSection />

              {updateProfile.error && (
                <Alert size={13}>
                  {(updateProfile.error
                    ? errorText(updateProfile.error)
                    : "") ||
                    "Could not save your profile. Check your connection and try again."}
                </Alert>
              )}

              {/* Save Button */}
              <StickyActions>
                <button
                  type="button"
                  onClick={handleSave}
                  disabled={isSaving}
                  className={`min-h-11 ${btnPrimary}`}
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
                    "Save profile"
                  )}
                </button>
              </StickyActions>
            </div>
          )}

          {/* Membership Tab */}
          {activeTab === "membership" && <MembershipTab />}

          {/* Appearance Tab */}
          {activeTab === "appearance" && (
            <div className="space-y-6">
              <div>
                <h2 className={sectionTitle}>Appearance</h2>
                <p className={`${body} mt-2`}>Choose how the portal looks.</p>
              </div>

              {mounted && (
                <div
                  role="radiogroup"
                  aria-label="Theme"
                  className="grid max-w-xl grid-cols-1 gap-4 sm:grid-cols-2"
                >
                  {themes.map((t) => {
                    const selected = theme === t.id;
                    return (
                      <button
                        key={t.id}
                        type="button"
                        role="radio"
                        aria-checked={selected}
                        onClick={() => setTheme(t.id)}
                        className={`focus-visible:outline-accent rounded-[var(--radius-md)] border p-3 text-left transition-colors focus-visible:outline-2 focus-visible:outline-offset-2 ${
                          selected
                            ? "border-accent"
                            : "border-[var(--border-subtle)] hover:border-[var(--border-hover)]"
                        }`}
                      >
                        <div
                          className={`${t.scope} space-y-2 rounded-[var(--radius-sm)] border border-[var(--border-subtle)] bg-[var(--bg-primary)] p-3`}
                          aria-hidden
                        >
                          <div className="h-2.5 w-2/3 rounded-full bg-[var(--text-primary)]" />
                          <div className="h-1.5 w-full rounded-full bg-[var(--text-subtle)] opacity-50" />
                          <div className="h-1.5 w-4/5 rounded-full bg-[var(--text-subtle)] opacity-50" />
                          <div className="h-3 w-12 rounded-[var(--radius-sm)] bg-[var(--accent)]" />
                        </div>
                        <div className="mt-3 flex items-baseline justify-between gap-3">
                          <span className="text-[15px] font-semibold text-[var(--text-primary)]">
                            {t.name}
                          </span>
                          {selected && (
                            <span className={statusClass("accent")}>
                              In use
                            </span>
                          )}
                        </div>
                        <span className={`mt-0.5 block ${meta}`}>{t.desc}</span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* Account Tab */}
          {activeTab === "account" && (
            <div className="space-y-6">
              <h2 className={sectionTitle}>Account</h2>

              <div className="border-t border-[var(--border-subtle)]">
                {/* Linked Google */}
                <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--border-subtle)] py-4">
                  <div className="min-w-0">
                    <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                      Google account
                    </p>
                    <p className={`${meta} mt-0.5 break-all`}>
                      {session.user?.email}
                    </p>
                  </div>
                  <span className={statusClass("success")}>Connected</span>
                </div>

                {/* User ID */}
                <div className="border-b border-[var(--border-subtle)] py-4">
                  <p className="text-[15px] font-semibold text-[var(--text-primary)]">
                    User ID
                  </p>
                  <p className="mt-0.5 font-mono text-[13px] break-all text-[var(--text-subtle)]">
                    {userData?.id || "…"}
                  </p>
                </div>
              </div>

              {/* Sign Out */}
              <button
                type="button"
                onClick={() => signOut({ callbackUrl: "/login" })}
                className={`min-h-11 ${btnSecondary}`}
              >
                <LogOut className="h-4 w-4" strokeWidth={1.75} /> Sign out
              </button>
            </div>
          )}
        </div>
      </div>
    </main>
  );
}
