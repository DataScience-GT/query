import type { Metadata } from "next";

import { ORG_NAME_SPOKEN } from "@query/core";

/**
 * What every page's link preview has in common. A page's `openGraph` replaces
 * the layout's whole object, so a page that sets its own title spreads this in
 * or loses the picture.
 */
export const SHARE = {
  type: "website",
  siteName: ORG_NAME_SPOKEN,
  images: [{ url: "/logo512.png", width: 512, height: 512 }],
} satisfies Metadata["openGraph"];

/** A public page's title, description, canonical path and link preview. */
export function pageMetadata(
  title: string,
  description: string,
  path: string,
): Metadata {
  return {
    title,
    description,
    alternates: { canonical: path },
    openGraph: { ...SHARE, title: `${title} | DS@GT`, description },
  };
}
