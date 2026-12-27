import type { Schemas } from '#lib/api/types.ts';

export type SlowQuery = Schemas['SlowQuery'];
export const MINUTES = [15, 60, 240] as const;
/** Offered in milliseconds; everything else is typed. */
export const SLOWER = [100, 500, 1000] as const;
const RANGE = { min: 10, max: 60_000 };

/** The typed limit in milliseconds, or undefined when the server would refuse it. */
export function slowerThan(typed: string | number | null | undefined): number | undefined {
  const value = Number(String(typed ?? '').trim() || NaN);
  return Number.isInteger(value) && value >= RANGE.min && value <= RANGE.max ? value : undefined;
}

/** Seconds until a recording ends; 0 when none runs. */
export const secondsLeft = (until: number, now: number) => (until ? Math.max(0, Math.ceil(until - now / 1000)) : 0);

/** Too long for the two lines that a row shows at first. */
export const isLong = (query: string) => query.length > 140 || query.split('\n').length > 2;
