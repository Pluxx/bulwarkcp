import { api, ok } from '#lib/api/client.ts';
import { keys } from '#lib/keys.ts';

export const aiSettingsOptions = () => ({ queryKey: keys.ai.settings, queryFn: () => ok(api.GET('/ai/settings')) });

/** The server takes 20,000 characters; the end of a log matters most. */
const MAX_TEXT = 19_000;
export const tail = (text: string) => (text.length > MAX_TEXT ? text.slice(-MAX_TEXT).replace(/^[^\n]*\n/, '') : text);
