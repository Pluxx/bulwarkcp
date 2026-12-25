import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { ensureIdentity } from '#lib/session.svelte.ts';
import { choosesSites } from './roles.ts';

type User = Schemas['User'];
type Access = Schemas['UserUpdate'];
/** Only what the person changed; the rest stays as the server has it. */
export type AccessChange = { [K in keyof Access]?: Access[K] | undefined };

export const usersOptions = () => ({ queryKey: keys.users, queryFn: () => ok(api.GET('/users')) });

export function accessOf(user: User, change: AccessChange): Access {
  const role = change.role ?? user.role;
  const limits = change.customer ?? user.customer?.limits;
  return { role, disabled: change.disabled ?? user.disabled, site_ids: choosesSites(role) ? (change.site_ids ?? user.site_ids) : [], ...(role === 'customer' && limits && { customer: limits }) };
}

/** The API replaces the whole access, so it is read again first. The question for the identity comes before that, because it can take minutes. */
export async function saveAccess(user: User, change: AccessChange): Promise<void> {
  await ensureIdentity();
  const users = await queryClient.fetchQuery({ ...usersOptions(), staleTime: 0 });
  await ok(api.PUT('/users/{id}', { params: { path: { id: user.id } }, body: accessOf(users.find(({ id }) => id === user.id) ?? user, change) }));
}
