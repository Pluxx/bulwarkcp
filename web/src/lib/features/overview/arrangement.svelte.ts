const KEY = 'bcp.overview';
/** In their usual order. Open alerts are not among them: they always stay on top. */
export const BLOCKS = ['numbers', 'hardware', 'server', 'jobs', 'software'] as const;
export type Block = (typeof BLOCKS)[number];
export type Placed = { block: Block; shown: boolean };

const isBlock = (value: unknown): value is Block => BLOCKS.includes(value as Block);

/** Every block once, whatever was stored: a block of a newer panel goes to the end and is shown. */
export function complete(stored: unknown): Placed[] {
  const known = new Map<Block, Placed>();
  for (const one of Array.isArray(stored) ? stored : []) if (isBlock(one?.block) && !known.has(one.block)) known.set(one.block, { block: one.block, shown: one.shown !== false });
  for (const block of BLOCKS) if (!known.has(block)) known.set(block, { block, shown: true });
  return [...known.values()];
}

/** Swaps places with the next of the blocks that `among` lists, because a person doesn't see the others. */
export function move(blocks: readonly Placed[], block: Block, by: 1 | -1, among: readonly Block[] = BLOCKS): Placed[] {
  const next = [...blocks];
  const visible = next.filter((one) => among.includes(one.block));
  const other = visible[visible.findIndex((one) => one.block === block) + by];
  const from = next.findIndex((one) => one.block === block);
  if (!other || from < 0) return next;
  const to = next.indexOf(other);
  [next[from], next[to]] = [next[to]!, next[from]!];
  return next;
}

/** Jobs and software share a row when they follow each other. */
export const isHalf = (shown: readonly Block[], at: number): boolean => {
  const narrow = (block: Block | undefined) => block === 'jobs' || block === 'software';
  return narrow(shown[at]) && (narrow(shown[at - 1]) || narrow(shown[at + 1]));
};

function read(): Placed[] {
  try {
    return complete(JSON.parse(localStorage.getItem(KEY) ?? '[]'));
  } catch {
    return complete([]);
  }
}

class Arrangement {
  blocks = $state.raw<Placed[]>(read());

  set(blocks: Placed[]): void {
    this.blocks = blocks;
    try {
      localStorage.setItem(KEY, JSON.stringify(blocks));
    } catch {
      // storage blocked: lasts until the page is closed
    }
  }
}
export const arrangement = new Arrangement();
