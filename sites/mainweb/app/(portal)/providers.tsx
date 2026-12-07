"use client";

import { SessionProvider } from "next-auth/react";
import {
  HydrationBoundary,
  QueryClientProvider,
} from "@tanstack/react-query";
import type { DehydratedState } from "@tanstack/react-query";
import type { Session } from "next-auth";
import { httpBatchLink } from "@trpc/client";
import { useState } from "react";
import superjson from "superjson";
import { trpc } from "@/lib/trpc";
import { createAppQueryClient } from "@/lib/query-client";
import { RpcProvider } from "@/lib/rpc/client";
import { ConfirmHost } from "@query/ui/ConfirmDialog";
import { AppThemeProvider } from "@/components/portal/AppThemeProvider";

export function Providers({
  children,
  session,
  state,
}: {
  children: React.ReactNode;
  session?: Session;
  state?: DehydratedState;
}) {
  const [queryClient] = useState(() => createAppQueryClient());

  const [trpcClient] = useState(() =>
    trpc.createClient({
      links: [
        httpBatchLink({
          url: "/api/trpc",
          transformer: superjson,
        }),
      ],
    }),
  );

  return (
    <AppThemeProvider attribute="class" defaultTheme="dark" enableSystem={false}>
      <SessionProvider basePath="/api/auth" session={session}>
        <trpc.Provider client={trpcClient} queryClient={queryClient}>
          <QueryClientProvider client={queryClient}>
            <RpcProvider>
              <HydrationBoundary state={state}>{children}</HydrationBoundary>
            </RpcProvider>
            <ConfirmHost />
          </QueryClientProvider>
        </trpc.Provider>
      </SessionProvider>
    </AppThemeProvider>
  );
}
