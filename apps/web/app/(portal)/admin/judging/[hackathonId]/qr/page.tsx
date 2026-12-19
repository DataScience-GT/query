"use client";

import Link from "next/link";
import { useParams } from "next/navigation";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { QRFrame } from "@/components/portal/page/QRFrame";
import { errorText } from "@/lib/rpc/errors";
import { useIsClient } from "@/lib/use-is-client";
import { useQuery } from "@connectrpc/connect-query";
import { Printer } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { createPortal } from "react-dom";

import type { JudgingAdminServiceListRoomsResponse } from "@query/contract/gen/query/v1/judging_admin_pb";
import { JudgingAdminService } from "@query/contract/gen/query/v1/judging_admin_pb";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  btnPrimary,
  btnSecondary,
  meta,
  object,
  textLink,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

type Room = JudgingAdminServiceListRoomsResponse["rooms"][number];

// Every live room and table QR, ready to print for each door or each table's
// judges. The portal's sidebar and header would print too, so the sheet
// that prints is a copy mounted straight under <body>, and the print
// stylesheet hides everything else. Paper is white whatever the screen theme.
const PRINT_CSS = `
@media print {
  @page { margin: 16mm; }
  body { background: #ffffff !important; }
  body > :not(.judging-qr-print) { display: none !important; }
  .judging-qr-print { display: block !important; color: #000000; }
}
`;

export default function RoomQrSheetPage() {
  const params = useParams<{ hackathonId: string }>();
  const hackathonId = params?.hackathonId ?? "";
  const isClient = useIsClient();

  const overview = useQuery(
    JudgingAdminService.method.overview,
    { hackathonId },
    { enabled: !!hackathonId },
  );
  const rooms = useQuery(
    JudgingAdminService.method.listRooms,
    { hackathonId },
    { enabled: !!hackathonId },
  );

  const active = (rooms.data?.rooms ?? []).filter((r) => !r.archivedAt);
  const printable = active.filter((r) => r.link);
  const missing = active.filter((r) => !r.link);
  const edition = overview.data?.hackathon?.name ?? "";

  return (
    <main className={adminPage}>
      <style>{PRINT_CSS}</style>
      <PageHeader
        variant="admin"
        back={{ href: `/admin/judging/${hackathonId}#rooms`, label: "Rooms" }}
        title="Judging QR"
        dek="One room or table per page. Tape each room's sheet by its door, and hand each table's to its judges rather than leaving it on the table: teams sit there, and anyone who scans a code can judge."
        actions={
          <button
            type="button"
            onClick={() => window.print()}
            disabled={printable.length === 0}
            className={btnPrimary}
          >
            <Printer size={16} strokeWidth={1.75} aria-hidden="true" />
            Print{" "}
            {printable.length === 1 ? "1 sheet" : `${printable.length} sheets`}
          </button>
        }
      />

      {rooms.isLoading ? (
        <div className="grid gap-6 sm:grid-cols-2" aria-busy="true">
          <Skeleton className="h-96" />
          <Skeleton className="h-96" />
        </div>
      ) : rooms.isError ? (
        <div className="flex flex-col items-start gap-4">
          <Alert rule>
            {(rooms.error ? errorText(rooms.error) : "") ||
              "Could not load the rooms and tables."}
          </Alert>
          <button
            type="button"
            onClick={() => rooms.refetch()}
            className={btnSecondary}
          >
            Try again
          </button>
        </div>
      ) : printable.length === 0 ? (
        <EmptyState
          action={
            <Link
              href={`/admin/judging/${hackathonId}#rooms`}
              className={textLink}
            >
              Open Rooms
            </Link>
          }
        >
          No room or table has a QR link yet. Generate links in Rooms, then come
          back to print.
        </EmptyState>
      ) : (
        <>
          {missing.length > 0 && (
            <p className={`mb-6 ${meta}`}>
              Not on the sheet, no QR link yet:{" "}
              {missing.map((r) => r.name).join(", ")}.
            </p>
          )}
          <ul className="grid gap-6 sm:grid-cols-2">
            {printable.map((room) => (
              <li key={room.id} className={`${object} p-6`}>
                <Sheet room={room} edition={edition} size={200} />
              </li>
            ))}
          </ul>
        </>
      )}

      {isClient &&
        printable.length > 0 &&
        createPortal(
          <div className="judging-qr-print hidden">
            {printable.map((room) => (
              <section
                key={room.id}
                className="break-inside-avoid break-after-page pt-8 text-center"
              >
                <Sheet room={room} edition={edition} size={320} print />
              </section>
            ))}
          </div>,
          document.body,
        )}
    </main>
  );
}

function Sheet({
  room,
  edition,
  size,
  print,
}: {
  room: Room;
  edition: string;
  size: number;
  print?: boolean;
}) {
  if (!room.link) return null;
  const where = [room.buildingName, room.challengeLabel]
    .filter(Boolean)
    .join(" · ");
  return (
    <div className={`flex flex-col ${print ? "items-center" : ""}`}>
      <p
        className={
          print
            ? "text-[14pt]"
            : "text-[13px] font-semibold text-[var(--text-subtle)]"
        }
      >
        {edition ? `${edition} judging` : "Judging"}
      </p>
      <p
        className={`font-[family-name:var(--font-display)] leading-tight font-semibold ${
          print
            ? "mt-2 text-[40pt]"
            : "mt-1 text-[28px] text-[var(--text-primary)]"
        }`}
      >
        {room.name}
      </p>
      {where && (
        <p
          className={
            print
              ? "mt-1 text-[16pt]"
              : "mt-1 text-[15px] text-[var(--text-muted)]"
          }
        >
          {where}
        </p>
      )}
      <QRFrame size={print ? "md" : "sm"} className={print ? "mt-10" : "mt-5"}>
        <QRCodeSVG
          value={room.link.url}
          size={size}
          level="M"
          fgColor="#000000"
          bgColor="#ffffff"
          title={`Guest judge QR code for ${room.name}`}
        />
      </QRFrame>
      <p className={print ? "mt-10 text-[14pt]" : `mt-4 ${meta}`}>
        Judges: scan with your phone camera to join this {room.kind}.
      </p>
      <p className={print ? "mt-2 text-[12pt]" : `mt-1 ${meta}`}>
        Club judges: sign in on your phone before scanning.
      </p>
    </div>
  );
}
