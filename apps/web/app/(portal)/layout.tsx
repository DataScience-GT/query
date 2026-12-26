// force-dynamic required: all portal pages use useSession() which needs runtime SessionProvider context
export const dynamic = "force-dynamic";
export const revalidate = 0; // Disable ISR for authenticated pages

import localFont from "next/font/local";
import { Providers } from "./providers";
import { loadPortalBootstrap } from "@/lib/portal-bootstrap.server";
import "@query/ui/portal.css";
import "./liquid-glass.css";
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

export default async function PortalLayout({
  children,
}: {
  children: React.ReactNode;
}) {
  const { session, portal, registrations, navFailed } =
    await loadPortalBootstrap();

  return (
    <Providers session={session}>
      <HydrateClient>
        <div className={`portal-type ${silkscreen.variable}`}>
          {navFailed && <RetryPortalNav />}
          <PortalWrapper
            sections={portalShellSections(portal, registrations)}
          >
            {children}
          </PortalWrapper>
        </div>
      </HydrateClient>
    </Providers>
  );
}
