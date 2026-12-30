const MIB = 1024 ** 2;

/** From 90 % on nothing is left for peaks and the server itself, as in every other bar. */
export function memoryNeed(mb: number, { total, used }: { total: number; used: number }) {
  const needed = (Number(mb) || 0) * MIB;
  const free = Math.max(total - used, MIB);
  const share = needed / free;
  return { needed, free, tone: share < 0.6 ? 'ok' : share < 0.9 ? 'tight' : 'high' } as const;
}
