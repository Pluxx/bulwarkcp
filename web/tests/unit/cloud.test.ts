import { expect, test } from 'vitest';
import { addressMistake, idMistake, secretMistake, wholeAddress } from '#lib/features/backups/cloud.svelte.ts';

const guid = '72f988bf-86f1-41af-91ab-2d7cd011db47';

test('ID and secret in the wrong field are noticed', () => {
  expect(idMistake('gdrive', '123-abc.apps.googleusercontent.com')).toBeUndefined();
  expect(idMistake('gdrive', '')).toBeUndefined();
  expect(idMistake('gdrive', 'GOCSPX-abc')).toBe('idIsSecret');
  expect(idMistake('gdrive', '123-abc')).toBe('idGoogle');
  expect(idMistake('onedrive', guid)).toBeUndefined();
  expect(idMistake('onedrive', 'my app')).toBe('idMicrosoft');
  expect(secretMistake('gdrive', '123-abc.apps.googleusercontent.com')).toBe('secretIsId');
  expect(secretMistake('gdrive', 'GOCSPX-abc')).toBeUndefined();
  expect(secretMistake('onedrive', guid)).toBe('secretNoValue');
  expect(secretMistake('onedrive', 'abc8Q~x')).toBeUndefined();
});

test('only the address with the answer to this sign-in passes', () => {
  const mistake = (address: string) => addressMistake(wholeAddress(address), 'https://accounts.google.com/o/oauth2/v2/auth?state=s1');
  expect(mistake('')).toBeUndefined();
  for (const good of [' http://127.0.0.1:53682/?state=s1&code=4%2Fa ', '127.0.0.1:53682/?state=s1&code=a', 'localhost:53682/?state=s1&error=access_denied']) expect(mistake(good)).toBeUndefined();
  for (const wrong of ['4/abc', 'https://accounts.google.com/?state=s1&code=a', 'http://127.0.0.1.evil.example/?state=s1&code=a']) expect(mistake(wrong)).toBe('addressWrong');
  expect(mistake('http://127.0.0.1:53682/?state=s1')).toBe('addressEmpty');
  expect(mistake('http://127.0.0.1:53682/?state=old&code=a')).toBe('addressOld');
});
