// Texts of the UI and the server, and what a translation lacks. `node scripts/texts.mjs` lists the gaps of every language.
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const src = fileURLToPath(new URL('../src/', import.meta.url));
/** @param {string} file */
const json = (file) => JSON.parse(readFileSync(src + file, 'utf8'));

/** End of the object literal that starts at `from`. @param {string} code @param {number} from */
function closing(code, from) {
  let depth = 0;
  for (let i = from; i < code.length; i++) {
    const c = code[i];
    if (c === "'" || c === '"' || c === '`') {
      for (i++; code[i] !== c; i++) if (code[i] === '\\') i++;
    } else if (code.startsWith('//', i)) i = code.indexOf('\n', i);
    else if (code.startsWith('/*', i)) i = code.indexOf('*/', i) + 1;
    else if (c === '{') depth++;
    else if (c === '}' && --depth === 0) return i + 1;
  }
  throw new Error('No end of the object found');
}

/** English texts by namespace, read from the calls of `messages`. @returns {Record<string, Record<string, string>>} */
export function uiTexts() {
  /** @type {Record<string, Record<string, string>>} */
  const all = {};
  for (const file of readdirSync(src, { recursive: true, encoding: 'utf8' }).sort()) {
    if (!/\.(svelte|ts)$/.test(file) || file.startsWith('lib/i18n/')) continue;
    const code = readFileSync(src + file, 'utf8');
    for (const call of code.matchAll(/\bmessages\('([^']+)',\s*(?=\{)/g)) {
      const from = call.index + call[0].length;
      const name = /** @type {string} */ (call[1]);
      if (all[name]) throw new Error(`${file}: the namespace ${name} is used twice`);
      all[name] = new Function(`return ${code.slice(from, closing(code, from))}`)();
    }
  }
  return all;
}

/** @returns {string[]} */
export const serverTexts = () => json('lib/i18n/sentences.json');
export const languages = () => readdirSync(`${src}lib/i18n/locales`).map((file) => file.replace('.json', ''));

/** @param {string} text */
const holes = (text) => [...new Set(text.match(/\{\w+\}/g))].sort().join();

/** What is missing, left over or broken in a language. @param {string} language @returns {string[]} */
export function gaps(language) {
  const { ui, server } = json(`lib/i18n/locales/${language}.json`);
  const forms = new Intl.PluralRules(language).resolvedOptions().pluralCategories;
  const most = language === 'ru' ? 3 : forms.length;
  /** @type {string[]} */
  const found = [];
  /** @param {string} at @param {string} english @param {string | undefined} text */
  const compare = (at, english, text) => {
    if (!text) return void found.push(`${at}: missing`);
    // Only a text that counts has several forms.
    if (!english.includes('|') || !english.includes('{count}')) return void (holes(english) !== holes(text) && found.push(`${at}: other placeholders`));
    const parts = text.split('|');
    if (parts.length > most || (language === 'ru' && parts.length !== 3)) found.push(`${at}: ${parts.length} plural forms`);
    if (holes(/** @type {string} */ (english.split('|').at(-1))) !== holes(/** @type {string} */ (parts.at(-1)))) found.push(`${at}: other placeholders`);
  };
  const english = uiTexts();
  for (const [name, texts] of Object.entries(english)) for (const [key, text] of Object.entries(texts)) compare(`${name}.${key}`, text, ui[name]?.[key]);
  for (const [name, texts] of Object.entries(ui)) for (const key of Object.keys(/** @type {object} */ (texts))) if (english[name]?.[key] === undefined) found.push(`${name}.${key}: not used any more`);
  const known = serverTexts();
  for (const text of known) compare(`server "${text}"`, text, server[text]);
  for (const text of Object.keys(server)) if (!known.includes(text)) found.push(`server "${text}": not used any more`);
  return found;
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  for (const language of languages()) for (const gap of gaps(language)) console.log(`${language} ${gap}`);
}
