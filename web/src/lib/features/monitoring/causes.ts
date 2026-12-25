import { bytes, metric, number } from '#lib/format.ts';
import { messages } from '#lib/i18n/index.ts';
import { allowed } from '#lib/session.svelte.ts';
import type { Metric } from './series.ts';

const t = messages('monitoring.causes', { processes: 'Processes', sites: 'Largest sites', of: '{used} of {max} ({share} %)' });

/** Where to look for what fills or slows down the server. */
export function causeOf(group: Metric['group']): { href: string; label: string } | undefined {
  if (group === 'disk') return { href: '/sites?sort=disk', label: t('sites') };
  if ((group === 'cpu' || group === 'memory') && allowed('listProcesses')) return { href: '/system/processes', label: t('processes') };
  return undefined;
}

/** "212 of 476 GiB (45 %)" where the most is known and not in the unit anyway. */
export function amount(value: number, { unit, max }: Pick<Metric, 'unit' | 'max'>): string {
  if (unit !== 'bytes' || !max) return metric(value, unit);
  const [used, total] = [bytes(value), bytes(max)];
  const same = used.split(' ')[1] === total.split(' ')[1];
  return t('of', { used: same ? used.split(' ')[0]! : used, max: total, share: number((value / max) * 100) });
}
