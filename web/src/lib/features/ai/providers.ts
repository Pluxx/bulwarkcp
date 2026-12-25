import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';

export type AiProvider = Schemas['AiProvider'];
export const PACKAGES = '/system/components?tab=packages';

/** Everything needed to get in is stored: a key or, for the own server, its address. */
export const isUsable = (provider?: AiProvider): boolean => Boolean(provider && (provider.own ? provider.base_url : provider.key_set));
/** An owner has entered something for it, which can be deleted. */
export const isStored = ({ key_set, base_url, region, consents }: AiProvider): boolean => Boolean(key_set || base_url || region || consents.length);
/** The module offers it. Others are only listed because something is stored for them. */
export const isOffered = ({ notice }: AiProvider): boolean => notice !== '';
/** Where an owner makes a key. The address comes from a package, so nothing but https becomes a link. */
export const keyPage = ({ key_url }: AiProvider): string | undefined => (key_url.startsWith('https://') ? key_url : undefined);

/** As the server stores it. */
export const cleanAddress = (address: string): string => address.trim().replace(/\/+$/, '');

/** What a consent is bound to. When this changes, the consent has to be given again. */
export function placeOf(providers: readonly AiProvider[], id: string): string {
  const provider = providers.find((one) => one.id === id);
  return provider ? [id, provider.region, provider.base_url].join('\n') : id;
}

/** Everything the owner has to know about this choice before the consent. */
export function noticesOf(provider: AiProvider, models: readonly string[]): { name: string; notice: string }[] {
  const region = provider.regions.find(({ id }) => id === provider.region);
  return [{ name: '', notice: provider.notice }, ...(region ? [region] : []), ...provider.models.filter(({ id }) => models.includes(id))].filter(({ notice }) => notice);
}

/** Keys and consents count for the assistant and the log check. */
export const refreshAi = () => Promise.all([keys.ai.settings, keys.logCheck].map((queryKey) => queryClient.invalidateQueries({ queryKey })));

export async function saveProvider(provider: string, body: Schemas['AiProviderInput']): Promise<void> {
  await ok(api.PUT('/ai/providers/{provider}', { params: { path: { provider } }, body }));
  await refreshAi();
}
export async function forgetProvider(provider: string): Promise<void> {
  await ok(api.DELETE('/ai/providers/{provider}', { params: { path: { provider } } }));
  await refreshAi();
}
