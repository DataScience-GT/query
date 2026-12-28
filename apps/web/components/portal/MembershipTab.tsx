"use client";

import type { DescMethodUnary } from "@bufbuild/protobuf";
import type { Dispatch, SetStateAction } from "react";
import { useState } from "react";
import Link from "next/link";
import { LoadError } from "@/components/portal/LoadError";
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
  fieldLabel,
  input,
  itemTitle,
  pillPrimary,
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

/** Only what has been typed. The rest follows the server. */
export type MembershipEdits = Partial<{
  firstName: string;
  lastName: string;
  school: string;
  major: string;
  graduationYear: string;
  linkedinUrl: string;
  githubUrl: string;
  portfolioUrl: string;
  skills: string[];
  interests: string[];
}>;

export function MembershipTab({
  edits,
  setEdits,
}: {
  /** Held by the Settings page, so switching tabs keeps them. */
  edits: MembershipEdits;
  setEdits: Dispatch<SetStateAction<MembershipEdits>>;
}) {
  const queryClient = useQueryClient();

  const {
    data: meData,
    isPending,
    isError,
    refetch,
  } = useQuery(MemberService.method.me);
  const member = meData?.member;
  const { data: history } = useQuery(MemberService.method.history, undefined, {
    // Throws NOT_FOUND for somebody who has no member row at all, which is a
    // normal state here rather than an error worth retrying.
    enabled: !!member,
    retry: false,
  });

  const {
    skills = member?.skills ?? [],
    interests = member?.interests ?? [],
    ...typed
  } = edits;
  const form = {
    firstName: member?.firstName ?? "",
    lastName: member?.lastName ?? "",
    school: member?.school ?? "",
    major: member?.major ?? "",
    graduationYear: member?.graduationYear ? String(member.graduationYear) : "",
    linkedinUrl: member?.linkedinUrl ?? "",
    githubUrl: member?.githubUrl ?? "",
    portfolioUrl: member?.portfolioUrl ?? "",
    ...typed,
  };
  const set = <K extends keyof MembershipEdits>(
    field: K,
    value: MembershipEdits[K],
  ) => setEdits((now) => ({ ...now, [field]: value }));

  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  const done = async (sent: MembershipEdits | undefined) => {
    setError(null);
    setSaved(true);
    setTimeout(() => setSaved(false), 3000);
    // myPass too: the member pass shows the name.
    const { me, history, myPass } = MemberService.method;
    const others: DescMethodUnary[] = [history, myPass];
    for (const schema of others) {
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({ schema, cardinality: undefined }),
      });
    }
    try {
      await queryClient.invalidateQueries(
        {
          queryKey: createConnectQueryKey({
            schema: me,
            cardinality: undefined,
          }),
        },
        { throwOnError: true },
      );
    } catch {
      // The typed text stays when the new record could not be read.
      return;
    }
    // Text typed while the save was in flight is not saved yet, so it stays.
    setEdits((now) =>
      Object.fromEntries(
        Object.entries(now).filter(
          ([key, value]) => sent?.[key as keyof MembershipEdits] !== value,
        ),
      ),
    );
  };

  const create = useMutation(MemberService.method.register, {
    onMutate: () => edits,
    onSuccess: (_data, _input, sent) => done(sent),
    onError: (e) => setError(errorText(e)),
  });
  const update = useMutation(MemberService.method.update, {
    onMutate: () => edits,
    onSuccess: (_data, _input, sent) => done(sent),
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
  // A blank form would read as "nothing on file", and saving it would register.
  if (isError && !meData) {
    return (
      <LoadError
        message="Couldn't load your membership"
        onRetry={() => void refetch()}
      />
    );
  }

  return (
    <div className="space-y-8">
      <h2 className="sr-only">Membership</h2>
      <Link href="/club#membership" className={`${textLink} min-h-11`}>
        Manage membership
      </Link>

      <div className="space-y-6">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <FormInput
            label="First name"
            id="member-first"
            value={form.firstName}
            onChange={(e) => set("firstName", e.target.value)}
            maxLength={100}
          />
          <FormInput
            label="Last name"
            id="member-last"
            value={form.lastName}
            onChange={(e) => set("lastName", e.target.value)}
            maxLength={100}
          />
        </div>

        <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
          <FormInput
            label="School"
            id="member-school"
            value={form.school}
            onChange={(e) => set("school", e.target.value)}
            placeholder="Georgia Institute of Technology"
            maxLength={200}
          />
          <FormInput
            label="Major"
            id="member-major"
            value={form.major}
            onChange={(e) => set("major", e.target.value)}
            placeholder="Computer Science"
            maxLength={200}
          />
          <FormInput
            label="Graduation year"
            id="member-grad"
            value={form.graduationYear}
            onChange={(e) =>
              set("graduationYear", e.target.value)
            }
            placeholder="2029"
            inputMode="numeric"
          />
        </div>

        <div>
          <p className={fieldLabel}>Skills</p>
          <SkillsInterestsInput
            items={skills}
            setItems={(items) => set("skills", items)}
            placeholder="Add a skill"
            maxItems={20}
          />
        </div>

        <div>
          <p className={fieldLabel}>Interests</p>
          <SkillsInterestsInput
            items={interests}
            setItems={(items) => set("interests", items)}
            placeholder="Add an interest"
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
                onChange={(e) => set(field, e.target.value)}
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
            className={`w-full md:w-auto ${pillPrimary}`}
          >
            {create.isPending || update.isPending ? "Saving…" : "Save changes"}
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
