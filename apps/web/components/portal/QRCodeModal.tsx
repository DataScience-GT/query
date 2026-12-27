"use client";

import { QRFrame } from "@/components/portal/page/QRFrame";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";

import { Alert } from "@query/ui/Alert";
import {
  btnDanger,
  btnSecondary,
  itemTitle,
  label,
  meta,
  status,
} from "@query/ui/classes";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { Modal } from "@query/ui/Modal";

const closeButton =
  "inline-flex min-h-11 shrink-0 items-center rounded-[var(--radius-sm)] px-3 text-sm font-semibold text-[var(--text-subtle)] transition-colors hover:bg-[var(--bg-secondary)] hover:text-[var(--text-primary)]";

const infoRow =
  "flex items-baseline justify-between gap-4 border-b border-[var(--border-subtle)] py-3";

interface Event {
  id: string;
  title: string;
  qrCode: string;
  checkInEnabled: boolean;
  currentCheckIns: number;
  maxCheckIns: number | null;
}

interface QRCodeModalProps {
  event: Event;
  qrCodeDataURL: string;
  onClose: () => void;
  onDownload: () => void;
  onRegenerate: () => void;
  isRegenerating?: boolean;
  error?: string | null;
}

export function QRCodeModal({
  event,
  qrCodeDataURL,
  onClose,
  onDownload,
  onRegenerate,
  isRegenerating = false,
  error = null,
}: QRCodeModalProps) {
  const readOnly = useReadOnly();

  const handleRegenerate = async () => {
    if (
      await confirmDialog(
        "Replace this QR code? The current code, and anything printed with it, stops working.",
      )
    ) {
      onRegenerate();
    }
  };

  return (
    <Modal onClose={onClose} maxWidth="lg">
      {/* Header */}
      <div className="mb-6 flex items-start justify-between gap-4 border-b border-[var(--border-subtle)] pb-4">
        <div className="min-w-0">
          <h2 className={itemTitle}>Check-in QR code</h2>
          <p className={`${meta} mt-1`}>{event.title}</p>
        </div>
        <button type="button" onClick={onClose} className={closeButton}>
          Close
        </button>
      </div>

      <div className="space-y-6">
        {/* The white tile keeps the contrast the code needs in both themes. */}
        <QRFrame fit={false} className="mx-auto max-w-sm">
          {qrCodeDataURL && (
            <img
              src={qrCodeDataURL}
              alt={`Check-in QR code for ${event.title}`}
              className="h-auto w-full"
            />
          )}
        </QRFrame>

        {/* Event Info */}
        <dl className="border-t border-[var(--border-subtle)]">
          <div className={infoRow}>
            <dt className={label}>Event</dt>
            <dd className="text-right text-[15px] text-[var(--text-primary)]">
              {event.title}
            </dd>
          </div>
          <div className={infoRow}>
            <dt className={label}>Checked in</dt>
            <dd className="text-right text-[15px] text-[var(--text-primary)] tabular-nums">
              {event.currentCheckIns}{" "}
              {event.maxCheckIns ? `of ${event.maxCheckIns}` : "(no limit)"}
            </dd>
          </div>
          <div className={infoRow}>
            <dt className={label}>Check-in</dt>
            <dd>
              <span
                className={status(event.checkInEnabled ? "success" : "neutral")}
              >
                {event.checkInEnabled ? "Open" : "Closed"}
              </span>
            </dd>
          </div>
        </dl>

        {/* Action Buttons */}
        <button
          type="button"
          onClick={onDownload}
          className={`${btnSecondary} min-h-11 w-full`}
        >
          Download PNG
        </button>

        {error && <Alert size={13}>{error}</Alert>}

        {/* Regenerate Button */}
        <div className="border-t border-[var(--border-subtle)] pt-5">
          <button
            type="button"
            onClick={handleRegenerate}
            disabled={readOnly || isRegenerating}
            title={readOnly ? READ_ONLY_TITLE : undefined}
            className={`${btnDanger} min-h-11 w-full`}
          >
            {isRegenerating ? "Replacing…" : "Replace QR code"}
          </button>
          <p className={`${meta} mt-2`}>
            The current code, and anything printed with it, stops working.
          </p>
        </div>
      </div>
    </Modal>
  );
}
