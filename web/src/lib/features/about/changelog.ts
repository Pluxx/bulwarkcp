/** The parts of a version in CHANGELOG.md, in the order they are shown. */
export const SECTIONS = ['General', 'Changes', 'Bug fixes', 'Security'] as const;
export type Section = (typeof SECTIONS)[number];
export type Version = { version: string; /** Day as YYYY-MM-DD, missing before the release. */ day?: string; sections: { name: Section; entries: string[] }[] };

const HEADING = /^## (\d+\.\d+\.\d+) \((\d{4}-\d\d-\d\d|unreleased)\)$/;

/** Throws at anything it doesn't know, so that a test finds a slip in the file before people miss an entry. */
export function parseChangelog(text: string): Version[] {
  const versions: Version[] = [];
  for (const line of text.slice(text.indexOf('\n## ') + 1).split('\n')) {
    const heading = HEADING.exec(line);
    const version = versions.at(-1);
    if (heading) versions.push({ version: heading[1]!, ...(heading[2] !== 'unreleased' && { day: heading[2] }), sections: [] });
    else if (version && line.startsWith('### ')) {
      const name = SECTIONS.find((section) => section === line.slice(4));
      if (!name) throw new Error(`unknown section: ${line}`);
      version.sections.push({ name, entries: [] });
    } else if (version?.sections.length && line.startsWith('- ')) version.sections.at(-1)!.entries.push(line.slice(2));
    else if (line.trim()) throw new Error(`unknown line: ${line}`);
  }
  return versions;
}

const plain = (text: string) => text.toLowerCase().normalize('NFKD').replace(/\p{M}/gu, '');

const wordsOf = (search: string) => plain(search).split(/\s+/).filter(Boolean);

/** The text in pieces, with those that the search has found marked. */
export function markMatches(text: string, search: string): { text: string; match: boolean }[] {
  // One letter can become several or none when it is made plain, so each place in the plain text keeps its letter.
  const letters = Array.from(text);
  const origin = letters.flatMap((letter, i) => Array<number>(plain(letter).length).fill(i));
  const searched = letters.map(plain).join('');
  const matches = letters.map(() => false);
  for (const word of wordsOf(search)) {
    for (let at = searched.indexOf(word); at >= 0; at = searched.indexOf(word, at + 1)) matches.fill(true, origin[at], origin[at + word.length - 1]! + 1);
  }
  const pieces: { text: string; match: boolean }[] = [];
  letters.forEach((letter, i) => {
    const last = pieces.at(-1);
    const match = matches[i]! || (plain(letter) === '' && !!last?.match); // an accent of its own stays with its letter
    if (last?.match === match) last.text += letter;
    else pieces.push({ text: letter, match });
  });
  return pieces;
}

/** Entries with every word of the search in them, in their section or in the number of their version. */
export function searchChangelog(versions: Version[], search: string): Version[] {
  const words = wordsOf(search);
  if (!words.length) return versions;
  return versions.flatMap((one) => {
    const sections = one.sections.flatMap(({ name, entries }) => {
      const found = entries.filter((entry) => words.every((word) => plain(`${one.version} ${name} ${entry}`).includes(word)));
      return found.length ? [{ name, entries: found }] : [];
    });
    return sections.length ? [{ ...one, sections }] : [];
  });
}

export const countEntries = (versions: Version[]) => versions.reduce((sum, { sections }) => sum + sections.reduce((n, { entries }) => n + entries.length, 0), 0);
