import { number } from '#lib/format.ts';

/** Never rounds up to 100 while there was an outage. */
export const percent = (value: number) => number(Math.floor(value * 100) / 100, 2);

/** An hour of slack, so that a full window is not called short. */
export const shortHistory = (since: number, now = Date.now() / 1000) => since > now - 30 * 86_400 + 3600;
