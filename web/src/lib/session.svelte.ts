import { api, connectClient, ok } from './api/client.ts';
import { customerOperations, permissions } from './api/permissions.ts';
import type { FeatureName, OperationId, Role, SessionInfo } from './api/types.ts';
import { keys } from './keys.ts';
import { queryClient } from './query.ts';
import { confirmIdentity } from './reauth.svelte.ts';
import { passkeysWork } from './webauthn.ts';

/** Customers have no rank: a list says what they may do. */
type Staff = Exclude<Role, 'customer'>;
const RANK: Record<Staff, number> = { viewer: 0, developer: 1, admin: 2, owner: 3 };

export const sessionOptions = { queryKey: keys.session, queryFn: () => ok(api.GET('/session')), staleTime: Infinity };

/** Mirror of the cached /session answer, so modules and components read it without a query of their own. */
class Session {
  info = $state.raw<SessionInfo>();
  user = $derived(this.info?.user);
  /** Name of the server for titles. */
  hostname = $derived(this.info?.hostname || 'BulwarkCP');
  /** Something that is shown only once is on screen: a new state of the session must not lead away from it. */
  staying = $state(false);
}
export const session = new Session();

queryClient.getQueryCache().subscribe(({ type, query }) => {
  if (type === 'updated' && query.queryKey[0] === keys.session[0]) session.info = query.state.data as SessionInfo | undefined;
});

export const setSession = (info: SessionInfo) => queryClient.setQueryData(keys.session, info);
export const refreshSession = () => queryClient.invalidateQueries({ queryKey: keys.session });

/** A hosting customer, who sees only their own sites and databases. */
export const isCustomer = () => session.user?.role === 'customer';

/** Does the signed-in user have at least this role? Never true for a customer. */
export function can(role: Staff): boolean {
  const own = session.info?.state === 'full' ? session.user?.role : undefined;
  return own !== undefined && own !== 'customer' && RANK[own] >= RANK[role];
}

/** Is the optional feature switched on? */
export function feature(name: FeatureName): boolean {
  return session.info?.features?.includes(name) ?? false;
}

/** May the signed-in user call this operation: role and feature together. Hide what isn't allowed. */
export function allowed(operation: OperationId): boolean {
  const [role = 'user', needs] = (permissions as Record<string, readonly [Staff | 'user', FeatureName?]>)[operation] ?? [];
  if (needs && !feature(needs)) return false;
  if (isCustomer()) return session.info?.state === 'full' && customerOperations.has(operation);
  return can(role === 'user' ? 'viewer' : role);
}

/** Will the server accept a sensitive action now, without asking for the password again? */
export const identityConfirmed = () => (session.info?.reauth_until ?? 0) > Date.now() / 1000 + 5;

/** Passkeys need a host name: they don't work on a panel opened by IP address. */
export const passkeysUsable = () => passkeysWork() && session.info?.passkey_supported !== false;

export async function logout(): Promise<void> {
  await ok(api.POST('/logout'));
  // A full load drops every cached answer of this user.
  location.assign('/login');
}

connectClient({
  csrf: () => session.info?.csrf ?? '',
  confirmIdentity,
  sessionLost: refreshSession,
});
