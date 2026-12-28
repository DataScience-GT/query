"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { errorText } from "@/lib/rpc/errors";
import { clearMirror, writeMirror } from "./draft-mirror";

// A draft saves a quarter second after the judge stops typing, and once a
// second while they keep going, so a deadline never catches more than a second
// of work unsaved. Saves run one at a time: each carries the revision the last
// one returned, and two in flight would refuse each other.
//
// A failed save is tried again after 1, 2, 4 and 8 seconds, then every 15 for
// as long as it takes: venue wifi comes back. Only an error that trying again
// cannot change stops it (a stale revision, a session that ended). Meanwhile
// the answers are mirrored on the device.
//
// A save can commit and lose its reply, which makes the next one look stale. So
// after a failed connection, a refusal for a stale revision first asks what the
// server holds: if it is something this editor sent, the editor takes that
// revision and carries on. Anything else is another window's, and stops it.

const QUIET_MS = 250;
const SWEEP_MS = 1000;
const BACKOFF_MS = [1000, 2000, 4000, 8000, 15_000];
// How long one of the last saves may hang before it is given up and sent again.
const LAST_TRY_MS = 4000;
const FINAL = new Set([
  Code.InvalidArgument,
  Code.AlreadyExists,
  Code.PermissionDenied,
  Code.NotFound,
  Code.FailedPrecondition,
  Code.Unauthenticated,
]);

export type SaveStatus =
  | { kind: "idle" }
  | { kind: "saving" }
  | { kind: "saved"; at: Date }
  | { kind: "retrying"; message: string }
  | { kind: "stopped"; message: string };

/** Whether the server refused a write in a way that a second try cannot fix. */
export function isFinal(error: unknown) {
  return FINAL.has(ConnectError.from(error).code);
}

