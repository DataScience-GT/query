"use client";

import { SessionProvider } from "next-auth/react";
import { QueryClientProvider } from "@tanstack/react-query";
import type { Session } from "next-auth";
import { useState } from "react";
import { createAppQueryClient } from "@/lib/query-client";
import { RpcProvider } from "@/lib/rpc/client";
import { ConfirmHost } from "@query/ui/ConfirmDialog";
import { AppThemeProvider } from "@/components/portal/AppThemeProvider";

export function Providers({
  children,
  session,
}: {
  children: React.ReactNode;
  session?: Session;
}) {
  const [queryClient] = useState(() => createAppQueryClient());

  return (
    <AppThemeProvider attribute="class" defaultTheme="dark" enableSystem={false}>
      <SessionProvider basePath="/api/auth" session={session}>
        <QueryClientProvider client={queryClient}>
          <RpcProvider>{children}</RpcProvider>
          <ConfirmHost />
        </QueryClientProvider>
      </SessionProvider>
    </AppThemeProvider>
  );
}
