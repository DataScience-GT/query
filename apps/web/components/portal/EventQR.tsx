"use client";

import { useState } from "react";
import { clubCheckInUrl } from "@/components/portal/club-checkin-code";
import { QRCodeModal } from "@/components/portal/QRCodeModal";
import { errorText } from "@/lib/rpc/errors";
import { createConnectQueryKey, useMutation } from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";

type QREvent = {
  id: string;
  title: string;
  qrCode: string;
  checkInEnabled: boolean;
  currentCheckIns: number;
  maxCheckIns: number | null;
};

/**
 * The door QR for an event: render it, download it, regenerate it. Shared by
 * the Club events page and the bootcamp admin page, which manage different events
 * through the same code.
 *
 * Render `modal` somewhere in the page and call `show(event)` from a button.
 */
export function useEventQR() {
  const queryClient = useQueryClient();

  const [shownEvent, setShownEvent] = useState<QREvent | null>(null);
  const [qrCodeDataURL, setQrCodeDataURL] = useState("");
  // The QR encoder is fetched on demand, so the press has to say it is working.
  const [generatingFor, setGeneratingFor] = useState<string | null>(null);

  const [encodeError, setEncodeError] = useState<string | null>(null);

  const show = async (event: QREvent) => {
    setGeneratingFor(event.qrCode);
    setEncodeError(null);
    try {
      // ~240KB, and only needed once somebody asks to see a QR. Loading it up
      // front put it in the bundle of the page admins open most.
      const { default: QRCode } = await import("qrcode");
      // A link, so a phone camera opens the check-in page; `show` only runs
      // from a click, so `window` is there.
      const url = await QRCode.toDataURL(
        clubCheckInUrl(window.location.origin, event.qrCode),
        {
          width: 400,
          margin: 3,
          color: { dark: "#000000", light: "#ffffff" },
        },
      );
      setQrCodeDataURL(url);
      setShownEvent(event);
    } catch (err) {
      console.error("Error generating QR code:", err);
      setEncodeError("Couldn't make the QR code");
    } finally {
      setGeneratingFor(null);
    }
  };

  const regenerateQRMutation = useMutation(
    ClubEventService.method.regenerateQR,
    {
      onSuccess: ({ event: updatedEvent }) => {
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: ClubEventService.method.listAll,
            cardinality: undefined,
          }),
        });
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.attendance,
            cardinality: undefined,
          }),
        });
        if (updatedEvent) {
          void show({
            ...updatedEvent,
            currentCheckIns: updatedEvent.currentCheckIns ?? 0,
            maxCheckIns: updatedEvent.maxCheckIns ?? null,
          });
        }
      },
    },
  );

  const error = regenerateQRMutation.error
    ? errorText(regenerateQRMutation.error)
    : encodeError;

  const hide = () => {
    setShownEvent(null);
    setEncodeError(null);
    regenerateQRMutation.reset();
  };

  const download = () => {
    const link = document.createElement("a");
    link.download = `${shownEvent?.title || "event"}-qr.png`;
    link.href = qrCodeDataURL;
    link.click();
  };

  const modal = shownEvent ? (
    <QRCodeModal
      event={shownEvent}
      qrCodeDataURL={qrCodeDataURL}
      onClose={hide}
      error={error}
      onDownload={download}
      onRegenerate={() =>
        regenerateQRMutation.mutate({ eventId: shownEvent.id })
      }
      isRegenerating={regenerateQRMutation.isPending}
    />
  ) : null;

  return {
    show,
    /** The qrCode currently being encoded, for a button's busy state. */
    generatingFor,
    /** Close the QR, e.g. when its event is deleted. */
    hide,
    /** For the page to show; the open QR shows its own. */
    error: shownEvent ? null : error,
    modal,
  };
}
