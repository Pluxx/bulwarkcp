import { expect, it } from 'vitest';
import { readScreen } from '#lib/features/coding/screen.ts';

const ESC = '\u001b';

it('reads colours and leaves other sequences out', () => {
  const { pieces } = readScreen(`plain ${ESC}[1;31mred${ESC}[0m ${ESC}[38;5;196mcube${ESC}[39m${ESC}[48;2;1;2;300mback${ESC}[m${ESC}[2J${ESC}]8;;https://x.example${ESC}\\link${ESC}(B\n\n  \n`);
  expect(pieces.map(({ text }) => text).join('')).toBe('plain red cubebacklink');
  expect(pieces[1]).toMatchObject({ text: 'red', colour: '#e06c75', bold: true });
  expect(pieces.find(({ text }) => text === 'cube')?.colour).toMatch(/^#ff[1-9a-f]/);
  expect(pieces.find(({ text }) => text === 'back')?.back).toBe('#0102ff');
  expect(pieces.find(({ text }) => text === 'back')?.colour).toBe('#dcdfe4');
  expect(pieces.at(-1)).toEqual({ text: 'link', colour: undefined, back: undefined, bold: undefined });
});

it('swaps colours and survives nonsense', () => {
  expect(readScreen(`${ESC}[7mx`).pieces[0]).toMatchObject({ colour: '#16181d', back: '#dcdfe4' });
  expect(readScreen(`${ESC}[38;5;999;38;2mx${ESC}`).pieces.map(({ text }) => text).join('')).toBe('x');
  expect(readScreen('').pieces).toEqual([]);
  expect(readScreen('y'.repeat(5000)).columns).toBe(400);
  expect(readScreen(`a${'\n'.repeat(500_000)}b`).columns).toBe(60);
});

it('keeps dark text readable', () => {
  const [grey, black] = readScreen(`${ESC}[38;5;244ma${ESC}[38;5;16;48;5;17mb`).pieces;
  expect(grey!.colour! > '#808080').toBe(true);
  expect(black!.colour! > '#707070').toBe(true);
});

it('is quick with a text made to be slow', () => {
  const began = performance.now();
  expect(readScreen(`${ESC}[1mx`.repeat(50_000)).pieces.length).toBe(5000);
  for (const bad of [`${ESC}[`, `${ESC}]`, `${ESC}[1;`, `${ESC}[${'1'.repeat(200_000)}`, ' \n']) readScreen(`a${bad.repeat(Math.ceil(250_000 / bad.length))}b`);
  expect(performance.now() - began).toBeLessThan(2000);
});
