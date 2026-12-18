import { redirect } from "next/navigation";

import CheckinPage from "./CheckinPage";

export const metadata = { title: "Club" };

/**
 * Club check-in moved into the Club page. A bare /checkin goes there; with a
 * `?code=` (the link the door QR encodes) this page shows a confirm screen, and
 * the person's tap on "Check in" records the attendance, then lands them on
 * /club.
 */
export default async function Page({
  searchParams,
}: {
  searchParams: Promise<{ [key: string]: string | string[] | undefined }>;
}) {
  const raw = (await searchParams).code;
  const code = (Array.isArray(raw) ? raw[0] : raw)?.trim();
  if (!code) redirect("/club#checkin");

  return <CheckinPage code={code} />;
}
