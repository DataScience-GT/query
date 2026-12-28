// force-dynamic required: all portal pages use useSession() which needs runtime SessionProvider context
export const dynamic = "force-dynamic";
export const revalidate = 0; // Disable ISR for authenticated pages

import { Suspense } from "react";
import localFont from "next/font/local";
import { Providers } from "./providers";
import { loadPortalBootstrap } from "@/lib/portal-bootstrap.server";
import "@query/ui/portal.css";
import "./liquid-glass.css";
import { hasSession } from "@/lib/rpc/server";
import { AppThemeProvider } from "@/components/portal/AppThemeProvider";
import { PageLoading } from "@/components/portal/page/PageLoading";
import PortalWrapper from "@/components/portal/PortalWrapper";
import { portalShellSections } from "@/components/portal/portal-nav-sections";
import { HydrateClient } from "@/components/rpc/HydrateClient";
import { RetryPortalNav } from "@/components/portal/RetryPortalNav";

// Silkscreen for the Hacklytics titles: the subset the event site ships,
// fetched only by a page that draws one.
const silkscreen = localFont({
  src: "../../assets/fonts/silkscreen-core.woff2",
  variable: "--font-silkscreen",
  preload: false,
});

async function PortalShell({ children }: { children: React.ReactNode }) {
  const { session, portal, registrations, navFailed } =
    await loadPortalBootstrap();

  return (
    <Providers session={session}>
      <HydrateClient>
        {navFailed && <RetryPortalNav />}
        <PortalWrapper sections={portalShellSections(portal, registrations)}>
          {children}
        </PortalWrapper>
      </HydrateClient>
    </Providers>
  );
}

export default async function PortalLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const shell = <PortalShell>{children}</PortalShell>;

  return (
    <AppThemeProvider
      attribute="class"
      defaultTheme="dark"
      enableSystem={false}
    >
      <div className={`portal-type ${silkscreen.variable}`}>
        {/* The menu and the page wait on the database, which may be asleep, so
            a signed-in visitor gets the frame first. A signed-out one has
            nothing to wait for, and a page's redirect to /login stays a real
            one. */}
        {(await hasSession()) ? (
          <Suspense
            fallback={
              <PortalWrapper>
                <PageLoading />
              </PortalWrapper>
            }
          >
            {shell}
          </Suspense>
        ) : (
          shell
        )}
      </div>
    </AppThemeProvider>
  );
}
