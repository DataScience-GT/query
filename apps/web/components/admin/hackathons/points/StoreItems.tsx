"use client";

import React, { useState } from "react";
import { Plus } from "lucide-react";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { Alert } from "@query/ui/Alert";
import {
  btnDanger,
  btnInk,
  btnSecondary,
  fieldHint,
  fieldLabel,
  input,
  itemTitle,
  meta,
  status,
} from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";
import { FormTextarea } from "@query/ui/FormTextarea";
import { pointsLabel } from "@/components/hackathon/points/format";
import { Checkbox } from "@query/ui/Checkbox";
import { confirmDialog } from "@query/ui/ConfirmDialog";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
} from "@connectrpc/connect-query";
import { PointsService } from "@query/contract/gen/query/v1/points_pb";
import { useQueryClient } from "@tanstack/react-query";
import type { PointsServiceStoreItemsResponse } from "@query/contract/gen/query/v1/points_pb";
import { errorText } from "@/lib/rpc/errors";
import { Code } from "@connectrpc/connect";

type Item = PointsServiceStoreItemsResponse["items"][number];

type ItemForm = {
  name: string;
  description: string;
  price: string;
  stock: string;
  soldOut: boolean;
  displayOrder: string;
};

const emptyForm: ItemForm = {
  name: "",
  description: "",
  price: "",
  stock: "",
  soldOut: false,
  displayOrder: "0",
};

function formFrom(item: Item): ItemForm {
  return {
    name: item.name,
    description: item.description ?? "",
    price: String(item.price),
    stock: item.stock === undefined ? "" : String(item.stock),
    soldOut: item.soldOut,
    displayOrder: String(item.displayOrder),
  };
}

/** Counted down to zero, or switched off by hand while nobody counts. */
function soldOut(item: Item): boolean {
  return item.stock === undefined ? item.soldOut : item.stock < 1;
}

/** The store's polled catalog, shared with the sale station (same key). */
export function useStoreItems(hackathonId: string) {
  return useQuery(
    PointsService.method.storeItems,
    { hackathonId, includeArchived: true },
    { refetchInterval: 10_000 },
  );
}

/**
 * The catalog: add, edit, sold out, archive, order. Edits carry the revision
 * the form opened at; a sale bumps it too, so the server refuses a form that
 * would write an old stock count over one that changed while it was open.
 */
