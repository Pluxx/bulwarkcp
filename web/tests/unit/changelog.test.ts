import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { countEntries, markMatches, parseChangelog, SECTIONS, searchChangelog } from '../../src/lib/features/about/changelog.ts';

const root = new URL('../../../', import.meta.url);
/** Skipped on purpose; its changes stand in the version after it. */
const NEVER_PUBLISHED = ['0.1.36'];
const versions = parseChangelog(readFileSync(new URL('CHANGELOG.md', root), 'utf8'));

describe('the changelog', () => {
  it('starts with the version that is built and goes back to 0.1.0 without a gap', () => {
    const current = readFileSync(new URL('VERSION', root), 'utf8').trim();
    expect(versions[0]!.version).toBe(current);
    expect(versions.map(({ version }) => version)).toEqual(Array.from({ length: Number(current.split('.')[2]) + 1 }, (_, i) => `0.1.${i}`).filter((version) => !NEVER_PUBLISHED.includes(version)).reverse());
  });
  it('has a general entry and sections in their order in every version', () => {
    for (const { version, sections } of versions) {
      const names = sections.map(({ name }) => name);
      expect(names, version).toEqual(SECTIONS.filter((name) => names.includes(name)));
      expect(names[0], version).toBe('General');
      expect(sections.every(({ entries }) => entries.length > 0), version).toBe(true);
    }
  });
  it('refuses what it would lose', () => {
    expect(() => parseChangelog('# x\n\n## 0.1.0 (2026-12-25)\n\n### Other\n- a')).toThrow('unknown section');
    expect(() => parseChangelog('# x\n\n## 0.1.0 (2026-12-25)\n\ntext')).toThrow('unknown line');
  });
  it('is searched by words, section and version', () => {
    const list = parseChangelog('# x\n\n## 0.1.1 (unreleased)\n\n### Changes\n- Café menu\n- Other\n\n## 0.1.0 (2026-12-25)\n\n### Security\n- Closed a hole\n');
    expect(searchChangelog(list, 'CAFE menu')).toEqual([{ version: '0.1.1', sections: [{ name: 'Changes', entries: ['Café menu'] }] }]);
    expect(searchChangelog(list, 'security 0.1.0')[0]!.day).toBe('2026-12-25');
    expect(searchChangelog(list, 'nowhere')).toEqual([]);
    expect(countEntries(searchChangelog(list, ' '))).toBe(3);
  });
  it('marks what was found, with accents and in every place', () => {
    const marked = (text: string, search: string) => markMatches(text, search).map((piece) => (piece.match ? `[${piece.text}]` : piece.text)).join('');
    expect(marked('Café menu, cafe', 'CAFE menu')).toBe('[Café] [menu], [cafe]');
    expect(marked('Cafe\u0301s', 'cafe')).toBe('[Cafe\u0301]s');
    expect(marked('The ﬁle 😀 file', 'file')).toBe('The [ﬁle] 😀 [file]');
    expect(marked('backups', 'back ackup')).toBe('[backup]s');
    expect(marked('a.b (c)', '.')).toBe('a[.]b (c)');
    expect(marked('Same', ' ')).toBe('Same');
  });
});
