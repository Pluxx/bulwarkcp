import { expect, test } from 'vitest';
import { differences, safeUrl, startValues, unique } from '../../src/lib/features/modules/module.ts';

test('links of a module: only https, and never with a name that looks like a host', () => {
  expect(safeUrl('https://modrinth.com/plugin/chunky')).toBe('https://modrinth.com/plugin/chunky');
  for (const url of [undefined, '', '/docker', 'http://modrinth.com/', 'javascript:alert(1)', 'data:text/html,x', '//evil.example', 'https://modrinth.com@evil.example/']) expect(safeUrl(url), String(url)).toBeUndefined();
});

test('names that come twice are taken once, in their order', () => {
  expect(unique([{ n: 'a', v: 1 }, { n: 'b', v: 2 }, { n: 'a', v: 3 }], ({ n }) => n)).toEqual([{ n: 'a', v: 1 }, { n: 'b', v: 2 }]);
  expect(unique(undefined, String)).toEqual([]);
});

test('a list of a form starts with one of its options', () => {
  const options = [{ value: 'a', label: 'A' }, { value: 'b', label: 'B' }];
  const field = { label: '', type: 'select', options } as const;
  expect(startValues([{ ...field, name: 'x', value: 'b' }, { ...field, name: 'y', value: 'gone' }, { name: 'q', label: '', type: 'text', value: 'hi' }] as never)).toEqual({ x: 'b', y: 'a', q: 'hi' });
});

test('what a change sets: of lists only the difference', () => {
  const of = (old: string, next: string) => differences({ name: 'x', old, new: next });
  expect(of('1.21.4', '1.21.5')).toEqual(['1.21.4 → 1.21.5']);
  expect(of('a:1,b:1', 'a:1,b:2')).toEqual(['+ b:2', '− b:1']);
  expect(of('', 'a:1')).toEqual(['+ a:1']);
  expect(of('a:1', '')).toEqual(['− a:1']);
  expect(of('a,b', 'b,a')).toEqual(['b,a']); // only the order
});