export function StoreItems({ hackathonId }: { hackathonId: string }) {
  const readOnly = useReadOnly();
  const queryClient = useQueryClient();
  const items = useStoreItems(hackathonId);

  const [editing, setEditing] = useState<
    { itemId: null } | { itemId: string; revision: number } | null
  >(null);
  const [form, setForm] = useState<ItemForm>(emptyForm);
  const [rowError, setRowError] = useState<{
    itemId: string | undefined;
    message: string;
  } | null>(null);

  const refresh = () =>
    void queryClient.invalidateQueries({
      queryKey: createConnectQueryKey({
        schema: PointsService.method.storeItems,
        input: { hackathonId },
        cardinality: undefined,
      }),
    });

  const close = () => {
    setEditing(null);
    setForm(emptyForm);
  };

  const create = useMutation(PointsService.method.storeCreateItem, {
    onSuccess: () => {
      refresh();
      close();
    },
  });
  const update = useMutation(PointsService.method.storeUpdateItem, {
    onSuccess: () => {
      refresh();
      close();
    },
  });
  // Archive, restore and the sold-out switch, from the row.
  const quickUpdate = useMutation(PointsService.method.storeUpdateItem, {
    onSuccess: refresh,
    onError: (error, variables) => {
      setRowError({
        itemId: variables.itemId,
        message: errorText(error) || "Couldn't change this item.",
      });
      refresh();
    },
  });
  const remove = useMutation(PointsService.method.storeDeleteItem, {
    onSuccess: refresh,
    onError: (error, variables) =>
      setRowError({
        itemId: variables.itemId,
        message: errorText(error) || "Couldn't delete this item.",
      }),
  });

  const openCreate = () => {
    create.reset();
    update.reset();
    setForm(emptyForm);
    setEditing({ itemId: null });
  };

  const openEdit = (item: Item) => {
    create.reset();
    update.reset();
    setForm(formFrom(item));
    setEditing({ itemId: item.id, revision: item.revision });
  };

  // After a refusal: the form takes the item as it is now, and the
  // organiser's edits go, since they were made against something else.
  const reloadEditing = async () => {
    if (!editing?.itemId) return;
    const fresh = await items.refetch();
    const item = fresh.data?.items.find((row) => row.id === editing.itemId);
    if (item) openEdit(item);
    else close();
  };

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    const stock = form.stock.trim() === "" ? undefined : Number(form.stock);
    const fields = {
      name: form.name,
      description: form.description,
      price: Number(form.price),
      soldOut: form.soldOut,
      displayOrder: Number(form.displayOrder) || 0,
    };
    if (editing?.itemId) {
      update.mutate({
        hackathonId,
        itemId: editing.itemId,
        revision: editing.revision,
        ...fields,
        // Blank stops counting; a number counts down from it.
        stock:
          stock === undefined
            ? { case: "stockUncounted", value: {} }
            : { case: "stockCount", value: stock },
      });
    } else {
      create.mutate({ hackathonId, ...fields, stock });
    }
  };

  const all = items.data?.items ?? [];
  const editedNow =
    editing?.itemId != null
      ? all.find((row) => row.id === editing.itemId)
      : undefined;
  // Known before saving, from the poll: a sale or another organiser moved it.
  const changedUnderneath =
    !!editing?.itemId &&
    !!editedNow &&
    editedNow.revision !== editing.revision;
  const formError = create.error ?? update.error;
  const conflict = update.error?.code === Code.AlreadyExists;
  const pending = create.isPending || update.isPending;
  const counted = form.stock.trim() !== "";

  return (
    <div className="space-y-6">
      <div className="flex flex-col items-start justify-between gap-4 sm:flex-row sm:items-end">
        <div>
          <h3 className={itemTitle}>Items</h3>
          <p className={`mt-1 ${meta}`}>
            {all.filter((row) => !row.archived).length} in the catalog
            {all.some((row) => row.archived)
              ? ` · ${all.filter((row) => row.archived).length} archived`
              : ""}
          </p>
        </div>
        <button
          type="button"
          onClick={openCreate}
          disabled={readOnly}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          className={btnSecondary}
        >
          <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
          New item
        </button>
      </div>

      {editing && (
        <section className="border-y border-[var(--border-subtle)] py-6">
          <h4 className="mb-5 text-[17px] font-semibold text-[var(--text-primary)]">
            {editing.itemId ? `Edit ${editedNow?.name ?? "item"}` : "New item"}
          </h4>
          <form onSubmit={submit} className="max-w-3xl space-y-5">
            <div className="grid grid-cols-1 gap-4 md:grid-cols-[1fr_10rem]">
              <div>
                <label htmlFor="store-item-name" className={fieldLabel}>
                  Name
                </label>
                <input
                  id="store-item-name"
                  type="text"
                  required
                  maxLength={120}
                  value={form.name}
                  onChange={(e) => setForm({ ...form, name: e.target.value })}
                  placeholder="Hacklytics T-shirt"
                  className={input}
                />
              </div>
              <div>
                <label htmlFor="store-item-price" className={fieldLabel}>
                  Price in points
                </label>
                <input
                  id="store-item-price"
                  type="number"
                  inputMode="numeric"
                  required
                  min={0}
                  step={1}
                  value={form.price}
                  onChange={(e) => setForm({ ...form, price: e.target.value })}
                  className={`tabular-nums ${input}`}
                />
              </div>
            </div>

            <FormTextarea
              label="Description (optional)"
              id="store-item-description"
              rows={2}
              maxLength={2000}
              value={form.description}
              onChange={(e) =>
                setForm({ ...form, description: e.target.value })
              }
              placeholder="Sizes S to XL, while they last"
            />

            <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
              <FormInput
                label="Stock (optional)"
                id="store-item-stock"
                type="number"
                inputMode="numeric"
                min={0}
                step={1}
                value={form.stock}
                onChange={(e) => setForm({ ...form, stock: e.target.value })}
                className="tabular-nums"
                hint="Leave blank if nobody is counting. Counted stock goes down with each sale and sells out at zero."
              />
              <FormInput
                label="Position"
                id="store-item-order"
                type="number"
                inputMode="numeric"
                min={0}
                step={1}
                value={form.displayOrder}
                onChange={(e) =>
                  setForm({ ...form, displayOrder: e.target.value })
                }
                className="tabular-nums"
                hint="Lower numbers come first in the catalog."
              />
            </div>

            <div>
              <Checkbox
                id="store-item-sold-out"
                checked={!counted && form.soldOut}
                disabled={counted}
                onChange={(next) => setForm({ ...form, soldOut: next })}
                label="Sold out"
              />
              <p className={`-mt-1 ${fieldHint}`}>
                {counted
                  ? "Counted stock sells out on its own at zero."
                  : "For items nobody is counting: switch on when the last one goes."}
              </p>
            </div>

            {changedUnderneath && !formError && (
              <p className="border-l-2 border-[var(--warning)] pl-3 text-[15px] text-[var(--warning)]">
                This item changed since you opened it, by a sale or another
                organizer. Saving will be refused; reload it first.
              </p>
            )}

            {formError && (
              <div className="flex flex-wrap items-center gap-3 border-l-2 border-[var(--danger)] pl-3">
                <Alert>
                  {(formError ? errorText(formError) : "") ||
                    "Couldn't save this item."}
                </Alert>
                {conflict && (
                  <button
                    type="button"
                    onClick={() => void reloadEditing()}
                    className={btnSecondary}
                  >
                    Reload item
                  </button>
                )}
              </div>
            )}

            <div className="flex items-center gap-3 pt-1">
              <button
                type="submit"
                disabled={readOnly || pending}
                title={readOnly ? READ_ONLY_TITLE : undefined}
                className={btnInk}
              >
                {pending
                  ? "Saving…"
                  : editing.itemId
                    ? "Save changes"
                    : "Add item"}
              </button>
              {changedUnderneath && (
                <button
                  type="button"
                  onClick={() => void reloadEditing()}
                  className={btnSecondary}
                >
                  Reload item
                </button>
              )}
              <button type="button" onClick={close} className={btnSecondary}>
                Cancel
              </button>
            </div>
          </form>
        </section>
      )}

      {items.isLoading ? (
        <Skeleton className="h-32" />
      ) : items.isError && !items.data ? (
        <Alert>
          {(items.error ? errorText(items.error) : "") ||
            "Couldn't load the catalog."}{" "}
          It retries every few seconds.
        </Alert>
      ) : all.length === 0 ? (
        <EmptyState className="border-t border-[var(--border-subtle)] pt-5">
          No items yet. Add the first one; hackers see it once the catalog is
          shown.
        </EmptyState>
      ) : (
        <ul className="border-t border-[var(--border-subtle)]">
          {all.map((item) => (
            <li
              key={item.id}
              className={`border-b border-[var(--border-subtle)] py-4 ${
                editing?.itemId === item.id
                  ? "border-l-2 border-l-accent pl-4"
                  : ""
              }`}
            >
              <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
                <div className="min-w-0 flex-1">
                  <p className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                    <span
                      className={`text-[15px] font-semibold ${item.archived ? "text-[var(--text-muted)]" : "text-[var(--text-primary)]"}`}
                    >
                      {item.name}
                    </span>
                    {item.archived ? (
                      <span className={status("neutral")}>Archived</span>
                    ) : (
                      soldOut(item) && (
                        <span className={status("warning")}>Sold out</span>
                      )
                    )}
                  </p>
                  <p className={`mt-0.5 tabular-nums ${meta}`}>
                    {pointsLabel(item.price)} ·{" "}
                    {item.stock === undefined
                      ? "Stock not counted"
                      : `${item.stock} left`}{" "}
                    · Position {item.displayOrder}
                  </p>
                  {item.description && (
                    <p className={`mt-0.5 line-clamp-1 ${meta}`}>
                      {item.description}
                    </p>
                  )}
                </div>
                <div className="flex shrink-0 flex-wrap items-center gap-2">
                  <button
                    type="button"
                    onClick={() => openEdit(item)}
                    disabled={readOnly}
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={btnSecondary}
                  >
                    Edit
                  </button>
                  {item.stock === undefined && !item.archived && (
                    <button
                      type="button"
                      onClick={() => {
                        setRowError(null);
                        quickUpdate.mutate({
                          hackathonId,
                          itemId: item.id,
                          revision: item.revision,
                          soldOut: !item.soldOut,
                        });
                      }}
                      disabled={readOnly || quickUpdate.isPending}
                      title={readOnly ? READ_ONLY_TITLE : undefined}
                      className={btnSecondary}
                    >
                      {item.soldOut ? "Back in stock" : "Mark sold out"}
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={() => {
                      setRowError(null);
                      quickUpdate.mutate({
                        hackathonId,
                        itemId: item.id,
                        revision: item.revision,
                        archived: !item.archived,
                      });
                    }}
                    disabled={readOnly || quickUpdate.isPending}
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={btnSecondary}
                  >
                    {item.archived ? "Restore" : "Archive"}
                  </button>
                  <button
                    type="button"
                    onClick={async () => {
                      if (
                        !(await confirmDialog(
                          `Delete ${item.name}? This cannot be undone. Items that have sold can only be archived.`,
                        ))
                      )
                        return;
                      setRowError(null);
                      remove.mutate({ hackathonId, itemId: item.id });
                    }}
                    disabled={readOnly || remove.isPending}
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={btnDanger}
                  >
                    Delete
                  </button>
                </div>
              </div>
              {rowError?.itemId === item.id && (
                <Alert size={13} rule className="mt-3">
                  {rowError.message}
                </Alert>
              )}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
