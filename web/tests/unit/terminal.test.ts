import { describe, expect, it } from 'vitest';
import type { IBuffer } from '@xterm/xterm';
import { copiedBy } from '../../src/lib/features/sites/terminal/clipboard.ts';
import { stepsTo, withCtrl } from '../../src/lib/features/sites/terminal/cursor.ts';
import { nextPiece } from '../../src/lib/features/sites/terminal/connection.ts';

describe('terminal input', () => {
  it('cuts long input without splitting a character', () => {
    expect(nextPiece('abc', 5)).toBe('abc');
    expect(nextPiece('abcdef', 4)).toBe('abcd');
    expect(nextPiece('abc😀d', 4)).toBe('abc');
  });
  it('takes text that a program copies, and tells it nothing', () => {
    const encoded = (text: string) => Buffer.from(text).toString('base64');
    expect(copiedBy(`c;${encoded('größe 😀\nzwei')}`)).toBe('größe 😀\nzwei');
    expect(copiedBy(`;${encoded('ls\u001b[201~\u0003')}`)).toBe('ls[201~');
    expect([copiedBy('c;?'), copiedBy('c;***'), copiedBy('c;'), copiedBy(`c;${'A'.repeat(1_500_000)}`)]).toEqual(['', '', '', '']);
  });
  it('makes a control character of one letter only', () => {
    expect([withCtrl('c'), withCtrl('R'), withCtrl('['), withCtrl('\\')]).toEqual(['\u0003', '\u0012', '\u001b', '\u001c']);
    expect([withCtrl('ls'), withCtrl('1'), withCtrl('ä'), withCtrl('\r')]).toEqual(['ls', '1', 'ä', '\r']);
  });
});

/** Rows of six cells; "+" at the start marks a row that goes on from the one before, "_" the second half of a wide character. */
const screen = (rows: string[], cursorX: number, cursorY: number) =>
  ({
    cursorX, cursorY, baseY: 0,
    getLine: (y: number) => {
      const row = rows[y]?.replace('+', '');
      return row === undefined ? undefined : {
        isWrapped: rows[y]!.startsWith('+'), translateToString: () => row.replaceAll('_', '').trimEnd(),
        getCell: (x: number) => ({ getWidth: () => (row[x] === '_' ? 0 : row[x + 1] === '_' ? 2 : 1) }),
      };
    },
  }) as unknown as IBuffer;

describe('a click in the command line', () => {
  it('counts characters within a row and across continued rows', () => {
    expect(stepsTo(screen(['$ abcd'], 5, 0), 6, { x: 2, y: 0 })).toBe(-3);
    expect(stepsTo(screen(['$ abcd'], 2, 0), 6, { x: 4, y: 0 })).toBe(2);
    expect(stepsTo(screen(['$ abcd', '+ef'], 2, 1), 6, { x: 4, y: 0 })).toBe(-4);
    expect(stepsTo(screen(['$ 日_本_'], 6, 0), 6, { x: 2, y: 0 })).toBe(-2);
  });
  it('stops at the end of the text and ignores other lines', () => {
    expect(stepsTo(screen(['$ ab'], 2, 0), 6, { x: 5, y: 0 })).toBe(2);
    expect(stepsTo(screen(['$ 日_'], 2, 0), 6, { x: 5, y: 0 })).toBe(1);
    expect(stepsTo(screen(['out', '$ ab'], 4, 1), 6, { x: 1, y: 0 })).toBe(0);
  });
});
