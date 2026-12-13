// The client address, from the right-hand end of X-Forwarded-For. The
// left-hand entries are whatever the caller sent, so reading `[0]` lets them
// pick their own bucket (rotate the header, get a fresh one every request) or
// pin a bucket to a victim's address. Only entries our proxies appended are
// trustworthy, and those are at the end.
export class ClientIpResolver {
  // Logged once per instance so the hop count can be checked against reality.
  // Getting it wrong is silent both ways: too few and a CDN address becomes
  // everyone's bucket; too many and the value is caller-supplied.
  private logged = false;

  constructor(
    private readonly trustedProxyHops = Number(
      process.env.TRUSTED_PROXY_HOPS ?? 1,
    ),
  ) {}

  resolve(forwardedFor: string | null | undefined): string {
    const parts = (forwardedFor ?? "")
      .split(",")
      .map((part) => part.trim())
      .filter(Boolean);

    if (!this.logged && parts.length > 0) {
      this.logged = true;
      console.log(
        `[Security] x-forwarded-for has ${parts.length} entr${parts.length === 1 ? "y" : "ies"}; TRUSTED_PROXY_HOPS=${this.trustedProxyHops} selects index ${Math.max(0, parts.length - 1 - this.trustedProxyHops)}. Expect hops = entries - 1.`,
      );
    }

    if (parts.length === 0) return "unknown";

    const index = Math.max(0, parts.length - 1 - this.trustedProxyHops);
    return parts[index] ?? parts[parts.length - 1] ?? "unknown";
  }
}

const resolver = new ClientIpResolver();

export const resolveClientIp = (forwardedFor: string | null | undefined) =>
  resolver.resolve(forwardedFor);
