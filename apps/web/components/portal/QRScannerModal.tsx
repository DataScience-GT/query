"use client";

import { useState } from "react";
import dynamic from "next/dynamic";
import { Alert } from "@query/ui/Alert";
import { Modal } from "@query/ui/Modal";
import { Spinner } from "@query/ui/Spinner";
import { itemTitle, meta } from "@query/ui/classes";

const Scanner = dynamic(
  () => import("@yudiel/react-qr-scanner").then((mod) => mod.Scanner),
  {
    ssr: false,
    loading: () => (
      <div className="h-[350px] flex items-center justify-center bg-[var(--bg-secondary)]">
        <p className={meta}>Starting camera…</p>
      </div>
    ),
  },
);

interface QRScannerModalProps {
  onClose: () => void;
  onScan: (detectedCodes: { rawValue: string }[]) => void;
  onError?: (error: unknown) => void;
  isProcessing?: boolean;
  isPaused?: boolean;
  /** The code is a link too, so the phone's own camera app works. */
  phoneCamera?: boolean;
}

// The scanner's error kinds that leave no picture. Others (the torch, say)
// happen while the camera is running.
const BLOCKED = ["permission-denied", "security"];
const NO_CAMERA = [
  "no-camera",
  "in-use",
  "aborted",
  "insecure-context",
  "unsupported",
];

function cameraProblem(error: unknown, phoneCamera: boolean): string | null {
  const kind = String((error as { kind?: unknown } | null)?.kind);
  if (BLOCKED.includes(kind)) {
    return phoneCamera
      ? "Camera blocked. Allow it in browser settings, or use your phone's camera app."
      : "Camera blocked. Allow it in browser settings.";
  }
  if (NO_CAMERA.includes(kind)) {
    return phoneCamera
      ? "Camera did not start. Use your phone's camera app."
      : "Camera did not start.";
  }
  return null;
}

export function QRScannerModal({
  onClose,
  onScan,
  onError,
  isProcessing = false,
  isPaused = false,
  phoneCamera = false,
}: QRScannerModalProps) {
  const [problem, setProblem] = useState<string | null>(null);
  const handleError = (error: unknown) => {
    onError?.(error);
    const found = cameraProblem(error, phoneCamera);
    if (found) setProblem(found);
  };

  // A read code proves the camera is working after all.
  const handleScan = (detectedCodes: { rawValue: string }[]) => {
    setProblem(null);
    onScan(detectedCodes);
  };

  const handleClose = () => {
    if (!isProcessing) {
      onClose();
    }
  };

  return (
    <Modal onClose={handleClose} maxWidth="md">
      {/* Header */}
      <div className="flex justify-between items-center gap-4 mb-5">
        <h3 className={itemTitle}>Scan a QR code</h3>
        <button
          type="button"
          onClick={handleClose}
          disabled={isProcessing}
          className="min-h-11 text-sm font-semibold text-[var(--text-muted)] hover:text-[var(--text-primary)] transition-colors disabled:opacity-50"
        >
          Close
        </button>
      </div>

      {problem && (
        <Alert size={14} className="mb-3">
          {problem}
        </Alert>
      )}

      {/* Camera Feed */}
      <div className="relative rounded-[var(--radius-sm)] overflow-hidden border border-[var(--border-medium)]">
        {isProcessing && (
          <div className="absolute inset-0 bg-[var(--bg-primary)]/85 z-10 flex items-center justify-center">
            <div className="text-center">
              <Spinner size={32} tone="accent" className="mx-auto mb-3" />
              <p className="text-[13px] font-semibold text-[var(--text-primary)]">
                Checking the code…
              </p>
            </div>
          </div>
        )}
        <Scanner
          onScan={handleScan}
          onError={handleError}
          paused={isPaused || isProcessing}
          constraints={{
            facingMode: "environment",
          }}
          formats={["qr_code"]}
          components={{
            torch: true,
            finder: true,
          }}
          styles={{
            container: {
              width: "100%",
              height: "350px",
            },
          }}
          scanDelay={500}
        />
      </div>
    </Modal>
  );
}
