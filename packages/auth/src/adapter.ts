import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";
import type { AuthUser } from "@query/contract/gen/query/v1/authjs_pb";
import { backendUrl } from "@query/contract/backend";
import type {
  Adapter,
  AdapterSession,
  AdapterUser,
  VerificationToken,
} from "next-auth/adapters";
import { authService } from "./backend";

const toUser = (user: AuthUser | undefined): AdapterUser | null =>
  user
    ? {
        id: user.id,
        name: user.name ?? null,
        email: user.email,
        emailVerified: user.emailVerified
          ? timestampDate(user.emailVerified)
          : null,
        image: user.image ?? null,
      }
    : null;

const stamp = (date: Date | null | undefined) =>
  date ? timestampFromDate(date) : undefined;

/**
 * The Auth.js adapter over the Go AuthService, or undefined without a backend:
 * Auth.js then falls back to JWT sessions, as it did without a database.
 */
function createAdapter(): Adapter | undefined {
  if (!backendUrl()) return undefined;
  const go = authService();

  return {
    createUser: async (user) => {
      const { user: created } = await go.createUser({
        name: user.name ?? undefined,
        email: user.email,
        emailVerified: stamp(user.emailVerified),
        image: user.image ?? undefined,
      });
      const out = toUser(created);
      if (!out) throw new Error("User was not created");
      return out;
    },
    getUser: async (id) => toUser((await go.getUser({ id })).user),
    // Case-insensitive, and the oldest verified row wins: providers keep the case
    // the address was typed in, so an exact match made a second user.
    getUserByEmail: async (email) =>
      toUser((await go.getUserByEmail({ email })).user),
    getUserByAccount: async ({ provider, providerAccountId }) =>
      toUser((await go.getUserByAccount({ provider, providerAccountId })).user),
    updateUser: async (user) => {
      if (!user.id) throw new Error("No user id.");
      const { user: updated } = await go.updateUser({
        id: user.id,
        name: user.name ?? undefined,
        email: user.email ?? undefined,
        emailVerified: stamp(user.emailVerified),
        image: user.image ?? undefined,
      });
      const out = toUser(updated);
      if (!out) throw new Error("User not found");
      return out;
    },
    linkAccount: async (account) => {
      await go.linkAccount({
        userId: account.userId,
        type: account.type,
        provider: account.provider,
        providerAccountId: account.providerAccountId,
        refreshToken: account.refresh_token,
        accessToken: account.access_token,
        expiresAt: account.expires_at,
        tokenType: account.token_type,
        scope: account.scope,
        idToken: account.id_token,
        sessionState:
          typeof account.session_state === "string"
            ? account.session_state
            : undefined,
      });
    },
    unlinkAccount: async ({ provider, providerAccountId }) => {
      await go.unlinkAccount({ provider, providerAccountId });
    },
    createSession: async (session) => {
      await go.createSession({
        session: {
          sessionToken: session.sessionToken,
          userId: session.userId,
          expires: timestampFromDate(session.expires),
        },
      });
      return session;
    },
    getSessionAndUser: async (sessionToken) => {
      const { session, user } = await go.getSessionAndUser({ sessionToken });
      const out = toUser(user);
      if (!session?.expires || !out) return null;
      return {
        session: {
          sessionToken: session.sessionToken,
          userId: session.userId,
          expires: timestampDate(session.expires),
        },
        user: out,
      };
    },
    updateSession: async (session): Promise<AdapterSession | null> => {
      const { session: updated } = await go.updateSession({
        sessionToken: session.sessionToken,
        expires: stamp(session.expires),
      });
      if (!updated?.expires) return null;
      return {
        sessionToken: updated.sessionToken,
        userId: updated.userId,
        expires: timestampDate(updated.expires),
      };
    },
    deleteSession: async (sessionToken) => {
      await go.deleteSession({ sessionToken });
    },
    createVerificationToken: async (token: VerificationToken) => {
      await go.createVerificationToken({
        token: {
          identifier: token.identifier,
          token: token.token,
          expires: timestampFromDate(token.expires),
        },
      });
      return token;
    },
    // Go deletes and returns the row in one statement, so a link works once.
    useVerificationToken: async ({ identifier, token }) => {
      const { token: used } = await go.useVerificationToken({
        identifier,
        token,
      });
      if (!used?.expires) return null;
      return {
        identifier: used.identifier,
        token: used.token,
        expires: timestampDate(used.expires),
      };
    },
  };
}

export const adapter: Adapter | undefined = createAdapter();
