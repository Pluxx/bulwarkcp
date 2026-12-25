/** Every language of the panel by its own name. English is in the code, the others are in `locales/`. */
export const LANGUAGES = {
  en: 'English', de: 'Deutsch', fr: 'Français', es: 'Español', it: 'Italiano', nl: 'Nederlands', ru: 'Русский', zh: '简体中文', ja: '日本語', ko: '한국어',
} as const;
export type Language = keyof typeof LANGUAGES;

const KEY = 'bcp.language';
const known = (code: string | null | undefined): code is Language => !!code && Object.hasOwn(LANGUAGES, code);

/** English, until a person chooses one of the languages that an owner switched on. */
export function chosenLanguage(): Language {
  try {
    const stored = localStorage.getItem(KEY);
    return known(stored) ? stored : 'en';
  } catch {
    return 'en';
  }
}

/** After an owner switched the chosen language off. */
export function forgetLanguage(): void {
  try {
    localStorage.removeItem(KEY);
  } catch {
    // storage blocked: nothing was stored
  }
}

/** Loads the page again, because texts are put together in many places. */
export function chooseLanguage(language: Language): void {
  try {
    localStorage.setItem(KEY, language);
  } catch {
    return; // storage blocked: the panel stays English
  }
  location.reload();
}
