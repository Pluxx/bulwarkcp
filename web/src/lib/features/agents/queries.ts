import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';

export type ChangeSet = Schemas['ChangeSet'];
export type Agent = Schemas['Agent'];

/** The newest 50, of one state or of all. */
export const changesOptions = (state: ChangeSet['state'] | '' = '') => ({ queryKey: keys.changeSets.list(state), queryFn: () => ok(api.GET('/change-sets', { params: { query: state ? { state } : {} } })) });
/** Also one that is no longer among the newest. */
export const changeOptions = (id: number) => ({ queryKey: keys.changeSets.one(id), queryFn: () => ok(api.GET('/change-sets/{id}', { params: { path: { id } } })) });
export const agentsOptions = () => ({ queryKey: keys.agents.list, queryFn: () => ok(api.GET('/agents')) });

export const tierName = messages('agents.tiers', { observe: 'Only looks', reversible: 'Everyday action', change: 'Changes something', destructive: 'Deletes or overwrites data' });
