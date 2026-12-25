import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';

export type Channel = Schemas['Channel'];
export const channelsOptions = () => ({ queryKey: keys.channels, queryFn: () => ok(api.GET('/channels')) });

export const KINDS: Channel['kind'][] = ['email', 'ntfy', 'telegram', 'slack', 'discord', 'webhook'];
/** Settings of every kind, as in internal/notify. */
export const FIELDS: Record<Channel['kind'], { name: string; required?: boolean; secret?: boolean }[]> = {
  email: [{ name: 'to', required: true }, { name: 'from', required: true }, { name: 'host', required: true }, { name: 'port' }, { name: 'username' }, { name: 'password', secret: true }],
  ntfy: [{ name: 'topic', required: true }, { name: 'url' }, { name: 'token', secret: true }],
  telegram: [{ name: 'token', required: true, secret: true }, { name: 'chat_id', required: true }],
  slack: [{ name: 'url', required: true }],
  discord: [{ name: 'url', required: true }],
  webhook: [{ name: 'url', required: true }, { name: 'secret', secret: true }],
};
