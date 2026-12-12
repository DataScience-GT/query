import { pageDek, pageTitle } from "@query/ui/classes";
import { CheckInPass } from "@/components/portal/CheckInPass";
import { judgePassPayload } from "@/components/admin/hackathons/points/pass";
import { deskMeta } from "./desk";
import type { DeskContext } from "./desk";

/**
 * A member judge's screen until staff have seen them at the registration desk.
 * The server refuses every grade before then; this shows why, and the pass to
 * scan. The desk polls its context, so it gives way to the desk by itself.
 */
export function JudgeCheckIn({ context }: { context: DeskContext }) {
  const passId = context.checkIn?.passId ?? null;

  return (
    <header className="mt-4">
      <p className={deskMeta}>
        {context.hackathon?.name}
        {context.judge ? ` · Judging as ${context.judge.displayName}` : ""}
      </p>
      <h1 className={`mt-2 ${pageTitle}`}>You&apos;re not checked in yet</h1>
      <p className={pageDek} role="status">
        {passId
          ? "Show this pass at the registration desk. This page opens the desk as soon as staff check you in, so you can leave it open."
          : "You are not on this edition's judge roster. Ask an organizer to add you as a judge, then check in at the registration desk."}
      </p>
      {passId && context.hackathon && (
        <div className="mt-8">
          <CheckInPass
            value={judgePassPayload(context.hackathon.id, passId)}
            label="Your judge check-in pass"
          />
        </div>
      )}
    </header>
  );
}
