"use client";

import { useRef, useState } from "react";
import { Minus, Plus, QrCode } from "lucide-react";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { Alert } from "@query/ui/Alert";
import {
  body,
  btnPrimary,
  btnSecondary,
  fieldLabel,
  itemTitle,
  label,
  meta,
  status,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";
import { QRScannerModal } from "@/components/portal/QRScannerModal";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { pointsLabel } from "@/components/hackathon/points/format";
import { ParticipantSearch } from "./ParticipantSearch";
import { readPass } from "./pass";
import { useStoreItems } from "./StoreItems";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { PointsService } from "@query/contract/gen/query/v1/points_pb";
import { useQueryClient } from "@tanstack/react-query";
import { errorText } from "@/lib/rpc/errors";
import { Code } from "@connectrpc/connect";
import type { ConnectError } from "@connectrpc/connect";

const MAX_QUANTITY = 20;

// Only a refusal the server wrote ends the sale. A failed fetch (it keeps the
// browser's error as its cause) or a gateway timeout may hide a sale that went
// through, so the retry keeps its id.
const answered = (error: ConnectError) =>
  error.cause === undefined && error.code !== Code.Unavailable;

/**
 * One sale at the store table: find the buyer by pass or by name, pick an
 * item and a quantity, record it. The server re-checks everything inside one
 * transaction; this screen only keeps the obvious refusals from being sent.
 */
export function SaleStation({ hackathonId }: { hackathonId: string }) {
  const readOnly = useReadOnly();
  const queryClient = useQueryClient();

  const [buyerId, setBuyerId] = useState<string | null>(null);
  const [itemId, setItemId] = useState<string | null>(null);
  const [quantity, setQuantity] = useState(1);
  const [scanning, setScanning] = useState(false);
  const [scanError, setScanError] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string } | null>(
    null,
  );

  // The sale's id is made in this browser and is the server's idempotency
  // key. It is kept while the same sale is retried, so a response lost on bad
  // venue wifi replays the sale that went through instead of charging twice,
  // and replaced as soon as the buyer, item, quantity or price changes.
  const attempt = useRef<{ fields: string; id: string } | null>(null);

  const items = useStoreItems(hackathonId);
  const buyer = useQuery(
    PointsService.method.storeLookupParticipant,
    { hackathonId, participantId: buyerId ?? "" },
    { enabled: !!buyerId, refetchInterval: 10_000 },
  );

  const purchase = useMutation(PointsService.method.storePurchase, {
    onSuccess: (result) => {
      attempt.current = null;
      const sale = result.purchase;
      if (!sale || !result.balance) return;
      const what =
        sale.quantity > 1
          ? `${sale.quantity} × ${sale.itemName}`
          : sale.itemName;
      setOutcome({
        ok: true,
        text: result.replayed
          ? `Already recorded: ${what} for ${sale.participantName}. Nothing was charged twice.`
          : `Sold ${what} to ${sale.participantName} for ${pointsLabel(sale.total)}. ${pointsLabel(result.balance.available)} left.`,
      });
      setItemId(null);
      setQuantity(1);
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: PointsService.method.storeItems,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: PointsService.method.storePurchases,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: PointsService.method.storeLookupParticipant,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: PointsService.method.adminLeaderboard,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
    },
    onError: (error) => {
      // An answer from the server means the transaction rolled back, so the
      // next press is a new sale. Only a lost response keeps the id.
      if (answered(error)) attempt.current = null;
      setOutcome({
        ok: false,
        text: errorText(error) || "The sale did not go through.",
      });
      void queryClient.invalidateQueries({
        queryKey: createConnectQueryKey({
          schema: PointsService.method.storeItems,
          input: { hackathonId },
          cardinality: undefined,
        }),
      });
    },
  });

  const chooseBuyer = (id: string) => {
    setBuyerId(id);
    setOutcome(null);
    setScanError(null);
  };

  const handleScan = (codes: { rawValue: string }[]) => {
    const raw = codes[0]?.rawValue;
    if (!raw) return;
    const pass = readPass(raw, hackathonId);
    setScanning(false);
    if ("error" in pass) {
      setScanError(pass.error);
      return;
    }
    chooseBuyer(pass.participantId);
  };

  const catalog = (items.data?.items ?? []).filter((item) => !item.archived);
  const item = catalog.find((row) => row.id === itemId) ?? null;
  const itemGone = (row: (typeof catalog)[number]) =>
    row.stock === undefined ? row.soldOut : row.stock < 1;
  const maxQuantity = Math.min(MAX_QUANTITY, item?.stock ?? MAX_QUANTITY);
  const total = item ? item.price * quantity : 0;
  const available = buyer.data?.balance?.available ?? 0;
  const buyerReady = buyer.data?.registrationStatus === "checked_in";
  const short = item ? Math.max(0, total - available) : 0;

  const canSell =
    !readOnly &&
    !!buyer.data &&
    buyerReady &&
    !!item &&
    !itemGone(item) &&
    quantity <= maxQuantity &&
    short === 0 &&
    !purchase.isPending;

  const submit = () => {
    if (!buyer.data || !item || !canSell) return;
    const input = {
      hackathonId,
      participantId: buyer.data.id,
      itemId: item.id,
      quantity,
      unitPrice: item.price,
    };
    const fields = JSON.stringify(input);
    if (attempt.current?.fields !== fields) {
      attempt.current = { fields, id: crypto.randomUUID() };
    }
    setOutcome(null);
    purchase.mutate({ ...input, purchaseId: attempt.current.id });
  };

  return (
    <section className="space-y-6">
      {scanning && (
        <QRScannerModal
          onClose={() => setScanning(false)}
          onScan={handleScan}
          onError={(e: unknown) => console.error(e)}
        />
      )}

      <div>
        <h3 className={itemTitle}>Record a sale</h3>
        <p className={`mt-1 ${body}`}>
          Find the buyer, pick what they are taking, record it.
        </p>
      </div>

      {/* 1. Buyer */}
      <div className="space-y-3">
        <p className={label}>Buyer</p>
        {buyerId ? (
          <div className="flex flex-wrap items-start justify-between gap-3 border-l-2 border-l-accent pl-3">
            {buyer.data ? (
              <div className="min-w-0">
                <p className="truncate text-[17px] font-semibold text-[var(--text-primary)]">
                  {buyer.data.name}
                </p>
                <p className={`flex flex-wrap gap-x-3 ${meta}`}>
                  <span className="truncate">{buyer.data.email}</span>
                  <StatusBadge status={buyer.data.registrationStatus} />
                </p>
                <p className="mt-1 text-[15px] tabular-nums text-[var(--text-primary)]">
                  {pointsLabel(buyer.data.balance?.available ?? 0)} to spend
                </p>
                {!buyerReady && (
                  <p className="mt-1 text-[13px] text-[var(--warning)]">
                    Not checked in at the registration desk, so they cannot
                    spend points yet.
                  </p>
                )}
              </div>
            ) : buyer.isError ? (
              <Alert>
                {(buyer.error ? errorText(buyer.error) : "") ||
                  "Couldn't load this buyer."}
              </Alert>
            ) : (
              <Skeleton className="h-14 w-56" />
            )}
            <button
              type="button"
              onClick={() => {
                setBuyerId(null);
                setOutcome(null);
              }}
              className={`min-h-11 ${btnSecondary}`}
            >
              Change buyer
            </button>
          </div>
        ) : (
          <div className="space-y-3">
            <button
              type="button"
              onClick={() => {
                setScanError(null);
                setScanning(true);
              }}
              disabled={readOnly}
              title={readOnly ? READ_ONLY_TITLE : undefined}
              className={`min-h-11 w-full sm:w-auto ${btnSecondary}`}
            >
              <QrCode size={16} strokeWidth={1.75} aria-hidden="true" />
              Scan their pass
            </button>
            {scanError && <Alert>{scanError}</Alert>}
            <ParticipantSearch
              hackathonId={hackathonId}
              label="Or search by name or email"
              onSelect={(match) => chooseBuyer(match.id)}
            />
          </div>
        )}
      </div>

      {/* 2. Item and quantity */}
      <fieldset className="min-w-0 space-y-3">
        <legend className={label}>Item</legend>
        {items.isLoading ? (
          <Skeleton className="h-32" />
        ) : catalog.length === 0 ? (
          <EmptyState>
            Nothing to sell yet. Add items under Items below.
          </EmptyState>
        ) : (
          <ul className="border-t border-[var(--border-subtle)]">
            {catalog.map((row) => {
              const gone = itemGone(row);
              const selected = row.id === itemId;
              return (
                <li key={row.id}>
                  <label
                    className={`flex min-h-11 items-center gap-3 border-b border-[var(--border-subtle)] px-1 py-2.5 transition-colors ${
                      gone
                        ? "cursor-not-allowed opacity-60"
                        : "cursor-pointer hover:bg-[var(--bg-secondary)]"
                    } ${selected ? "bg-[var(--accent-dim)]" : ""}`}
                  >
                    <input
                      type="radio"
                      name="sale-item"
                      value={row.id}
                      checked={selected}
                      disabled={gone}
                      onChange={() => {
                        setItemId(row.id);
                        setQuantity(1);
                        setOutcome(null);
                      }}
                      className="h-4 w-4 accent-[var(--accent)]"
                    />
                    <span className="min-w-0 flex-1 truncate text-[15px] text-[var(--text-primary)]">
                      {row.name}
                    </span>
                    <span
                      className={`w-16 shrink-0 text-right tabular-nums ${meta}`}
                    >
                      {gone ? (
                        <span className={status("neutral")}>Sold out</span>
                      ) : row.stock !== undefined ? (
                        `${row.stock} left`
                      ) : null}
                    </span>
                    <span className="w-12 shrink-0 text-right text-[15px] tabular-nums text-[var(--text-primary)]">
                      {row.price.toLocaleString("en-US")}
                    </span>
                  </label>
                </li>
              );
            })}
          </ul>
        )}
      </fieldset>

      {item && (
        <div className="flex flex-wrap items-end gap-6">
          <div>
            <p className={fieldLabel} id="sale-quantity-label">
              Quantity
            </p>
            <div
              role="group"
              aria-labelledby="sale-quantity-label"
              className="flex items-center gap-1"
            >
              <button
                type="button"
                aria-label="One fewer"
                disabled={quantity <= 1}
                onClick={() => setQuantity((q) => Math.max(1, q - 1))}
                className={`h-11 w-11 px-0 ${btnSecondary}`}
              >
                <Minus size={16} strokeWidth={1.75} aria-hidden="true" />
              </button>
              <span
                aria-live="polite"
                className="w-10 text-center text-[20px] font-semibold tabular-nums text-[var(--text-primary)]"
              >
                {quantity}
              </span>
              <button
                type="button"
                aria-label="One more"
                disabled={quantity >= maxQuantity}
                onClick={() => setQuantity((q) => Math.min(maxQuantity, q + 1))}
                className={`h-11 w-11 px-0 ${btnSecondary}`}
              >
                <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
              </button>
            </div>
          </div>
          <div className="pb-2">
            <p className="text-[17px] font-semibold tabular-nums text-[var(--text-primary)]">
              {pointsLabel(total)}
            </p>
            {itemGone(item) ? (
              <Alert size={13}>
                Sold out since you picked it. Pick something else.
              </Alert>
            ) : quantity > maxQuantity ? (
              <Alert size={13} className="tabular-nums">
                Only {maxQuantity} left. Lower the quantity.
              </Alert>
            ) : (
              buyer.data && (
                <p
                  className={`tabular-nums ${short > 0 ? "text-[13px] text-[var(--danger)]" : meta}`}
                >
                  {short > 0
                    ? `${pointsLabel(short)} short`
                    : `Leaves ${pointsLabel(available - total)}`}
                </p>
              )
            )}
          </div>
        </div>
      )}

      <div className="space-y-3">
        <button
          type="button"
          onClick={submit}
          disabled={!canSell}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          className={`min-h-11 w-full sm:w-auto ${btnPrimary}`}
        >
          {purchase.isPending
            ? "Recording…"
            : purchase.isError && !answered(purchase.error)
              ? "Try again"
              : "Record sale"}
        </button>
        {outcome &&
          (outcome.ok ? (
            <p role="status" className="text-[15px] text-[var(--success)]">
              {outcome.text}
            </p>
          ) : (
            <Alert>{outcome.text}</Alert>
          ))}
      </div>
    </section>
  );
}
