import { currentLocale } from '#lib/i18n/index.ts';

export type SortOrder = { key: string; down: boolean };
type Value = string | number | boolean | null | undefined;

let collator: Intl.Collator | undefined;

/** Empty values go last in both directions. */
export function sortRows<T>(rows: readonly T[], value: (row: T) => Value, down: boolean): T[] {
  const { compare } = (collator ??= new Intl.Collator(currentLocale(), { numeric: true, sensitivity: 'base' }));
  const empty = (v: Value) => v === null || v === undefined || v === '';
  return [...rows].sort((a, b) => {
    const x = value(a);
    const y = value(b);
    if (empty(x) || empty(y)) return Number(empty(x)) - Number(empty(y));
    const order = typeof x === 'string' && typeof y === 'string' ? compare(x, y) : Number(x) - Number(y);
    return down ? -order : order;
  });
}

/** Every word has to appear somewhere in the row. */
export function filterRows<T>(rows: readonly T[], texts: (row: T) => Value[], query: string): readonly T[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return rows;
  return rows.filter((row) => {
    const text = texts(row).join(' ').toLowerCase();
    return words.every((word) => text.includes(word));
  });
}

/** Rows to draw for a scroll position, with a few extra on both sides. */
export function visibleRange(scrollTop: number, viewport: number, rowHeight: number, count: number, extra = 8): { from: number; to: number } {
  const from = Math.max(0, Math.min(count, Math.floor(scrollTop / rowHeight)) - extra);
  return { from, to: Math.min(count, Math.ceil((scrollTop + viewport) / rowHeight) + extra) };
}
