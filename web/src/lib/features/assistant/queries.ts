import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { serverText } from '#lib/i18n/sentences.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { ensureIdentity } from '#lib/session.svelte.ts';

export const aiSettingsOptions = () => ({
  queryKey: keys.ai.settings,
  async queryFn() {
    const settings = await ok(api.GET('/ai/settings'));
    // Names stay as they are in answers, but these are the server's own words, such as "Your own server".
    settings.provider_name = serverText(settings.provider_name);
    for (const item of [...settings.notices, ...settings.providers.flatMap((one) => [one, ...one.regions])]) item.name = serverText(item.name);
    return settings;
  },
});

type AiSettings = Schemas['AiSettings'];
/** Changes only these settings. The API replaces all of them at once, so the others are read again first. */
export async function changeAiSettings(change: Partial<Schemas['AiSettingsInput']>): Promise<void> {
  await ensureIdentity();
  const { enabled, provider, model, small_model, budget_cents, files, summary, consent } = await queryClient.fetchQuery({ ...aiSettingsOptions(), staleTime: 0 });
  await ok(api.PUT('/ai/settings', { body: { enabled, provider, model, small_model, budget_cents, files, summary, consent, ...change } }));
}

/** Everything but the switch is in place. */
export const canStart = ({ module, consent, model, key_set, provider }: AiSettings): boolean => module === 'ready' && consent && model !== '' && (key_set || provider === 'own');

/** What leaves the server and what happens there, to read before the first question. */
export const noticeOf = ({ sends, notice, notices }: AiSettings): string => [sends, [notice, ...notices.map((about) => `${about.name}: ${about.notice}`)].join('\n')].filter(Boolean).join('\n\n');

/** The server takes 20,000 characters; the end of a log matters most. */
const MAX_TEXT = 19_000;
export const tail = (text: string) => (text.length > MAX_TEXT ? text.slice(-MAX_TEXT).replace(/^[^\n]*\n/, '') : text);
