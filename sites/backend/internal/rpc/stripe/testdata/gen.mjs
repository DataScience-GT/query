// Regenerates webhook-vectors.json and stripe-requests.json from stripe-node, the
// library the TypeScript backend calls Stripe with. The Go tests hold the Go
// webhook check and the Go Stripe requests to what it says. Run from the repo
// root with Node 24:
//   node sites/backend/internal/rpc/stripe/testdata/gen.mjs
import { createServer } from "node:http";
import { createRequire } from "node:module";
import { writeFileSync } from "node:fs";

const require = createRequire(new URL("../../../../../../packages/api/package.json", import.meta.url));
const Stripe = require("stripe");

const here = (name) => new URL(name, import.meta.url);
const SECRET = "whsec_golden";
const T0 = 1_780_000_000;

// ---- webhook signatures ----------------------------------------------------

const probe = new Stripe("sk_test_golden");
const event = JSON.stringify({
  id: "evt_1",
  object: "event",
  type: "checkout.session.completed",
  data: { object: { id: "cs_1", payment_status: "paid", amount_total: 2500 } },
});
const header = (payload, secret = SECRET, timestamp = T0, scheme = "v1") =>
  probe.webhooks.generateTestHeaderString({ payload, secret, timestamp, scheme });
// What stripe-node decides, with the clock held at `receivedAt` seconds.
const verdict = (payload, hdr, secret = SECRET, receivedAt = T0, tolerance = 300) => {
  try {
    probe.webhooks.constructEvent(payload, hdr, secret, tolerance, undefined, receivedAt * 1000);
    return true;
  } catch {
    return false;
  }
};
const v1 = (hdr) => hdr.split(",").find((p) => p.startsWith("v1=")).slice(3);
const unicode = JSON.stringify({ id: "evt_2", object: "event", type: "x", note: "café ☃ 😀\nline two" });

const signed = [
  ["a signed event", event, header(event), SECRET],
  ["a unicode body with a newline", unicode, header(unicode), SECRET],
  ["an empty body", "", header(""), SECRET],
  ["two v1 signatures, the first of a rolled-out secret", event, `t=${T0},v1=${"0".repeat(64)},v1=${v1(header(event))}`, SECRET],
  ["a v0 signature only", event, header(event, SECRET, T0, "v0"), SECRET],
  ["a body changed after signing", event.replace("2500", "100"), header(event), SECRET],
  ["another secret", event, header(event, "whsec_other"), SECRET],
  ["a blank secret", event, header(event, " "), " "],
  ["a header with no timestamp", event, `v1=${v1(header(event))}`, SECRET],
  ["a header that is not key=value pairs", event, "garbage", SECRET],
  ["an empty header", event, "", SECRET],
  ["a signature that is not hex", event, `t=${T0},v1=zz`, SECRET],
].map(([name, payload, hdr, secret]) => ({ name, payload, header: hdr, secret, valid: verdict(payload, hdr, secret) }));

// The signature is the one over the event, signed `age` seconds before it arrived.
const aged = [0, 299, 301, 3600, -3600].map((age) => ({
  age,
  payload: event,
  secret: SECRET,
  valid: verdict(event, header(event, SECRET, T0 - age), SECRET, T0),
}));

writeFileSync(
  here("webhook-vectors.json"),
  JSON.stringify({ secret: SECRET, timestamp: T0, signed, aged }, null, 2) + "\n",
);

// ---- the requests Stripe is called with ------------------------------------

const seen = [];
const server = createServer((req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    const url = new URL(req.url, "http://x");
    const form = [...new URLSearchParams(req.method === "GET" ? url.search : body).entries()];
    form.sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
    seen.push({ method: req.method, path: url.pathname, version: req.headers["stripe-version"], form });
    res.setHeader("content-type", "application/json");
    if (url.pathname === "/v1/checkout/sessions") res.end(JSON.stringify({ id: "cs_1", url: "https://checkout.example/c/1" }));
    else if (url.pathname === "/v1/payment_intents") res.end(JSON.stringify({ id: "pi_1", client_secret: "pi_1_secret" }));
    else if (url.pathname === "/v1/payment_intents/search") res.end(JSON.stringify({ object: "search_result", data: [], has_more: false }));
    else res.end(JSON.stringify({ id: "pi_abc", status: "succeeded", amount: 2500, currency: "usd", metadata: {} }));
  });
});
await new Promise((r) => server.listen(0, "127.0.0.1", r));
const stripe = new Stripe("sk_test_golden", { host: "127.0.0.1", port: server.address().port, protocol: "http", maxNetworkRetries: 0 });

// The same literals as routers/stripe/checkout.ts, with planLabel, priceForCents and
// formatCents written out, since those need nothing the tests do not also pin.
const planLabel = (plan) => (plan === "semester" ? "one semester" : "one year");
const session = (returnUrl, bootcamp, plan, unitAmount, email) =>
  stripe.checkout.sessions.create({
    line_items: [
      {
        price_data: {
          currency: "usd",
          product_data: {
            name: bootcamp ? "DS@GT Membership + Bootcamp" : "DS@GT Membership",
            description: bootcamp
              ? `Membership to Data Science at Georgia Tech for ${planLabel(plan)}, including bootcamp access`
              : `Membership to Data Science at Georgia Tech for ${planLabel(plan)}`,
          },
          unit_amount: unitAmount,
        },
        quantity: 1,
      },
    ],
    mode: "payment",
    success_url: `${returnUrl}?payment=success&session_id={CHECKOUT_SESSION_ID}`,
    cancel_url: `${returnUrl}?payment=cancelled`,
    customer_email: email,
    metadata: { userId: "user_1", bootcamp: bootcamp ? "true" : "false", plan },
  });
const intent = (amount, description, type, plan, bootcamp, email) =>
  stripe.paymentIntents.create({
    amount,
    currency: "usd",
    receipt_email: email,
    description,
    metadata: { userId: "user_1", userEmail: email, type, plan, bootcamp: bootcamp ? "true" : "false" },
    automatic_payment_methods: { enabled: true },
  });

const cases = [];
const record = async (name, run) => {
  const start = seen.length;
  await run();
  cases.push({ name, ...seen[start] });
};
await record("checkout session, annual", () => session("https://datasciencegt.org/portal", false, "annual", 2500, "member@gatech.edu"));
await record("checkout session, semester with the bootcamp", () => session("https://datasciencegt.org/portal", true, "semester", 2500, "member@gatech.edu"));
await record("payment intent, annual", () => intent(2500, "DS@GT Membership — one year ($25.00)", "membership", "annual", false, "member@gatech.edu"));
await record("payment intent, annual with the bootcamp", () => intent(3500, "DS@GT Membership (one year) + Bootcamp ($35.00)", "membership", "annual", true, "member@gatech.edu"));
await record("payment intent, the add-on alone", () => intent(1000, "DS@GT Bootcamp — one semester ($10.00)", "bootcamp_addon", "annual", true, "member@gatech.edu"));
await record("retrieve a payment intent", () => stripe.paymentIntents.retrieve("pi_abc"));
await record("search a user's succeeded intents", () =>
  stripe.paymentIntents.search({ query: "metadata['userId']:'user_1' AND status:'succeeded'", limit: 20 }),
);
server.close();
writeFileSync(here("stripe-requests.json"), JSON.stringify(cases, null, 2) + "\n");
