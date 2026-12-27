import type { Schemas } from '#lib/api/types.ts';

export type Finding = Schemas['RepairFinding'];
const ORDER: Record<Finding['state'], number> = { open: 0, by_hand: 1, fixed: 2 };

/** The server first, then the sites by name; in each, what is left to do comes first. */
export const sortFindings = (findings: readonly Finding[]) => findings.toSorted((a, b) =>
  Number(a.site_id !== 0) - Number(b.site_id !== 0) || a.site.localeCompare(b.site) || ORDER[a.state] - ORDER[b.state] || a.name.localeCompare(b.name));

export const countState = (findings: readonly Finding[], state: Finding['state']) => findings.filter((finding) => finding.state === state).length;
export const findingKey = ({ site_id, area, name, problem }: Finding) => `${site_id} ${area} ${name} ${problem}`;
