"use client";

import { useState } from "react";
import Link from "next/link";
import SkillsInterestsInput from "@/components/portal/profile/SkillsInterestsInput";
import { StickyActions } from "@/components/portal/StickyActions";
import { errorText } from "@/lib/rpc/errors";
import { longDate } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnPrimary,
  fieldLabel,
  input,
  itemTitle,
  sectionTitle,
  textLink,
} from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";

/**
 * The club member profile.
 *
 * The columns (school, major, graduation year, skills, interests, socials),
 * `member.register`/`update` and SkillsInterestsInput all existed with nothing
 * calling any of them — the data was collectable in principle and reachable
 * from nowhere. This is the screen that closes that loop.
 *
 * Membership itself is not shown or edited here: a term comes from joining, and
 * status and renewal live on the Club page. The only things this writes are the
 * profile fields.
 */

export function MembershipTab() {
  const queryClient = useQueryClient();

  const { data: meData, isPending } = useQuery(MemberService.method.me);
  const member = meData?.member;
  const { data: history } = useQuery(MemberService.method.history, undefined, {
    // Throws NOT_FOUND for somebody who has no member row at all, which is a
    // normal state here rather than an error worth retrying.
    enabled: !!member,
    retry: false,
  });

  const [form, setForm] = useState({
    firstName: "",
    lastName: "",
    school: "",
    major: "",
    graduationYear: "",
    linkedinUrl: "",
    githubUrl: "",
    portfolioUrl: "",
  });
  const [skills, setSkills] = useState<string[]>([]);
  const [interests, setInterests] = useState<string[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  // Refill the form whenever a new member record arrives. Done during render
  // rather than in an effect, so the stale form never paints.
  const [filledFrom, setFilledFrom] = useState<typeof member>(undefined);
  if (member && member !== filledFrom) {
    setFilledFrom(member);
    setForm({
      firstName: member.firstName ?? "",
      lastName: member.lastName ?? "",
      school: member.school ?? "",
      major: member.major ?? "",
      graduationYear: member.graduationYear
        ? String(member.graduationYear)
        : "",
      linkedinUrl: member.linkedinUrl ?? "",
      githubUrl: member.githubUrl ?? "",
      portfolioUrl: member.portfolioUrl ?? "",
    });
    setSkills(member.skills ?? []);
    setInterests(member.interests ?? []);
  }

  const done = () => {
    setError(null);
    setSaved(true);
    // The member pass shows the name.
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: MemberService.method.myPass,
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: MemberService.method.me,
        cardinality: undefined,
      }),
    });
    queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: MemberService.method.history,
        cardinality: undefined,
      }),
    });
    setTimeout(() => setSaved(false), 3000);
  };

  const create = useMutation(MemberService.method.register, {
    onSuccess: done,
    onError: (e) => setError(errorText(e)),
  });
  const update = useMutation(MemberService.method.update, {
    onSuccess: done,
    onError: (e) => setError(errorText(e)),
  });

  const save = () => {
    setError(null);

    // `null` is a graduation year that was left blank, which is allowed and is
    // what clears the column. The guard compared against `undefined` instead,
    // so `Number.isInteger(null)` failed it and the whole form refused to save
    // — school, skills, socials and all — until a year was typed in.
    const year = form.graduationYear.trim()
      ? Number(form.graduationYear)
      : null;
    if (year !== null && !Number.isInteger(year)) {
      setError("That graduation year does not look right.");
      return;
    }

    /**
     * An emptied field sends `""`, not `undefined`.
     *
     * `undefined` means "leave it alone", so sending it for a field somebody
     * just cleared made the save report success and change nothing — the old
     * value came straight back on the next read. An empty string clears it.
     */
    const firstName = form.firstName.trim();
    const lastName = form.lastName.trim();
    if (!firstName || !lastName) {
      setError("First and last name are required.");
      return;
    }

    const payload = {
      school: form.school.trim(),
      major: form.major.trim(),
      linkedinUrl: form.linkedinUrl.trim(),
      githubUrl: form.githubUrl.trim(),
      portfolioUrl: form.portfolioUrl.trim(),
    };

    if (member) {
      update.mutate({
        ...payload,
        // Only a changed name is sent: one taken from the account can hold
        // characters the server refuses, which would block every other field.
        firstName: firstName === member.firstName ? undefined : firstName,
        lastName: lastName === member.lastName ? undefined : lastName,
        graduationYear: year ?? undefined,
        clearGraduationYear: year === null,
        skills: { items: skills },
        interests: { items: interests },
      });
    } else {
      create.mutate({
        ...payload,
        graduationYear: year ?? undefined,
        skills,
        interests,
        firstName,
        lastName,
      });
    }
  };

  if (isPending) {
    return <p className="text-[13px] text-[var(--text-subtle)]">Loading…</p>;
  }

  return (
    <div className="space-y-10">
      <div>
        <h2 className={sectionTitle}>Membership</h2>
        <p className={`${body} mt-2 max-w-xl`}>
          Your school, links and membership history. Your term and renewal are
          on the Club page.
        </p>
        <Link href="/club#membership" className={`${textLink} mt-3 min-h-11`}>
          Manage membership
        </Link>
      </div>

      <div className="space-y-6 border-t border-[var(--border-subtle)] pt-6">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <FormInput
            label="First name"
            id="member-first"
            value={form.firstName}
            onChange={(e) => setForm({ ...form, firstName: e.target.value })}
            maxLength={100}
          />
          <FormInput
            label="Last name"
            id="member-last"
            value={form.lastName}
            onChange={(e) => setForm({ ...form, lastName: e.target.value })}
            maxLength={100}
          />
        </div>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <FormInput
            label="School"
            id="member-school"
            value={form.school}
            onChange={(e) => setForm({ ...form, school: e.target.value })}
            placeholder="Georgia Institute of Technology"
            maxLength={200}
          />
          <FormInput
            label="Major"
            id="member-major"
            value={form.major}
            onChange={(e) => setForm({ ...form, major: e.target.value })}
            placeholder="Computer Science"
            maxLength={200}
          />
          <FormInput
            label="Graduation year"
            id="member-grad"
            value={form.graduationYear}
            onChange={(e) =>
              setForm({ ...form, graduationYear: e.target.value })
            }
            placeholder="2029"
            inputMode="numeric"
          />
        </div>

        <div>
          <p className={fieldLabel}>Skills</p>
          <SkillsInterestsInput
            items={skills}
            setItems={setSkills}
            placeholder="Type a skill and press Enter"
            maxItems={20}
          />
        </div>

        <div>
          <p className={fieldLabel}>Interests</p>
          <SkillsInterestsInput
            items={interests}
            setItems={setInterests}
            placeholder="Type an interest and press Enter"
            maxItems={20}
          />
        </div>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          {(
            [
              ["linkedinUrl", "LinkedIn", "https://linkedin.com/in/…"],
              ["githubUrl", "GitHub", "https://github.com/…"],
              ["portfolioUrl", "Portfolio", "https://…"],
            ] as const
          ).map(([field, label, placeholder]) => (
            <div key={field}>
              <label htmlFor={`member-${field}`} className={fieldLabel}>
                {label}
              </label>
              <input
                id={`member-${field}`}
                className={input}
                value={form[field]}
                onChange={(e) => setForm({ ...form, [field]: e.target.value })}
                placeholder={placeholder}
                maxLength={500}
              />
            </div>
          ))}
        </div>

        {error && <Alert size={13}>{error}</Alert>}
        {saved && (
          <p role="status" className="text-[13px] text-[var(--success)]">
            Saved.
          </p>
        )}

        <StickyActions>
          <button
            type="button"
            onClick={save}
            disabled={create.isPending || update.isPending}
            className={`min-h-11 ${btnPrimary}`}
          >
            {create.isPending || update.isPending ? "Saving…" : "Save profile"}
          </button>
        </StickyActions>
      </div>

      {(history?.items.length ?? 0) > 0 && (
        <div className="border-t border-[var(--border-subtle)] pt-6">
          <h3 className={itemTitle}>Membership history</h3>
          <ul className="mt-3 border-t border-[var(--border-subtle)]">
            {history?.items.map((row) => (
              <li
                key={row.id}
                className="flex flex-wrap items-baseline gap-x-2 border-b border-[var(--border-subtle)] py-2.5 text-[15px] text-[var(--text-primary)]"
              >
                <span>
                  {row.startDate ? longDate(row.startDate) : "—"} –{" "}
                  {row.endDate ? longDate(row.endDate) : "—"}
                </span>
                <span className="text-[13px] text-[var(--text-subtle)]">
                  · {row.action}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  );
}
