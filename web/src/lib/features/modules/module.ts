import { api, ApiError, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { currentLocale } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';

/** Everything a module sends is text by somebody else: shown as plain text, and nothing of it is trusted. */
export type Module = Schemas['Module'];
export type Header = Schemas['ModuleHeader'];
export type Block = Schemas['ModuleBlock'];
export type Row = Schemas['ModuleRow'];
export type Cell = Schemas['ModuleCell'];
export type Field = Schemas['ModuleField'];
export type Button = Schemas['ModuleButton'];
export type Change = Schemas['ModuleChange'];
export type Answer = Schemas['ModuleAnswer'];
/** A button with the values of its form. Empty for the first page. */
export type Call = Pick<Schemas['ModuleCall'], 'action' | 'args'>;

export const modulesOptions = () => ({ queryKey: keys.system.modules, queryFn: () => ok(api.GET('/modules')) });
export const callBody = (call: Call): Schemas['ModuleCall'] => ({ language: currentLocale(), ...call });
/** Runs the script. A failure is not tried again by itself, because each try asks other servers. */
export const pageOptions = (stackId: number, module: string, call: Call) => ({
  queryKey: keys.stackModules.page(stackId, module, call),
  queryFn: () => ok(api.POST('/stacks/{id}/modules/{module}', { params: { path: { id: stackId, module } }, body: callBody(call) }), { foreign: true }),
  retry: false,
});

/** It needs the console of the app, which only answers while the app runs. */
export const isStopped = (error: unknown): error is ApiError => error instanceof ApiError && error.code === 'not_running';

/** Only https, and no address that shows another host before an @. */
export function safeUrl(url: string | undefined): string | undefined {
  const parsed = url && URL.canParse(url) ? new URL(url) : undefined;
  return parsed?.protocol === 'https:' && !parsed.username && !parsed.password ? parsed.href : undefined;
}

/** A name that comes twice would break the lists of the page. */
export function unique<T>(items: readonly T[] = [], name: (item: T) => string): T[] {
  const seen = new Set<string>();
  return items.filter((item) => !seen.has(name(item)) && seen.add(name(item)));
}

/** What the fields of a form start with. A list always has one of its options. */
export const startValues = (fields: readonly Field[]): Record<string, string> =>
  Object.fromEntries(fields.map(({ name, type, value, options }) => [name, type !== 'select' || options?.some((option) => option.value === value) ? value : (options?.[0]?.value ?? '')]));

/** Size of a script in the API. */
export const MAX_SCRIPT = 262_144;

/** Of a list only what is added and removed, of anything else the old and the new value. */
export function differences({ old, new: next }: Schemas['ModuleSetting']): string[] {
  const [before, after] = [old, next].map((text) => text.split(/[,\n]/).filter(Boolean)) as [string[], string[]];
  if (before.length < 2 && after.length < 2 && old && next) return [`${old} → ${next}`];
  const parts = [...after.filter((item) => !before.includes(item)).map((item) => `+ ${item}`), ...before.filter((item) => !after.includes(item)).map((item) => `− ${item}`)];
  return parts.length ? parts : [next];
}
