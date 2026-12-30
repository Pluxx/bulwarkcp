export type Line = { text: string; sign: '+' | '-' | ' ' | '@' };

/** The lines of a diff from its first place on; what stands before only repeats the name of the file. */
export function linesOf(diff: string): Line[] {
  const lines = diff.replace(/\n$/, '').split('\n');
  const first = lines.findIndex((line) => line.startsWith('@@'));
  if (first < 0) return lines.filter((line) => line.startsWith('Binary files')).map((text) => ({ text, sign: '@' }));
  return lines.slice(first).map((line) => {
    const sign = line[0] === '+' || line[0] === '-' ? line[0] : line.startsWith('@@') ? '@' : ' ';
    return { text: sign === '@' ? line : line.slice(1), sign };
  });
}

/** The folder a clone usually gets: "shop" for git@github.com:me/shop.git. */
export const folderOf = (address: string) => /([A-Za-z0-9._-]+?)(?:\.git)?\/?$/.exec(address.trim())?.[1] ?? '';
