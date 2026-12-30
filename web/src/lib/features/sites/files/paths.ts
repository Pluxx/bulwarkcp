import type { Schemas } from '#lib/api/types.ts';
import type { Language } from '#lib/ui/codemirror.ts';

export type Entry = Schemas['FileEntry'];

/** The site's own folder. */
export const ROOT = '.';
/** Limit of the editor, set by the API. */
const MAX_EDIT = 2 * 1024 ** 2;

export const join = (folder: string, name: string) => (folder === ROOT ? name : `${folder}/${name}`);
export const parentOf = (path: string) => (path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ROOT);
export const nameOf = (path: string) => path.slice(path.lastIndexOf('/') + 1);

/** A folder that a backup was unpacked into. */
export const isRestoredCopy = (name: string) => /^\.restore-[0-9a-f]{8}$/.test(name);

/** Where a file of an unpacked backup came from: ".restore-1a2b3c4d/app/public/a.css" was "public/a.css". The copy also holds things that are no files of the site. */
export const originOf = (path: string) => /^\.restore-[0-9a-f]{8}\/app\/(.+)$/.exec(path)?.[1];

/** "a/b" becomes a and a/b, for the breadcrumb. */
export const trailOf = (folder: string) => (folder === ROOT ? [] : folder.split('/').map((name, i, all) => ({ name, path: all.slice(0, i + 1).join('/') })));

/** Forgives slashes at both ends; undefined when the path would leave the site's folder. */
export function cleanFolder(input: string): string | undefined {
  const parts = input.trim().split('/').filter((part) => part && part !== '.');
  return parts.includes('..') ? undefined : parts.join('/') || ROOT;
}

/** The last part of an address, which names the file unless somebody chooses another name; empty without one. */
export function nameInUrl(url: string): string {
  if (!/^https?:/i.test(url) || !URL.canParse(url)) return '';
  const last = new URL(url).pathname.split('/').at(-1)!;
  try {
    const name = decodeURIComponent(last);
    return badName(name) ? '' : name;
  } catch {
    return '';
  }
}
export const badName = (name: string) => !name || name === '.' || name === '..' || /[/\p{Cc}]/u.test(name);

const LANGUAGES: Record<string, Language> = {
  php: 'php', phtml: 'php', inc: 'php', js: 'javascript', mjs: 'javascript', cjs: 'javascript', ts: 'typescript', css: 'css', scss: 'css', html: 'html', htm: 'html', twig: 'html', vue: 'html', svelte: 'html',
  xml: 'xml', xlf: 'xml', svg: 'xml', json: 'json', lock: 'json', yml: 'yaml', yaml: 'yaml', neon: 'yaml', sh: 'shell', bash: 'shell', py: 'python', toml: 'toml', sql: 'sql', ini: 'env', conf: 'nginx', diff: 'diff', patch: 'diff',
};
export function languageOf(path: string): Language {
  const name = nameOf(path).toLowerCase();
  if (name.startsWith('.env')) return 'env';
  if (name === 'dockerfile') return 'dockerfile';
  return LANGUAGES[name.slice(name.lastIndexOf('.') + 1)] ?? 'text';
}

const BINARY = /\.(?:avif|bmp|gif|ico|jpe?g|png|webp|tiff?|psd|pdf|zip|gz|tgz|bz2|xz|zst|7z|rar|tar|phar|jar|mp[34]|m4a|ogg|wav|flac|webm|mov|avi|mkv|woff2?|ttf|otf|eot|exe|so|bin|wasm|sqlite3?|db|docx?|xlsx?|pptx?|odt|ods)$/i;
/** Worth opening in the editor; the server has the last word. */
export const editable = ({ dir, name, size }: Entry) => !dir && size <= MAX_EDIT && !BINARY.test(name);
/** The server reads a file in small pieces, each with a process of its own, so larger images are only downloaded. */
const MAX_IMAGE = 5 * 1024 ** 2;
/** Images that every browser shows. SVG is a document that can hold scripts, and is edited as text. */
export const viewable = ({ dir, name, size }: Entry) => !dir && size <= MAX_IMAGE && /\.(?:avif|gif|jpe?g|png|webp)$/i.test(name);
export const isZip = ({ dir, name }: Entry) => !dir && /\.zip$/i.test(name);

export type Match = { path: string; line: number; text: string };
/** Search results arrive as "path:line:text". */
export function parseMatch(match: string): Match {
  const parts = /^(.*?):(\d+):(.*)$/.exec(match);
  return parts ? { path: parts[1]!, line: Number(parts[2]), text: parts[3]!.trim() } : { path: match, line: 0, text: '' };
}

/** The first five, for questions. */
export const shortList = (names: string[]) => names.slice(0, 5).join(', ') + (names.length > 5 ? ', …' : '');
