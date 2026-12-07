// Names the Next server and the Go service agree on. Go's copy of the header
// names is sites/backend/internal/auth/headers.go, and a Go test fails when the
// two differ.

/** The Auth.js session token. Go reads the session row it names. */
export const SESSION_HEADER = "x-query-session";

/** The judging guest cookie's value. */
export const JUDGE_GUEST_HEADER = "x-query-judge-guest";

/** The caller's address, resolved from X-Forwarded-For by the Next server. */
export const CLIENT_IP_HEADER = "x-query-client-ip";

/** Every header above starts with this. The proxy drops any a browser sends. */
export const IDENTITY_HEADER_PREFIX = "x-query-";

/** Auth.js's session cookie: the first name on https, the second on http. */
export const SECURE_SESSION_COOKIE = "__Secure-authjs.session-token";
export const PLAIN_SESSION_COOKIE = "authjs.session-token";

/** The cookie that admits a judge through a room link. */
export const JUDGE_GUEST_COOKIE = "query_judging_guest";
