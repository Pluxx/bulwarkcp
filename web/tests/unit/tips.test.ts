import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, it } from 'vitest';

const src = join(import.meta.dirname, '../../src');

it('uses the tooltip of the panel (ui/tip.ts) and not the slow one of the browser', () => {
  const native = readdirSync(src, { recursive: true, encoding: 'utf8' }).filter((file) => file.endsWith('.svelte'))
    .filter((file) => /<[a-z][a-z0-9]*\b(?:[^<>{}"]|=>|"[^"]*"|\{(?:[^{}]|\{(?:[^{}]|\{[^{}]*\})*\})*\})*?\stitle=/.test(readFileSync(join(src, file), 'utf8')));
  expect(native).toEqual([]);
});