export function useDraftAutosave({
  answersKey,
  enabled,
  match,
  onSaved,
  revision: openedRevision,
  save,
  serverKey,
  storageKey,
}: {
  /** The answers, serialised. A change is what calls for a save. */
  answersKey: string;
  enabled: boolean;
  /**
   * The server's draft, if it holds the answers of one of these keys: that key
   * and the draft's revision. Null otherwise.
   */
  match?: (
    keys: string[],
    signal: AbortSignal,
  ) => Promise<{ key: string; revision: number; savedAt: Date } | null>;
  /** Called each time a save reaches the server. */
  onSaved?: () => void;
  /** The draft revision the editor opened with, 0 for none. */
  revision: number;
  /** Sends the current answers; resolves with the draft's new revision. */
  save: (
    revision: number,
    signal: AbortSignal,
  ) => Promise<{ revision: number; savedAt: Date }>;
  /**
   * The answers the server holds, serialised like `answersKey`. They differ
   * when the editor opened on newer answers kept on the device.
   */
  serverKey: string;
  /** Where to mirror the answers on the device, or null for nowhere. */
  storageKey: string | null;
}) {
  const [status, setStatus] = useState<SaveStatus>({ kind: "idle" });
  const revision = useRef(openedRevision);
  // Opening a project is not an edit: what the server held counts as saved.
  const savedKey = useRef(serverKey);
  const latest = useRef({ key: answersKey, save, match, storageKey, onSaved });
  // Sent with no reply to say whether the server took them.
  const unconfirmed = useRef<string[]>([]);
  // Gives up on the save under way.
  const abort = useRef<AbortController | null>(null);
  const inFlight = useRef<Promise<void> | null>(null);
  const failures = useRef(0);
  const retryAt = useRef(0);
  const stopped = useRef(false);
  const held = useRef(false);

  useEffect(() => {
    latest.current = { key: answersKey, save, match, storageKey, onSaved };
  });

  // What the server lacks is on the device too; what it has is not.
  useEffect(() => {
    if (!enabled || !storageKey) return;
    if (answersKey === savedKey.current) clearMirror(storageKey);
    else writeMirror(storageKey, answersKey);
  }, [answersKey, enabled, storageKey]);

  const saveNow = useCallback((force = false): Promise<void> => {
    if (inFlight.current) return inFlight.current;
    const { key, save: send, match: find } = latest.current;
    if (
      held.current ||
      stopped.current ||
      (key === savedKey.current && unconfirmed.current.length === 0) ||
      (!force && Date.now() < retryAt.current)
    ) {
      return Promise.resolve();
    }

    setStatus({ kind: "saving" });
    const controller = new AbortController();
    abort.current = controller;
    const attempt = send(revision.current, controller.signal)
      .then(
        (saved) => ({ ...saved, key }),
        async (error: unknown) => {
          const stale = ConnectError.from(error).code === Code.AlreadyExists;
          if (stale && find && unconfirmed.current.length > 0) {
            const held = await find(unconfirmed.current, controller.signal);
            // One save of ours can have landed unseen; more is another window.
            if (held && held.revision === revision.current + 1) return held;
          }
          throw error;
        },
      )
      .then(
        (saved) => {
          revision.current = saved.revision;
          savedKey.current = saved.key;
          unconfirmed.current = [];
          failures.current = 0;
          retryAt.current = 0;
          // Newer keystrokes may have landed while this one was in flight.
          // They stay on the device, stamped after this save so they still
          // read as newer than the server's copy.
          const { key: current, storageKey: mirror } = latest.current;
          if (mirror) {
            if (current === saved.key) clearMirror(mirror);
            else writeMirror(mirror, current);
          }
          setStatus({ kind: "saved", at: saved.savedAt });
          latest.current.onSaved?.();
        },
        (error: unknown) => {
          failures.current += 1;
          const message = errorText(error) || "The connection dropped.";
          if (isFinal(error)) {
            stopped.current = true;
            setStatus({ kind: "stopped", message });
            return;
          }
          unconfirmed.current.push(key);
          const wait =
            BACKOFF_MS[Math.min(failures.current, BACKOFF_MS.length) - 1];
          retryAt.current = Date.now() + wait;
          setStatus({ kind: "retrying", message });
        },
      )
      .finally(() => {
        inFlight.current = null;
      });
    inFlight.current = attempt;
    return attempt;
  }, []);

  useEffect(() => {
    if (!enabled) return;
    const quiet = setTimeout(() => void saveNow(), QUIET_MS);
    return () => clearTimeout(quiet);
  }, [answersKey, enabled, saveNow]);

  useEffect(() => {
    if (!enabled) return;
    const sweep = setInterval(() => void saveNow(), SWEEP_MS);
    return () => clearInterval(sweep);
  }, [enabled, saveNow]);

  // Leaving the project mid-sentence still sends the last keystrokes, without
  // waiting out a back-off.
  useEffect(() => () => void saveNow(true), [saveNow]);

  /** Stops saving and waits out a save under way; submit sends the answers itself. */
  const hold = useCallback(async () => {
    held.current = true;
    await inFlight.current;
  }, []);

  const release = useCallback(() => {
    held.current = false;
  }, []);

  /**
   * The last save, when time is up: sends what the server lacks, trying again
   * until it lands, is refused for good, or graceMs has passed. Then holds.
   */
  const finish = useCallback(
    async (graceMs: number) => {
      const until = Date.now() + graceMs;
      // A submit under way holds. If it fails it lets go, and this sends.
      while (held.current && Date.now() < until) {
        await new Promise((resolve) => setTimeout(resolve, 500));
      }
      do {
        const last = saveNow(true);
        const giveUp = setTimeout(() => abort.current?.abort(), LAST_TRY_MS);
        await last;
        clearTimeout(giveUp);
        if (
          held.current ||
          stopped.current ||
          (latest.current.key === savedKey.current &&
            unconfirmed.current.length === 0)
        ) {
          break;
        }
        await new Promise((resolve) => setTimeout(resolve, 1000));
      } while (Date.now() < until);
      held.current = true;
    },
    [saveNow],
  );

  /** Tries again now, whatever the back-off or a stop says. */
  const retry = useCallback(() => {
    failures.current = 0;
    retryAt.current = 0;
    stopped.current = false;
    void saveNow();
  }, [saveNow]);

  return { status, hold, release, retry, finish };
}
