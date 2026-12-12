import { createClient } from "@connectrpc/connect";
import {
  backendUrl,
  createBackendTransport,
  INTERNAL_PREFIX,
} from "@query/contract/backend";
import { AuthService } from "@query/contract/gen/query/v1/authjs_pb";
import { SignInService } from "@query/contract/gen/query/v1/signin_pb";

/** How long a call to Go waits. Sign-in is interactive, so a stuck call fails soon. */
const TIMEOUT_MS = 15_000;

let client: ReturnType<typeof createClient<typeof AuthService>> | undefined;

/**
 * The Go service every Auth.js database touch goes through (internal only: the
 * call carries the service identity, never a browser's). Throws a Connect
 * Unavailable error when BACKEND_URL is not set.
 */
export function authService() {
  client ??= createClient(
    AuthService,
    createBackendTransport({
      baseUrl: backendUrl(),
      prefix: INTERNAL_PREFIX,
      timeoutMs: TIMEOUT_MS,
    }),
  );
  return client;
}

let signIn: ReturnType<typeof createClient<typeof SignInService>> | undefined;

/** SignInService, on the same internal transport: claims a paid payment after a sign-in. */
export function signInService() {
  signIn ??= createClient(
    SignInService,
    createBackendTransport({
      baseUrl: backendUrl(),
      prefix: INTERNAL_PREFIX,
      timeoutMs: TIMEOUT_MS,
    }),
  );
  return signIn;
}
