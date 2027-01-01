"use client";

import type { ComponentProps } from "react";
import { useState } from "react";
import Link from "next/link";

/**
 * A link into the portal. Even Next's usual prefetch asks the database who is
 * signed in, so this waits until someone reaches for it.
 */
export function PortalLink(
  props: Omit<ComponentProps<typeof Link>, "prefetch">,
) {
  const [reached, setReached] = useState(false);
  // Pointer enter covers touch too.
  const reach = () => setReached(true);
  return (
    <Link
      {...props}
      prefetch={reached}
      onPointerEnter={reach}
      onFocus={reach}
    />
  );
}
