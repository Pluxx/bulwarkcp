export type DiffLine = { sign: ' ' | '+' | '-'; text: string };
export type DiffPart = DiffLine | { skipped: number };

/** Above this many cells the changed middle is shown as a whole, instead of freezing the page. */
const MAX_CELLS = 4_000_000;

const linesOf = (text: string) => (text ? text.replace(/\n$/, '').split('\n') : []);

export function diffLines(before: string, after: string): DiffLine[] {
  const a = linesOf(before);
  const b = linesOf(after);
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let end = 0;
  while (end < a.length - start && end < b.length - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  const same = (lines: string[]): DiffLine[] => lines.map((text) => ({ sign: ' ', text }));
  return [...same(a.slice(0, start)), ...changed(a.slice(start, a.length - end), b.slice(start, b.length - end)), ...same(a.slice(a.length - end))];
}

/** Longest common subsequence. */
function changed(a: string[], b: string[]): DiffLine[] {
  const out: DiffLine[] = [];
  let [i, j] = [0, 0];
  if (a.length * b.length <= MAX_CELLS) {
    const width = b.length + 1;
    const length = new Uint32Array((a.length + 1) * width);
    for (let x = a.length - 1; x >= 0; x--) {
      for (let y = b.length - 1; y >= 0; y--) {
        length[x * width + y] = a[x] === b[y] ? length[(x + 1) * width + y + 1]! + 1 : Math.max(length[(x + 1) * width + y]!, length[x * width + y + 1]!);
      }
    }
    while (i < a.length && j < b.length) {
      if (a[i] === b[j]) {
        out.push({ sign: ' ', text: a[i]! });
        i++;
        j++;
      } else if (length[(i + 1) * width + j]! >= length[i * width + j + 1]!) out.push({ sign: '-', text: a[i++]! });
      else out.push({ sign: '+', text: b[j++]! });
    }
  }
  while (i < a.length) out.push({ sign: '-', text: a[i++]! });
  while (j < b.length) out.push({ sign: '+', text: b[j++]! });
  return out;
}

/** Leaves out long unchanged stretches, except some lines around each change. */
export function foldDiff(lines: DiffLine[], context = 3): DiffPart[] {
  const near = new Set<number>();
  lines.forEach(({ sign }, at) => {
    if (sign !== ' ') for (let i = at - context; i <= at + context; i++) near.add(i);
  });
  const out: DiffPart[] = [];
  let skipped = 0;
  const flush = () => {
    if (skipped) out.push({ skipped });
    skipped = 0;
  };
  lines.forEach((line, at) => {
    if (!near.has(at)) return void skipped++;
    flush();
    out.push(line);
  });
  flush();
  return out;
}
