import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { bytes, period } from '#lib/format.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import type { IconName } from '#lib/ui/icons.ts';

/** Sites that could have a check of their address and have none, as the server counts them. */
export const unwatched = (sites: readonly Schemas['SiteSummary'][], checks: readonly Schemas['UptimeCheck'][]) =>
  sites.filter(({ id, state }) => state !== 'suspended' && state !== 'trashed' && !checks.some((check) => check.site_id === id && kindOf(check) === 'http'));

export const uptimeOptions = () => ({ queryKey: keys.uptime, queryFn: () => ok(api.GET('/uptime')) });

/** Offered distances between two checks, in seconds. A check with another one keeps it. */
const INTERVALS = [60, 300, 900, 3600, 21_600, 86_400];
export const intervalsWith = (current: number) => [...new Set([...INTERVALS, current])].sort((a, b) => a - b);

type Check = Schemas['UptimeCheck'];
export type Kind = NonNullable<Check['kind']>;
export type Options = Schemas['UptimeOptions'];
export const KINDS: Record<Kind, { icon: IconName; interval_s: number }> = { http: { icon: 'globe', interval_s: 300 }, tcp: { icon: 'plug', interval_s: 300 }, certificate: { icon: 'certificate', interval_s: 86_400 }, file: { icon: 'file', interval_s: 3600 } };
/** As the server has them for a check that names none. */
export const ALERT_AFTER = 3;
export const WARN_DAYS = 14;

const t = messages('uptime.kinds', {
  http: 'Web page', tcp: 'Port', certificate: 'Certificate', file: 'File',
  looks: 'looks for “{keyword}”', days: 'warns one day before it ends|warns {count} days before it ends', age: 'at most {age} old', atLeast: 'at least {size}', atMost: 'at most {size}',
});
export const kindOf = ({ kind }: Pick<Check, 'kind'>): Kind => kind ?? 'http';
export const kindName = (kind: Kind) => t(kind);

/** Kind of a check and what it asks for: "File, at most 1 day old". */
export function describeCheck(check: Pick<Check, 'kind' | 'keyword' | 'options'>): string {
  const kind = kindOf(check);
  const { warn_days = WARN_DAYS, max_age_minutes: age, min_bytes: min, max_bytes: max } = check.options ?? {};
  const asked = {
    http: [check.keyword && t('looks', { keyword: check.keyword })], tcp: [], certificate: [t('days', { count: warn_days })],
    file: [age && t('age', { age: period(age * 60) }), min && t('atLeast', { size: bytes(min) }), max && t('atMost', { size: bytes(max) })],
  }[kind];
  return [t(kind), ...asked.filter(Boolean)].join(', ');
}

const HOST = String.raw`(?:[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?|\[[\da-f:.]+\])`;
const isPort = (port: string | undefined) => port === undefined || (Number(port) >= 1 && Number(port) <= 65_535);
/** A first look at what is checked; the server decides. */
export function looksRight(kind: Kind, target: string): boolean {
  if (kind === 'http') return /^https?:\/\/[^/\s]+/.test(target);
  if (kind === 'file') return target !== '' && !target.startsWith('/') && !target.endsWith('/') && !target.split('/').includes('..');
  const [found, port] = new RegExp(`^${HOST}(?::(\\d{1,5}))?$`, 'i').exec(target) ?? [];
  return found !== undefined && isPort(port) && (kind === 'certificate' || port !== undefined);
}
