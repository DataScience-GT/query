"use client";

import { useEffect } from "react";

/** Wakes the database while the visitor reads. See app/api/wake/route.ts. */
export default function WakeBackend() {
  useEffect(() => {
    fetch("/api/wake", { priority: "low" }).catch(() => undefined);
  }, []);
  return null;
}
