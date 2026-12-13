"use client";

import { useState } from "react";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { Alert } from "@query/ui/Alert";
import { btnSecondary, fieldHint } from "@query/ui/classes";
import { FormInput } from "@query/ui/FormInput";
import { Skeleton } from "@query/ui/Skeleton";
import { Checkbox } from "@query/ui/Checkbox";
import {
  useQuery,
  useMutation,
  createConnectQueryKey,
  useTransport,
} from "@connectrpc/connect-query";
import {
  PointsService,
  PointsServiceStoreSettingsResponseSchema,
} from "@query/contract/gen/query/v1/points_pb";
import { create } from "@bufbuild/protobuf";
import { useQueryClient } from "@tanstack/react-query";
import { errorText } from "@/lib/rpc/errors";

/**
 * Whether hackers can see the catalog, whether the table is open, and where
 * it is. Visible and open are separate so the catalog can go up the night
 * before; closed is a note for hackers, not a lock on the station.
 */
export function StoreSettings({ hackathonId }: { hackathonId: string }) {
  const readOnly = useReadOnly();
  const queryClient = useQueryClient();
  const transport = useTransport();
  const settings = useQuery(PointsService.method.storeSettings, {
    hackathonId,
  });

  // The field starts from the saved location and is only ours once edited.
  const [location, setLocation] = useState<string | null>(null);

  const update = useMutation(PointsService.method.storeUpdateSettings, {
    onSuccess: (saved, variables) => {
      queryClient.setQueryData(
        createConnectQueryKey({
          schema: PointsService.method.storeSettings,
          input: { hackathonId },
          transport,
          cardinality: "finite",
        }),
        create(PointsServiceStoreSettingsResponseSchema, {
          catalogVisible: saved.catalogVisible,
          open: saved.open,
          location: saved.location,
        }),
      );
      // A toggle saved while the location is half-typed keeps the typing.
      if (variables.location !== undefined) setLocation(null);
    },
  });

  if (!settings.data) {
    return settings.isError ? (
      <Alert>
        {(settings.error ? errorText(settings.error) : "") ||
          "Couldn't load store settings."}
      </Alert>
    ) : (
      <Skeleton className="h-24" />
    );
  }

  const saved = settings.data;
  const locationValue = location ?? saved.location ?? "";
  const locationChanged = locationValue.trim() !== (saved.location ?? "");

  return (
    <div className="space-y-5">
      <div className="flex flex-col gap-1 sm:flex-row sm:flex-wrap sm:gap-x-8">
        <Checkbox
          id={`store-visible-${hackathonId}`}
          checked={saved.catalogVisible}
          disabled={readOnly || update.isPending}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          onChange={(catalogVisible) =>
            update.mutate({ hackathonId, catalogVisible })
          }
          label="Show the catalog to hackers"
        />
        <Checkbox
          id={`store-open-${hackathonId}`}
          checked={saved.open}
          disabled={readOnly || update.isPending}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          onChange={(open) => update.mutate({ hackathonId, open })}
          label="Store is open"
        />
      </div>

      <form
        className="grid max-w-2xl gap-3 sm:grid-cols-[1fr_auto] sm:items-end"
        onSubmit={(e) => {
          e.preventDefault();
          if (!locationChanged) return;
          update.mutate({ hackathonId, location: locationValue });
        }}
      >
        <FormInput
          label="Pickup location"
          id={`store-location-${hackathonId}`}
          type="text"
          maxLength={240}
          value={locationValue}
          onChange={(e) => setLocation(e.target.value)}
          disabled={readOnly}
          placeholder="Main hall, table 3"
          className="min-h-11"
        />
        <button
          type="submit"
          disabled={readOnly || !locationChanged || update.isPending}
          title={readOnly ? READ_ONLY_TITLE : undefined}
          className={`min-h-11 ${btnSecondary}`}
        >
          {update.isPending ? "Saving…" : "Save location"}
        </button>
        <p className={`sm:col-span-2 -mt-1 ${fieldHint}`}>
          Hackers see this under the store on their Points tab. Leave it blank
          to hide it.
        </p>
      </form>

      {update.error && (
        <Alert rule>
          {(update.error ? errorText(update.error) : "") ||
            "Couldn't save store settings."}
        </Alert>
      )}
    </div>
  );
}
