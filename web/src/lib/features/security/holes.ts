import type { Schemas } from '#lib/api/types.ts';
import { messages } from '#lib/i18n/index.ts';

export type Hole = Schemas['KnownHole'];
export const severityWord = messages('security.severity', { critical: 'Critical', high: 'High', medium: 'Medium', low: 'Low', unknown: 'Not known' });
const RANK = { critical: 0, high: 1, medium: 2, unknown: 3, low: 4 } as const;
/** The worst first. */
export const byRank = (holes: readonly Hole[]): Hole[] => holes.toSorted((a, b) => RANK[a.severity] - RANK[b.severity] || a.package.localeCompare(b.package));
