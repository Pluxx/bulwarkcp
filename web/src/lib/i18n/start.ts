import { addTranslation, setLocale } from './index.ts';
import { chosenLanguage, forgetLanguage, type Language } from './languages.ts';
import { setServerTexts } from './sentences.ts';

type Locale = { ui: Record<string, Record<string, string>>; server: Record<string, string> };
const files = import.meta.glob<string>('./locales/*.json', { query: '?url', import: 'default', eager: true });

/** Only the chosen language is loaded. If that fails, the panel is still usable in English. */
export async function startLanguage(language: Language = chosenLanguage()): Promise<void> {
  const url = files[`./locales/${language}.json`];
  if (!url) return;
  try {
    const answer = await fetch(url);
    if (answer.status === 404) return forgetLanguage();
    const { ui, server } = (await answer.json()) as Locale;
    for (const [namespace, texts] of Object.entries(ui)) addTranslation(namespace, texts);
    setServerTexts(server);
    setLocale(language);
  } catch (error) {
    console.warn('The language could not be loaded', error);
  }
}
