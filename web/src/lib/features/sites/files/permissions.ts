export type Preset = 'normal' | 'private' | 'readonly' | 'executable';

/** What each choice means in octal. Files are served by nginx, which counts as "everyone else". */
export const presets = (dir: boolean): [Preset, string][] => (dir ? [['normal', '755'], ['private', '700']] : [['normal', '644'], ['private', '600'], ['readonly', '444'], ['executable', '755']]);

/** "0644" becomes "644". */
export const octal = (mode: string) => mode.slice(-3).padStart(3, '0');
export const presetOf = (mode: string, dir: boolean): Preset | undefined => presets(dir).find(([, value]) => value === octal(mode))?.[0];
export const isOctal = (mode: string) => /^[0-7]{3}$/.test(mode);

export const RIGHTS = [4, 2, 1] as const;
export const has = (mode: string, who: 0 | 1 | 2, right: number) => (Number(octal(mode)[who]) & right) > 0;
export const flip = (mode: string, who: 0 | 1 | 2, right: number) => [...octal(mode)].map((digit, at) => (at === who ? String(Number(digit) ^ right) : digit)).join('');
/** Other users of the server could change it. */
export const tooOpen = (mode: string) => has(mode, 2, 2);
/** "rw-r--r--" */
export const letters = (mode: string) => [...octal(mode)].map((digit) => RIGHTS.map((right, i) => (Number(digit) & right ? 'rwx'[i] : '-')).join('')).join('');
