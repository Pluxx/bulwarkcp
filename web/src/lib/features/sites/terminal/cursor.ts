import type { IBuffer } from '@xterm/xterm';

type Cell = { x: number; y: number };

/**
 * How many characters the cursor has to go to reach a clicked cell: negative to the left, 0 when it is not in the line that is
 * being edited. A long line continues in the next rows; a wide character has two cells and counts once.
 */
export function stepsTo(buffer: IBuffer, columns: number, target: Cell): number {
  const cursor = { x: buffer.cursorX, y: buffer.baseY + buffer.cursorY };
  const back = target.y < cursor.y || (target.y === cursor.y && target.x < cursor.x);
  const [start, end] = back ? [target, cursor] : [cursor, target];
  let steps = 0;
  for (let y = start.y; y <= end.y; y++) {
    const line = buffer.getLine(y);
    if (!line || (y > start.y && !line.isWrapped)) return 0;
    const stop = y === end.y ? end.x : columns;
    // Behind the text there is nothing to go to.
    const text = back ? stop : Math.min(stop, line.translateToString(true).length + countWide(line, columns));
    for (let x = y === start.y ? start.x : 0; x < text; x++) if (line.getCell(x)?.getWidth() !== 0) steps++;
  }
  return back ? -steps : steps;
}

function countWide(line: NonNullable<ReturnType<IBuffer['getLine']>>, columns: number): number {
  let wide = 0;
  for (let x = 0; x < columns; x++) if (line.getCell(x)?.getWidth() === 2) wide++;
  return wide;
}

/** What a letter becomes with Ctrl held, such as Ctrl+R; anything longer or without such a code stays as it is. */
export function withCtrl(data: string): string {
  return /^[a-z@[\\\]^_]$/i.test(data) ? String.fromCharCode(data.toUpperCase().charCodeAt(0) & 0x1f) : data;
}
