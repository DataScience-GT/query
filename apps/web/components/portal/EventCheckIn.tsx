"use client";

import { useState } from "react";
import {
  HACKATHON_CODE_MESSAGE,
  NOT_A_CLUB_CODE_MESSAGE,
  parseScannedCode,
} from "@/components/portal/club-checkin-code";
import { QRScannerModal } from "@/components/portal/QRScannerModal";
import { ScanResultModal } from "@/components/portal/ScanResultModal";
import { errorText } from "@/lib/rpc/errors";
import { create } from "@bufbuild/protobuf";
import {
  createConnectQueryKey,
  useMutation,
  useTransport,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import {
  ClubEventService,
  ClubEventServiceMyStatsResponseSchema,
} from "@query/contract/gen/query/v1/club_event_pb";

/**
 * Self check-in at a club event door: the signed-in person scans the event QR
 * and their attendance is recorded. Open to everyone signed
 * in, member or not.
 *
 * This is the club's check-in only. A hackathon code is refused with a pointer
 * to the hackathon's own check-in page; it is never forwarded there.
 *
 * Render `modals` somewhere in the page. Call `openScanner` from a button, or
 * `checkInWithCode` with a scanned value: it returns why the value was
 * refused, or null once the check-in is on its way.
 */
export function useEventCheckIn({
  onResultClosed,
}: {
  /** Runs when the person closes the result of a check-in, with how it went. */
  onResultClosed?: (success: boolean) => void;
} = {}) {
  const queryClient = useQueryClient();
  const transport = useTransport();

  const [showScanner, setShowScanner] = useState(false);
  const [scanResult, setScanResult] = useState<{
    success: boolean;
    message: string;
    eventTitle?: string;
  } | null>(null);
  const [scannedCodes, setScannedCodes] = useState<Set<string>>(new Set());

  const checkInMutation = useMutation(ClubEventService.method.checkIn, {
    onSuccess: (data) => {
      setScanResult({
        success: true,
        message: "Your attendance is recorded.",
        eventTitle: data.eventTitle,
      });
      setShowScanner(false);

      queryClient.setQueryData(
        createConnectQueryKey({
          schema: ClubEventService.method.myStats,
          input: {},
          transport,
          cardinality: "finite",
        }),
        (old) =>
          create(ClubEventServiceMyStatsResponseSchema, {
            totalEvents: (old?.totalEvents ?? 0) + 1,
          }),
      );

      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: ClubEventService.method.myEvents,
          cardinality: undefined,
        }),
      });
      queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: ClubEventService.method.myStats,
          cardinality: undefined,
        }),
      });
    },
    onError: (error) => {
      setScanResult({
        success: false,
        message: errorText(error) || "We couldn't record your check-in.",
      });
      setShowScanner(false);
    },
  });
  const isProcessing = checkInMutation.isPending;

  // Closing the scanner forgets what it saw, so reopening can scan the same
  // code again.
  const [scannerWasOpen, setScannerWasOpen] = useState(showScanner);
  if (showScanner !== scannerWasOpen) {
    setScannerWasOpen(showScanner);
    if (!showScanner) setScannedCodes(new Set());
  }

  const checkInWithCode = (raw: string): string | null => {
    const scanned = parseScannedCode(raw);
    if (scanned.kind === "hackathon") return HACKATHON_CODE_MESSAGE;
    if (scanned.kind === "unknown") return NOT_A_CLUB_CODE_MESSAGE;
    checkInMutation.mutate({ qrCode: scanned.code });
    return null;
  };

  const handleScan = (detectedCodes: { rawValue: string }[]) => {
    if (isProcessing) return;
    const scannedData = detectedCodes?.[0]?.rawValue;
    if (!scannedData || scannedCodes.has(scannedData)) return;
    setScannedCodes((prev) => new Set(prev).add(scannedData));

    const problem = checkInWithCode(scannedData);
    if (problem) {
      setShowScanner(false);
      setScanResult({ success: false, message: problem });
    }
  };

  const modals = (
    <>
      {showScanner && (
        <QRScannerModal
          onClose={() => setShowScanner(false)}
          onScan={handleScan}
          onError={(error) => console.error("Scanner error:", error)}
          isProcessing={isProcessing}
          isPaused={isProcessing}
        />
      )}

      {scanResult && (
        <ScanResultModal
          success={scanResult.success}
          message={scanResult.message}
          eventTitle={scanResult.eventTitle}
          onClose={() => {
            onResultClosed?.(scanResult.success);
            setScanResult(null);
          }}
        />
      )}
    </>
  );

  return {
    openScanner: () => setShowScanner(true),
    scannerOpen: showScanner,
    checkInWithCode,
    isChecking: isProcessing,
    modals,
  };
}
