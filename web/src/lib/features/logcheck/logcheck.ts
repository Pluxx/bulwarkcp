import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { metric, number } from '#lib/format.ts';
import { keys } from '#lib/keys.ts';

export type Count = Schemas['LogCount'];
export type Verdict = Schemas['LogVerdict'];
export const logCheckOptions = () => ({ queryKey: keys.logCheck, queryFn: () => ok(api.GET('/log-check')) });

/** Sign and colour of a verdict, as `State` knows them. */
export const SIGN = { ok: 'ok', suspicious: 'warning', critical: 'critical' } as const satisfies Record<Verdict, string>;
/** From so many earlier days on, the server knows what is usual (ADR 028). */
export const DAYS_TO_COMPARE = 3;

const ACCESS = /^(?:ssh_|sudo_|panel_failed_sign_ins$|blocked_addresses$)/;
/** Findings first, in the order of the server; the rest by what it is about. */
export function groupCounts(counts: readonly Count[]): { findings: Count[]; access: Count[]; system: Count[]; sites: Count[] } {
  const groups = { findings: [] as Count[], access: [] as Count[], system: [] as Count[], sites: [] as Count[] };
  for (const count of counts) {
    const group = count.verdict !== 'ok' ? 'findings' : count.site_id !== undefined ? 'sites' : ACCESS.test(count.what) ? 'access' : 'system';
    groups[group].push(count);
  }
  return groups;
}

export const amount = (value: number, { percent }: Pick<Count, 'percent'>): string => (percent ? metric(value, 'percent') : number(value));
/** Differs for each row of a check. */
export const keyOf = ({ what, site_id = 0 }: Count): string => `${what} ${site_id}`;
