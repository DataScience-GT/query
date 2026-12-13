import { forward } from "@/lib/rpc/forward";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/**
 * Stripe calls this URL, and the dashboard keeps pointing at it. The signature
 * covers the raw body, so the body goes to Go as it came, with the header that
 * signs it. Go verifies the signature, records the payment, grants the
 * membership and answers Stripe, and what it answers is what Stripe gets.
 */
export function POST(req: Request) {
  return forward(req, "/webhooks/stripe", {
    headers: ["content-type", "stripe-signature"],
  });
}
