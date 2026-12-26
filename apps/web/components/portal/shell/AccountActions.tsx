"use client";

import { useIsClient } from "@/lib/use-is-client";
import { LogOut, Moon, Sun } from "lucide-react";
import { signOut } from "next-auth/react";
import { useTheme } from "next-themes";

/** Drawn once the browser knows the stored theme. */
export function ThemeToggle({ className }: { className: string }) {
  const { theme, setTheme } = useTheme();
  const isClient = useIsClient();
  if (!isClient) return null;
  const Icon = theme === "dark" ? Sun : Moon;
  return (
    <button
      type="button"
      onClick={() => setTheme(theme === "dark" ? "light" : "dark")}
      className={className}
    >
      <Icon className="h-[22px] w-[22px] shrink-0" strokeWidth={1.8} />
      {theme === "dark" ? "Light theme" : "Dark theme"}
    </button>
  );
}

export function SignOutButton({ className }: { className: string }) {
  return (
    <button
      type="button"
      onClick={() => signOut({ callbackUrl: "/login" })}
      className={className}
    >
      <LogOut className="h-[22px] w-[22px] shrink-0" strokeWidth={1.8} />
      Sign out
    </button>
  );
}
