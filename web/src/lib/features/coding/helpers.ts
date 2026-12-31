import type { Schemas } from '#lib/api/types.ts';

export type Helper = Schemas['Helper'];
/** As in the API. */
export const MOST_HELPERS = 8;

/** The name becomes a word of a command, so it has the rule of the server. */
export function nameProblem(name: string, others: readonly string[]): 'form' | 'taken' | undefined {
  if (!/^[a-z][a-z0-9-]{0,29}$/.test(name)) return 'form';
  return others.includes(name) ? 'taken' : undefined;
}

/** Two installed agents, different ones if there are, and first those that don't work in the workspace yet: a second view is worth more from another one. */
export function proposedTools(installed: readonly Helper['tool'][], used: readonly string[]): [Helper['tool'], Helper['tool']] | undefined {
  const [first, second = first] = installed.toSorted((a, b) => Number(used.includes(a)) - Number(used.includes(b)));
  return first && second && [first, second];
}
