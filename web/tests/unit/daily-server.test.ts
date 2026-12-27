import { expect, test } from 'vitest';
import { isLong, secondsLeft, slowerThan } from '../../src/lib/features/databases/slow.ts';
import { byRank, type Hole } from '../../src/lib/features/security/holes.ts';
import { countState, sortFindings, type Finding } from '../../src/lib/features/system/repair.ts';

test('a typed limit for slow queries is a whole number the server accepts', () => {
  expect(['10', 250, '60000', ' 75 '].map(slowerThan)).toEqual([10, 250, 60_000, 75]);
  expect(['', null, undefined, '9', '60001', '1.5', 'abc'].map(slowerThan)).toEqual(Array(7).fill(undefined));
});

test('a recording that is over or never ran has no time left', () => {
  expect([secondsLeft(100, 40_500), secondsLeft(100, 100_000), secondsLeft(100, 200_000), secondsLeft(0, 5)]).toEqual([60, 0, 0, 0]);
});

test('only queries that two lines would cut can be opened', () => {
  expect(['SELECT 1', 'a\nb', 'a\nb\nc', 'x'.repeat(141)].map(isLong)).toEqual([false, false, true, true]);
});

test('findings: the server first, then sites by name, what is left to do before what is done', () => {
  const finding = (site_id: number, site: string, name: string, state: Finding['state']): Finding => ({ site_id, site, area: 'file', name, problem: 'changed', state });
  const all = [finding(3, 'shop', 'b', 'fixed'), finding(3, 'shop', 'c', 'by_hand'), finding(2, 'blog', 'x', 'open'), finding(3, 'shop', 'd', 'open'), finding(0, '', 'nginx', 'open'), finding(3, 'shop', 'a', 'open')];
  expect(sortFindings(all).map(({ name }) => name)).toEqual(['nginx', 'x', 'a', 'd', 'c', 'b']);
  expect([countState(all, 'open'), countState(all, 'by_hand'), countState(all, 'fixed')]).toEqual([4, 1, 1]);
});

test('holes: the worst first, an unknown one before a low one', () => {
  const hole = (name: string, severity: Hole['severity']): Hole => ({ package: name, version: '1', fixed_in: '', title: '', cve: '', link: '', severity });
  expect(byRank([hole('low', 'low'), hole('z', 'high'), hole('unknown', 'unknown'), hole('a', 'high'), hole('critical', 'critical')]).map((one) => one.package)).toEqual(['critical', 'a', 'z', 'unknown', 'low']);
});
