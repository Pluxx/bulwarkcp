import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';

export type Restart = Schemas['StackRestart'];
/** Monday first; the API counts from Sunday, which is 0. */
export const WEEK = [1, 2, 3, 4, 5, 6, 0] as const;
export const newRestart = (): Restart => ({ enabled: false, days: [...WEEK], hour: 5, minute: 0, warn: false, message: '' });
export const timeText = ({ hour, minute }: Pick<Restart, 'hour' | 'minute'>) => [hour, minute].map((part) => String(part).padStart(2, '0')).join(':');
/** undefined for an empty or half typed time. */
export function timeOf(text: string): Pick<Restart, 'hour' | 'minute'> | undefined {
  const found = /^(\d\d):(\d\d)/.exec(text);
  return found ? { hour: Number(found[1]), minute: Number(found[2]) } : undefined;
}

export async function saveRestart(id: number, body: Restart): Promise<void> {
  await ok(api.PUT('/stacks/{id}/restart-plan', { params: { path: { id } }, body }));
  await queryClient.invalidateQueries({ queryKey: keys.stacks.all });
}
