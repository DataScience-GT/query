import { headers } from "next/headers";
import { redirect } from "next/navigation";
import {
  auth,
  discordLoginEnabled,
  emailSignInLimited,
} from "@query/auth";
import { UserService } from "@query/contract/gen/query/v1/user_pb";
import { load } from "@/lib/rpc/server";
import { safeCallback } from "@/lib/safe-callback";
import Image from "next/image";
import { mastRule, pageDek, pageTitle } from "@query/ui/classes";
import logo from "@/assets/images/dsgt/apple-touch-icon.png";
import LoginActions from "./LoginActions";

export const metadata = { title: "Sign in" };

/**
 * In-app browsers (Instagram, Facebook, TikTok, Line) that Google refuses to
 * sign anybody into: its OAuth page rejects embedded webviews with
 * "disallowed_useragent". Hackers arrive from social links, so the page has to
 * say so before they tap a button that cannot work.
 */
const IN_APP_BROWSER = /Instagram|FBAN|FBAV|TikTok|musical_ly|Line\//;

/**
 * Where a signed-in visitor with no destination of their own belongs. Judges
 * who are not staff go to the judging page. A failed lookup falls through to
 * the dashboard rather than leaving the visitor stuck here.
 */
async function roleHome() {
  try {
    const portal = await load(UserService.method.getPortalContext, {});
    return portal.isJudge && !portal.isAdmin ? "/judge" : "/dashboard";
  } catch {
    return "/dashboard";
  }
}

export default async function LoginPage({
  searchParams,
}: {
  searchParams: Promise<{ callbackUrl?: string | string[] }>;
}) {
  const { callbackUrl: rawCallback } = await searchParams;
  const callbackUrl = safeCallback(
    Array.isArray(rawCallback) ? rawCallback[0] : rawCallback,
  );

  // Asked before the session is awaited, so the two waits overlap.
  const emailLimited = emailSignInLimited();

  // An explicit destination wins over the role default: somebody sent here by
  // a page that asked them to sign in wants to land back on it, not on a
  // dashboard that says nothing about why they signed in.
  const session = await auth();
  if (session?.user) redirect(callbackUrl ?? (await roleHome()));

  const inAppBrowser = IN_APP_BROWSER.test(
    (await headers()).get("user-agent") ?? "",
  );

  return (
    <main className="min-h-[calc(100vh-4rem)] flex items-center px-5 sm:px-8 md:px-12">
      <div className="mx-auto grid w-full max-w-4xl grid-cols-1 lg:grid-cols-2 gap-10 lg:gap-16 py-10 lg:py-14 items-center">
        <div>
          <div className={`flex items-center gap-3 ${mastRule}`}>
            <Image
              src={logo}
              alt=""
              width={32}
              height={32}
              className="h-8 w-8 shrink-0 object-contain"
            />
            <p className="text-[13px] font-semibold text-[var(--text-primary)]">
              DS@GT
            </p>
          </div>
          <h1 className={`mt-10 ${pageTitle}`}>
            Query<span className="text-accent">.</span>
          </h1>
          <p className={pageDek}>
            The portal for Data Science at Georgia Tech, for members, hackers,
            judges and volunteers. No membership is needed to apply to a
            hackathon.
          </p>
        </div>

        <LoginActions
          callbackUrl={callbackUrl}
          discord={discordLoginEnabled()}
          inAppBrowser={inAppBrowser}
          emailLimited={await emailLimited}
        />
      </div>
    </main>
  );
}
