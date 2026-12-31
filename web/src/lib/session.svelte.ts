import { tick } from 'svelte';
import { api, CancelledError, connectClient, ok } from './api/client.ts';
import { customerOperations, permissions } from './api/permissions.ts';
import type { FeatureName, OperationId, Role, SessionInfo } from './api/types.ts';
import { emails } from './emails.svelte.ts';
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
  /** Not reactive: a component that goes away would count with the value from before. */
  #holds = 0;
  /** This page belongs to somebody who is gone: nothing of it is shown until the next one has loaded. */
  leaving = $state(false);

  /** Keeps this page as it is until the answer is called. */
  stay(): () => void {
    this.#holds++;
    this.staying = true;
    let held = true;
    return () => {
      if (!held) return;
      held = false;
      if (--this.#holds > 0) return;
      this.staying = false;
      this.info = queryClient.getQueryData<SessionInfo>(keys.session);
    };
  }
}
export const session = new Session();

const OWNER = 'bcp.user';
/** Whose data this page holds. Stays after the session has ended, so that the same person can go on where they were. */
let owner: number | undefined;

/** Everything of ours in the storage of this tab belongs to one person. */
function clearTab(): void {
  try {
    for (const key of Object.keys(sessionStorage)) if (key.startsWith('bcp.')) sessionStorage.removeItem(key);
  } catch {
    // blocked storage holds nothing
  }
}

/** False when the page holds the data of somebody else. */
function claim(id: number): boolean {
  if (owner !== undefined) return owner === id;
  owner = id;
  try {
    if (sessionStorage.getItem(OWNER) === String(id)) return true;
    clearTab(); // left by the person before the last full load
    sessionStorage.setItem(OWNER, String(id));
  } catch {
    // blocked storage holds nothing
  }
  return true;
}

/** Loads a clean page: the cache, conversations, terminals and passwords in memory end with this one. */
export async function startClean(path: string): Promise<void> {
  if (session.leaving) return;
  session.leaving = true;
  clearTab();
  await tick(); // components that would ask about unsaved work are gone first
  location.replace(path);
}

queryClient.getQueryCache().subscribe(({ type, query }) => {
  if (type !== 'updated' || query.queryKey[0] !== keys.session[0]) return;
  const info = query.state.data as SessionInfo | undefined;
  // Without an id the person still owes the second factor.
  if (info?.user?.id && !claim(info.user.id)) return void startClean('/');
  if (session.staying && !info?.user?.id) return; // the parts of the page would go with the person
  session.info = info;
  emails.minutes = info?.email_minutes ?? 5;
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

const permissionOf = (operation: OperationId) => (permissions as Record<string, readonly [Staff | 'user', FeatureName?]>)[operation] ?? [];

/** May the signed-in user call this operation: role and feature together. Hide what isn't allowed. */
export function allowed(operation: OperationId): boolean {
  const [, needs] = permissionOf(operation);
  return (!needs || feature(needs)) && mayCall(operation);
}

/** The role alone, for a page that explains its feature while that is off. */
export function mayCall(operation: OperationId): boolean {
  const [role = 'user'] = permissionOf(operation);
  if (isCustomer()) return session.info?.state === 'full' && customerOperations.has(operation);
  return can(role === 'user' ? 'viewer' : role);
}

/** Will the server accept a sensitive action now, without asking for the password again? */
const identityConfirmed = () => (session.info?.reauth_until ?? 0) > Date.now() / 1000 + 5;

/** For links to files that need a confirmation: a browser would save the refusal as the file. */
export async function confirmDownload(event: MouseEvent & { currentTarget: HTMLAnchorElement }): Promise<void> {
  if (identityConfirmed()) return;
  event.preventDefault();
  const link = event.currentTarget;
  if (await confirmIdentity()) link.click();
}

/** Asks for the identity before the work starts, unless the server will accept it anyway. */
export async function ensureIdentity(): Promise<void> {
  if (!identityConfirmed() && !(await confirmIdentity())) throw new CancelledError();
}

/** Passkeys need a host name: they don't work on a panel opened by IP address. */
export const passkeysUsable = () => passkeysWork() && session.info?.passkey_supported !== false;

export async function logout(): Promise<void> {
  await ok(api.POST('/logout'));
  await startClean('/login');
}

connectClient({
  csrf: () => session.info?.csrf ?? '',
  confirmIdentity,
  sessionLost: async () => {
    await refreshSession();
    return !session.leaving;
  },
});
