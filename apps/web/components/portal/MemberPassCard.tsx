"use client";

import { useState } from "react";
import { QRFrame } from "@/components/portal/page/QRFrame";
import { errorText } from "@/lib/rpc/errors";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { QRCodeSVG } from "qrcode.react";

import { MemberService } from "@query/contract/gen/query/v1/member_pb";
import { Alert } from "@query/ui/Alert";
import { btnDanger, btnSecondary, itemTitle, meta } from "@query/ui/classes";
import { Modal } from "@query/ui/Modal";

/**
 * The member's own pass, full screen, for an officer to scan at a club event
 * door. Opened from "Show my pass" on the Club page, so the code is large and
 * the rest of the page is out of the way.
 */
export function MemberPassCard({ onClose }: { onClose: () => void }) {
  const queryClient = useQueryClient();
  const [confirmRotate, setConfirmRotate] = useState(false);

  const pass = useQuery(MemberService.method.myPass);
  const rotate = useMutation(MemberService.method.rotatePass, {
    onSuccess: async () => {
      setConfirmRotate(false);
      await queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: MemberService.method.myPass,
          cardinality: undefined,
        }),
      });
    },
  });

  const mine = pass.data?.pass;
  const code = mine?.passCode;
  const name = mine ? `${mine.firstName} ${mine.lastName}`.trim() : null;

  return (
    <Modal onClose={onClose} maxWidth="sm" label="Member pass">
      <div className="flex flex-col items-center text-center">
        <h2 className={itemTitle}>Member pass</h2>
        <p className={`${meta} mt-1.5 mb-5 max-w-xs leading-relaxed`}>
          Show this at the door and an officer scans it. Turn your screen
          brightness up.
        </p>

        {pass.isLoading ? (
          <div className="h-[272px] w-[272px] rounded-[var(--radius-sm)] bg-[var(--bg-secondary)]" />
        ) : code ? (
          <>
            <QRFrame size="md">
              <QRCodeSVG
                value={code}
                size={240}
                level="H"
                fgColor="#000000"
                bgColor="#ffffff"
                title="Your member pass"
              />
            </QRFrame>
            {name && (
              <p className="mt-4 text-[17px] font-semibold text-[var(--text-primary)]">
                {name}
              </p>
            )}
          </>
        ) : (
          <p className="max-w-xs text-[15px] text-[var(--text-muted)]">
            Your pass appears here once you have a member profile.
          </p>
        )}

        {code && (
          <div className="mt-6 w-full border-t border-[var(--border-subtle)] pt-5">
            {confirmRotate ? (
              <div className="space-y-3">
                <p className="text-[13px] text-[var(--warning)]">
                  The old pass stops working immediately.
                </p>
                <div className="flex justify-center gap-2">
                  <button
                    type="button"
                    onClick={() => rotate.mutate({})}
                    disabled={rotate.isPending}
                    className={`min-h-11 ${btnDanger}`}
                  >
                    {rotate.isPending ? "Rotating…" : "Rotate pass"}
                  </button>
                  <button
                    type="button"
                    onClick={() => setConfirmRotate(false)}
                    className={`min-h-11 ${btnSecondary}`}
                  >
                    Cancel
                  </button>
                </div>
              </div>
            ) : (
              <>
                <button
                  type="button"
                  onClick={() => setConfirmRotate(true)}
                  className="inline-flex min-h-11 items-center text-[13px] font-semibold text-[var(--text-muted)] underline underline-offset-4 transition-colors hover:text-[var(--text-primary)]"
                >
                  Rotate pass
                </button>
                <p className={`${meta} mx-auto max-w-xs`}>
                  Use if someone else has a photo of your pass.
                </p>
              </>
            )}

            {rotate.error && (
              <Alert size={13} className="mt-3">
                {errorText(rotate.error)}
              </Alert>
            )}
          </div>
        )}

        <button
          type="button"
          onClick={onClose}
          className={`mt-5 min-h-11 w-full ${btnSecondary}`}
        >
          Close
        </button>
      </div>
    </Modal>
  );
}
