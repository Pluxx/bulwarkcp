import type { Limits } from '#lib/features/customer/limits.ts';
import { messages } from '#lib/i18n/index.ts';

const t = messages('users.limitErrors', { range: 'Enter a whole number from {min} to {max}.', storage: 'Enter 0 or more.' });

type Amount = 'sites' | 'databases' | 'memory_mb' | 'cpu_percent';
/** As in the form: storage in GB, and null while a field is empty. */
export type LimitDraft = Record<Amount | 'storage', number | null> & Pick<Limits, 'shell'>;
export const LIMIT_RANGES: Record<Amount, readonly [number, number]> = { sites: [0, 1000], databases: [0, 1000], memory_mb: [64, 262_144], cpu_percent: [5, 6400] };
export const LIMIT_FIELDS = ['customer', 'customer.sites', 'customer.databases', 'customer.disk_mb', 'customer.memory_mb', 'customer.cpu_percent'];

const SUGGESTED: Limits = { sites: 5, databases: 5, disk_mb: 10 * 1024, memory_mb: 512, cpu_percent: 100, shell: false };
export const toLimitDraft = ({ disk_mb, ...limits }: Limits = SUGGESTED): LimitDraft => ({ ...limits, storage: Math.round((disk_mb / 1024) * 100) / 100 });
/** Only for a draft without problems. */
export const toLimits = ({ sites, databases, storage, memory_mb, cpu_percent, shell }: LimitDraft): Limits => ({ sites: sites!, databases: databases!, disk_mb: Math.round(storage! * 1024), memory_mb: memory_mb!, cpu_percent: cpu_percent!, shell });

export function limitProblems(draft: LimitDraft): Record<string, string | false> {
  const ranges = (Object.entries(LIMIT_RANGES) as [Amount, readonly [number, number]][]).map(([field, [min, max]]) => {
    const value = draft[field];
    return [`customer.${field}`, !(Number.isInteger(value) && value! >= min && value! <= max) && t('range', { min, max })];
  });
  return { ...Object.fromEntries(ranges), 'customer.disk_mb': !(draft.storage !== null && draft.storage >= 0 && draft.storage < 90_000) && t('storage') };
}
