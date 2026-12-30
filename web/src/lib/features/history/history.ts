import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { dateTime } from '#lib/format.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import { countryName } from '#lib/features/firewall/countries.ts';
import { queryClient } from '#lib/query.ts';
import type { IconName } from '#lib/ui/icons.ts';
import { fieldName } from './fields.ts';

export type Revision = Schemas['Revision'];
export type Kind = Revision['kind'];
type SettingChange = Schemas['RevisionDetail']['changes'][number];
export type Filter = { kind?: Kind; site?: number; object?: number };

const t = messages('history.words', { site: 'Site', cron: 'Scheduled command', firewall: 'Firewall', stack: 'Stack', settings: 'Panel settings', on: 'On', off: 'Off', empty: 'empty', secret: 'secret, not shown' });
export const KINDS: Record<Kind, IconName> = { site: 'globe', cron: 'calendar-time', stack: 'docker', firewall: 'flame', settings: 'settings' };
export const kindName = (kind: Kind) => t(kind);

/** Address of the page with all changes, limited to one object. */
export const historyOf = (kind: Kind, object?: number) => `/audit/history?kind=${kind}${object ? `&object=${object}` : ''}`;
export const revisionOptions = (id: number) => ({ queryKey: keys.revisions.one(id), queryFn: () => ok(api.GET('/revisions/{id}', { params: { path: { id } } })), staleTime: 0 });

/** The server never keeps the value of a secret. */
const SECRET = '[secret]';
/** One entry of a list, such as "Port: 8080, Protocol: tcp" for the JSON of a firewall rule. */
function entryText(field: string, line: string): string {
  if (field === 'countries' && line) return countryName(line);
  if (!line.startsWith('{')) return line;
  try {
    return Object.entries(JSON.parse(line) as Record<string, unknown>).filter(([, value]) => value !== '' && value !== 0 && !(Array.isArray(value) && !value.length))
      .map(([name, value]) => `${fieldName(name) ?? name}: ${typeof value === 'boolean' ? t(value ? 'on' : 'off') : Array.isArray(value) ? value.join(', ') : String(value)}`).join(', ');
  } catch {
    return line;
  }
}
/** For the comparison of lines, where nothing is no line. A list has one entry on each line. */
export const plainText = (field: string, value: string) => (field === 'compose' || field === 'snippet' ? value : value.split('\n').map((line) => entryText(field, line)).join('\n'));
/** A stored value in words. */
export function valueText(field: string, value: string): string {
  if (value === 'true') return t('on');
  if (value === 'false') return t('off');
  if (value === SECRET) return t('secret');
  if (field === 'once_at' && /^\d+$/.test(value)) return Number(value) ? dateTime(Number(value)) : t('empty');
  return plainText(field, value) || t('empty');
}
/** Lists and long texts are easier to read as the lines that differ. */
export const isLong = (field: string, ...values: string[]) => values.some((value) => /\n|.{81}/.test(valueText(field, value)));
/** Only the rules of the firewall wait for "Apply" and its confirmation; blocked countries and networks change in a job. */
export const mustApply = ({ kind, fields }: Revision) => kind === 'firewall' && fields.includes('rules');

/** What going back would change now: from the present value to the one before. */
export const wayBack = (changes: readonly SettingChange[]) => changes.map(({ field, before, after, later }) => ({ field, from: later ?? after, to: before })).filter(({ from, to }) => from !== to);

/** After going back, everything that shows these settings is out of date. */
export async function refreshAfterUndo(kind: Kind): Promise<void> {
  const stale = { site: [keys.sites.all], cron: [keys.sites.all], firewall: [keys.firewall], stack: [keys.stacks.all], settings: [keys.settings, keys.security, keys.session] }[kind];
  await Promise.all([keys.revisions.all, ...stale].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
}
