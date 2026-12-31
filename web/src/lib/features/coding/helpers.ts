import type { Schemas } from '#lib/api/types.ts';
import type { Tool } from './queries.ts';

export type Helper = Schemas['Helper'];
/** As in the API. */
export const MOST_HELPERS = 8;

/** The name becomes a word of a command, so it has the rule of the server. */
export function nameProblem(name: string, others: readonly string[]): 'form' | 'taken' | undefined {
  if (!/^[a-z][a-z0-9-]{0,29}$/.test(name)) return 'form';
  return others.includes(name) ? 'taken' : undefined;
}

/** An agent for any company would take one for which it finds a key, so there the company has to be named, see HelperModel in internal/coding. */
export const needsModel = (tools: readonly Pick<Tool, 'id' | 'any_model'>[], id: string) => tools.some((tool) => tool.id === id && tool.any_model);
export const lacksModel = (tools: readonly Pick<Tool, 'id' | 'any_model'>[], { tool, model }: Pick<Helper, 'tool' | 'model'>) => needsModel(tools, tool) && !/^[^/]+\/./.test(model.trim());

/** Two installed agents, different ones if there are, and first those that don't work in the workspace yet: a second view is worth more from another one. */
export function proposedTools(installed: readonly Helper['tool'][], used: readonly string[]): [Helper['tool'], Helper['tool']] | undefined {
  const [first, second = first] = installed.toSorted((a, b) => Number(used.includes(a)) - Number(used.includes(b)));
  return first && second && [first, second];
}
