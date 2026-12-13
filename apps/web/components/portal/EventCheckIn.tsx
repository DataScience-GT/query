"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { create } from "@bufbuild/protobuf";
import { errorText } from "@/lib/rpc/errors";
import { QRScannerModal } from "@/components/portal/QRScannerModal";
import { ScanResultModal } from "@/components/portal/ScanResultModal";
import {
  useMutation,
  createConnectQueryKey,
  useTransport,
} from "@connectrpc/connect-query";
import {
  ClubEventService,
  ClubEventServiceMyStatsResponseSchema,
} from "@query/contract/gen/query/v1/club_event_pb";
import { useQueryClient } from "@tanstack/react-query";

// A hackathon event poster is a link to this site's own check-in page, not a
// club event code. Returns where that page is, or null for anything else.
function hackathonCheckInPath(scanned: string): string | null {
  try {
    const url = new URL(scanned);
    if (url.origin !== window.location.origin) return null;
    return /^\/hackathons\/[^/]+\/checkin\/?$/.test(url.pathname)
      ? `${url.pathname}${url.search}`
      : null;
  } catch {
    return null;
  }
}

/**
 * Self check-in at an event door: scan the event QR, record attendance for the
 * signed-in user. Open to everyone signed in, member or not, so it is shared
 * by the Club Portal and /checkin.
 *
 * Render `modals` somewhere in the page and call `openScanner` from a button.
 */
export function useEventCheckIn() {
  const queryClient = useQueryClient();
  const transport = useTransport();
  const router = useRouter();

  const [showScanner, setShowScanner] = useState(false);
  const [scanResult, setScanResult] = useState<{
    success: boolean;
    message: string;
    eventTitle?: string;
  } | null>(null);
  const [isPaused, setIsPaused] = useState(false);
  const [isProcessing, setIsProcessing] = useState(false);
  const [scannedCodes, setScannedCodes] = useState<Set<string>>(new Set());

  const checkInMutation = useMutation(ClubEventService.method.checkIn, {
    onSuccess: async (data) => {
      setScanResult({
        success: true,
        message: "Your attendance is recorded.",
        eventTitle: data.eventTitle,
      });
      setShowScanner(false);
      setIsProcessing(false);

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
      setIsProcessing(false);
    },
  });

  // Closing the scanner forgets what it saw, so reopening can scan the same
  // code again.
  const [scannerWasOpen, setScannerWasOpen] = useState(showScanner);
  if (showScanner !== scannerWasOpen) {
    setScannerWasOpen(showScanner);
    if (!showScanner) setScannedCodes(new Set());
  }

  const handleScan = async (detectedCodes: { rawValue: string }[]) => {
    if (isProcessing || !detectedCodes || detectedCodes.length === 0) return;
    const scannedData = detectedCodes[0]?.rawValue;
    if (!scannedData) return;
    if (scannedCodes.has(scannedData)) return;
    setScannedCodes((prev) => new Set(prev).add(scannedData));
    const hackathonPath = hackathonCheckInPath(scannedData);
    if (hackathonPath) {
      setShowScanner(false);
      router.push(hackathonPath);
      return;
    }
    setIsPaused(true);
    setIsProcessing(true);
    try {
      await checkInMutation.mutateAsync({ qrCode: scannedData });
    } catch (error) {
      console.error("Check-in error:", error);
    } finally {
      // Re-arm for the next code; otherwise the scanner takes one per load.
      setIsProcessing(false);
      setIsPaused(false);
    }
  };

  const modals = (
    <>
      {showScanner && (
        <QRScannerModal
          onClose={() => {
            setShowScanner(false);
            setIsPaused(false);
          }}
          onScan={handleScan}
          onError={(error) => console.error("Scanner error:", error)}
          isProcessing={isProcessing}
          isPaused={isPaused}
        />
      )}

      {scanResult && (
        <ScanResultModal
          success={scanResult.success}
          message={scanResult.message}
          eventTitle={scanResult.eventTitle}
          onClose={() => setScanResult(null)}
        />
      )}
    </>
  );

  return {
    openScanner: () => setShowScanner(true),
    scannerOpen: showScanner,
    modals,
  };
}
