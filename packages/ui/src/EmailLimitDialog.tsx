"use client";

import { useState } from "react";
import { Modal } from "./Modal";
import { body, btnPrimary, itemTitle } from "./classes";

/**
 * What everyone sees when the club's mail account is out of quota: a hacker
 * asking for a sign-in code, an organiser mid-way through a mass send. The
 * account recovers by itself, so the only thing to say is when to come back.
 */
export function EmailLimitDialog({ onClose }: { onClose: () => void }) {
  return (
    <Modal onClose={onClose} maxWidth="sm" label="Email limit reached">
      <h2 className={itemTitle}>Hey!</h2>
      <p className={`mt-3 ${body}`}>
        We&apos;ve hit our email limit for now. Come back in an hour, please.
      </p>
      <div className="mt-6 flex justify-end">
        <button type="button" onClick={onClose} className={btnPrimary}>
          Let&apos;s roll
        </button>
      </div>
    </Modal>
  );
}

/**
 * Call `show()` where a send came back out of quota and render `dialog` once.
 * Local state, so it works on pages that mount no dialog host.
 */
export function useEmailLimitDialog() {
  const [open, setOpen] = useState(false);
  return {
    show: () => setOpen(true),
    dialog: open ? <EmailLimitDialog onClose={() => setOpen(false)} /> : null,
  };
}
