import type { Schemas } from '#lib/api/types.ts';

export type StudioItem = Schemas['StudioItem'];
export const GROUPS = ['waiting', 'working', 'done'] as const;
export type Group = (typeof GROUPS)[number];
const GROUP_OF: Record<StudioItem['state'], Group> = { waits: 'waiting', failed: 'waiting', ended: 'waiting', quiet: 'waiting', works: 'working', done: 'done' };

/** Keeps the order of the server: what is most urgent comes first. Empty groups are left out. */
export const groupsOf = (items: readonly StudioItem[]) =>
  GROUPS.map((group) => ({ group, items: items.filter(({ state }) => GROUP_OF[state] === group) })).filter((one) => one.items.length);

/** Something may change without an event: a console is awake, or a review runs. */
export const isLive = (items: readonly StudioItem[]) => items.some(({ state }) => state === 'waits' || state === 'works' || state === 'quiet');

export const keyOf = ({ kind, workspace_id, card_id, console_id }: StudioItem) => [kind, workspace_id, card_id, console_id].join('-');

export type Action = 'console' | 'look' | 'findings' | 'changes';
/** Where a click leads: to the console that works, to the task that waits, or to the project that was checked. */
export function targetOf({ kind, state, workspace_id, card_id, console_id, folder, findings }: StudioItem): { href: string; action: Action } {
  const workspace = `/coding/${workspace_id}`;
  if (kind === 'review') return { href: `${workspace}/changes?${new URLSearchParams({ folder })}`, action: findings ? 'findings' : 'changes' };
  if (kind === 'card' && state !== 'works') return { href: `${workspace}/board?task=${card_id}`, action: 'look' };
  return { href: `${workspace}?console=${console_id}`, action: 'console' };
}
