import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';

export type Ssh = Schemas['SshSettings'];
export type SshInput = Schemas['SshInput'];
type Admin = Ssh['admins'][number];

export const sshOptions = () => ({ queryKey: keys.ssh, queryFn: ({ signal }: { signal: AbortSignal }) => ok(api.GET('/system/ssh', { signal })) });
export const inputOf = ({ port, root_login, password_login }: Ssh): SshInput => ({ port, root_login, password_login });

/** Whether an account gets in with these settings. A password is assumed, because nobody can tell from here whether one is set. */
export function canEnter({ user, keys: count }: Admin, { root_login, password_login }: SshInput): boolean {
  if (user === 'root' && root_login !== 'yes') return root_login === 'keys' && count > 0;
  return count > 0 || password_login;
}

/** Any program may listen on a port from here on, also one of a site. A server that has such a port already may keep it. */
export const portTooHigh = (port: number, now: number) => port >= 1024 && port !== now;

export type Effect = 'port' | 'passwordOff' | 'passwordOn' | 'rootNo' | 'rootKeys' | 'rootYes';
/** What a change means, and which accounts it shuts out. Without `someone` nobody who can become root gets in any more. */
export function effectsOf(before: SshInput, after: SshInput, admins: readonly Admin[]) {
  const effects: Effect[] = [];
  if (before.port !== after.port) effects.push('port');
  if (before.password_login !== after.password_login) effects.push(after.password_login ? 'passwordOn' : 'passwordOff');
  // Without passwords, "yes" means no more than "keys".
  const rootOf = ({ root_login, password_login }: SshInput) => (root_login === 'yes' && !password_login ? 'keys' : root_login);
  if (rootOf(before) !== rootOf(after)) effects.push(({ no: 'rootNo', keys: 'rootKeys', yes: 'rootYes' } as const)[rootOf(after)]);
  const entering = admins.filter((admin) => canEnter(admin, after));
  // Switching passwords off needs a key, whatever else is set.
  const someone = entering.length > 0 && (after.password_login || entering.some((admin) => admin.keys > 0));
  return { effects, shutOut: admins.filter((admin) => canEnter(admin, before) && !canEnter(admin, after)).map(({ user }) => user), someone };
}

/** The account to try a change with: one with a key, and not root if there is another. */
export const testUser = (admins: readonly Admin[], input: SshInput): string | undefined =>
  admins.filter((admin) => canEnter(admin, input)).sort((a, b) => Number(b.keys > 0) - Number(a.keys > 0) || Number(a.user === 'root') - Number(b.user === 'root'))[0]?.user;

const LOCAL = /^(localhost|127(\.\d+){3}|\[::1\])$/;
/** A command for the person's own computer. Through a tunnel the page doesn't know the address of the server. */
export function command(program: 'ssh' | 'ssh-copy-id', port: number, user = '<user>', hostname = location.hostname): string {
  const host = LOCAL.test(hostname) ? '<server>' : hostname.replace(/^\[|\]$/g, '');
  return `${program} ${port === 22 ? '' : `-p ${port} `}${user}@${host}`;
}
