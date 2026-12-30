import { readFileSync } from 'node:fs';
import { expect, test } from 'vitest';
import { labelsOf, leftOut, mustAsk, namesOf, proposedName, questionsOf, type DriveEntry } from '#lib/features/drives/drives.ts';
import { languages } from '../../scripts/texts.mjs';

const entry = (name: string, more: Partial<DriveEntry> = {}): DriveEntry => ({ name, name_here: name, dir: false, size: 1, modified: 0, runs: false, steers_agents: false, ...more });
const [text, page, code, photos, agents] = [entry('a.txt'), entry('index.html'), entry('x.php', { runs: true }), entry('photos', { dir: true }), entry('AGENTS.md', { steers_agents: true })];

const left = [{ name: 'a.txt', dir: false }, { name: 'photos', dir: true }, { name: 'index.html', dir: true }];
const asks = (chosen: DriveEntry[], there = left, workspace = false) => questionsOf(chosen, there, workspace);

test('only what the person has to decide is asked: a file that exists, runs or steers the agent of a workspace', () => {
  for (const one of [text, photos, agents]) expect(mustAsk(asks([one], []))).toBe(false);
  expect(mustAsk(asks([photos, page]))).toBe(false);
  expect(mustAsk(asks([text]))).toBe(true);
  expect(mustAsk(asks([code], []))).toBe(true);
  expect(mustAsk(asks([agents], [], true))).toBe(true);
});

test('files that exist or run are sent only with a yes, a file never replaces a folder', () => {
  const all = asks([text, page, photos, code]);
  expect(all).toMatchObject({ existing: [text], clashes: [page], runs: [code] });
  expect(namesOf(all, { overwrite: false, code: false })).toEqual(['photos']);
  expect(namesOf(all, { overwrite: true, code: false })).toEqual(['a.txt', 'photos']);
  expect(namesOf(all, { overwrite: true, code: true })).toEqual(['a.txt', 'photos', 'x.php']);
});

test('the result of a copy says what was left out, in every language', () => {
  expect(leftOut('3 copied, 0 skipped, 0 failed')).toEqual({ all: 0, inFolders: 0 });
  expect(leftOut('1 copied, 5 skipped, 0 failed. Left out inside folders: 3 that could run or give instructions, 1 that exist already. To copy one, choose the file itself')).toEqual({ all: 5, inFolders: 4 });
  expect(leftOut(undefined)).toEqual({ all: 0, inFolders: 0 });
  for (const language of languages()) {
    const { server } = JSON.parse(readFileSync(new URL(`../../src/lib/i18n/locales/${language}.json`, import.meta.url), 'utf8')) as { server: Record<string, string> };
    for (const [english, translated] of Object.entries(server)) if (english.startsWith('{0} copied, {1} skipped')) expect(translated.match(/\{\d\}/g), `${language}: ${translated}`).toEqual(english.match(/\{\d\}/g));
  }
});

test('a new drive gets a free name', () => {
  expect(proposedName('gdrive', [])).toBe('Google Drive');
  expect(proposedName('gdrive', [{ name: 'Google Drive' }, { name: 'Google Drive 2' }])).toBe('Google Drive 3');
});

test('two drives with one name can be told apart in the menu', () => {
  const drive = { id: 1, name: 'Work', kind: 'gdrive' as const, account: '', open: false, signed_out: false, created_at: 0, used_at: 0 };
  expect(labelsOf([drive, { ...drive, id: 2 }, { ...drive, id: 3, kind: 'onedrive' }])).toEqual(['Work (Google Drive)', 'Work (Google Drive) 2', 'Work (OneDrive)']);
});

test('a file that gets another name here is asked about under that one', () => {
  const renamed = entry('Tom & Jerry.jpg', { name_here: 'Tom _ Jerry.jpg' });
  expect(asks([renamed], [{ name: 'Tom _ Jerry.jpg', dir: false }]).existing).toEqual([renamed]);
});
