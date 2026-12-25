import { readFileSync } from 'node:fs';
import { afterEach, describe, expect, test, vi } from 'vitest';
import { chosenLanguage } from '#lib/i18n/languages.ts';
import { serverText, setServerTexts, translateAnswer } from '#lib/i18n/sentences.ts';
import { gaps, languages } from '../../scripts/texts.mjs';

test('has all nine translations', () => expect(languages()).toHaveLength(9));
test.each(languages())('%s is complete', (language) => expect(gaps(language)).toEqual([]));

test.each(['ja', 'ko', 'zh'] as const)('the font for %s has every character of the translation (else run bin/fonts)', (language) => {
  const read = (file: string) => readFileSync(new URL(`../../src/lib/${file}`, import.meta.url), 'utf8');
  const covered = new Set(JSON.parse(read('fonts/covered.json'))[language] as string);
  expect([...new Set(read(`i18n/locales/${language}.json`))].filter((char) => char.codePointAt(0)! >= 0x2e80 && !covered.has(char))).toEqual([]);
});

test('is English until someone chooses a known language', () => {
  const stored = (value: string | null) => {
    vi.stubGlobal('localStorage', { getItem: () => value });
    return chosenLanguage();
  };
  expect([stored(null), stored('ja'), stored('xx'), stored('constructor')]).toEqual(['en', 'ja', 'en', 'en']);
  vi.unstubAllGlobals();
  expect(chosenLanguage()).toBe('en');
});

describe('sentences of the server', () => {
  afterEach(() => setServerTexts({}));
  const german = {
    'Creating site {0}': 'Website {0} wird erstellt', 'Copy {0} to {1}': '{1} von {0} kopieren', '{0} is down': '{0} antwortet nicht',
    'New errors: {0}': 'Neue Fehler: {0}', 'PHP did not start': 'PHP ist nicht gestartet', 'PHP {0}': 'PHP {0}', 'PHP {0} has new errors (since {1})': 'PHP {0} hat seit {1} neue Fehler',
  };
  test('fills in values, also in another order and with signs of a pattern', () => {
    setServerTexts(german);
    expect(['Creating site a.b', 'Copy a to b', 'shop is down', 'PHP 8.4 has new errors (since 9:00)', 'Creating site $& {1}'].map((text) => serverText(text)))
      .toEqual(['Website a.b wird erstellt', 'b von a kopieren', 'shop antwortet nicht', 'PHP 8.4 hat seit 9:00 neue Fehler', 'Website $& {1} wird erstellt']);
  });
  test('translates a sentence inside another one and leaves the unknown alone', () => {
    setServerTexts(german);
    expect([serverText('New errors: PHP did not start'), serverText('My own text')]).toEqual(['Neue Fehler: PHP ist nicht gestartet', 'My own text']);
  });
  test('finds errors of Go, which are no whole sentences', () => {
    setServerTexts({ 'Not a domain name.': 'Kein Domainname.', 'Nothing was imported: {0}': 'Nichts wurde importiert: {0}', 'Memory.': 'falsch' });
    expect(['not a domain name', 'Not a domain name.', 'nothing was imported: not a domain name', 'Nothing was imported: not a domain name.', 'memory'].map((text) => serverText(text)))
      .toEqual(['Kein Domainname.', 'Kein Domainname.', 'Nichts wurde importiert: Kein Domainname.', 'Nichts wurde importiert: Kein Domainname.', 'memory']);
  });
  test('leaves the names in search hits alone', () => {
    setServerTexts({ memory: 'Arbeitsspeicher' });
    expect(translateAnswer([{ type: 'site', title: 'memory', detail: 'memory', href: '/sites/1' }])[0]!.title).toBe('memory');
  });
  test('touches only fields of the server', () => {
    setServerTexts(german);
    const text = 'PHP did not start';
    expect(translateAnswer([{ name: text, text, title: text, warnings: [text], fields: [{ label: text, value: text }] }]))
      .toEqual([{ name: text, text, title: german[text], warnings: [german[text]], fields: [{ label: german[text], value: text }] }]);
  });
});
