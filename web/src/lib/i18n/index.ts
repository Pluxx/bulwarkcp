/**
 * Typed message catalogs, one per feature, so a route only loads its own texts.
 * `{name}` is a parameter. "one site|{count} sites" picks by the plural rules for `count`.
 * The translations are in `locales/`; `start.ts` loads the chosen one before the app starts.
 */
type Names<S> = S extends `${string}{${infer Name}}${infer Rest}` ? Name | Names<Rest> : never;
type Args<S> = [Names<S>] extends [never] ? [] : [Record<Names<S>, string | number>];

const translations = new Map<string, Record<string, string>>();
let locale = 'en';
let plurals = new Intl.PluralRules(locale);
let numbers = new Intl.NumberFormat(locale);

export const currentLocale = () => locale;

export function setLocale(next: string): void {
  locale = next;
  plurals = new Intl.PluralRules(next);
  numbers = new Intl.NumberFormat(next);
  if (typeof document !== 'undefined') document.documentElement.lang = next;
}

export function addTranslation(namespace: string, texts: Record<string, string>): void {
  translations.set(namespace, texts);
}

function choose(text: string, count: number): string {
  const forms = text.split('|');
  if (forms.length === 1) return text;
  const categories = plurals.resolvedOptions().pluralCategories;
  const order = ['zero', 'one', 'two', 'few', 'many', 'other'].filter((c) => (categories as string[]).includes(c));
  return forms[order.indexOf(plurals.select(count))] ?? forms.at(-1)!;
}

export function messages<const T extends Record<string, string>>(namespace: string, english: T) {
  return <K extends keyof T & string>(key: K, ...args: Args<T[K]>): string => {
    const text = translations.get(namespace)?.[key] ?? english[key]!;
    const params = args[0] as Record<string, string | number> | undefined;
    if (!params) return text;
    return choose(text, Number(params.count)).replace(/\{(\w+)\}/g, (_, name: string) => {
      const value = params[name];
      return typeof value === 'number' ? numbers.format(value) : String(value ?? '');
    });
  };
}
