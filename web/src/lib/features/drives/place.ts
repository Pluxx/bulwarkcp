import { ROOT } from '#lib/features/sites/files/paths.ts';

/** What the panel shows, kept while a file is edited. */
export type DrivePlace = { drive?: number; folder: string; wide: boolean };

const STORE = 'bcp.drive';
/** The drive and the width of last time, on this device. */
export function lastPlace(): DrivePlace {
  try {
    const { drive, wide }: Record<string, unknown> = JSON.parse(localStorage.getItem(STORE) ?? '{}');
    return { folder: ROOT, wide: wide === true, ...(typeof drive === 'number' && { drive }) };
  } catch {
    return { folder: ROOT, wide: false };
  }
}
export function rememberPlace({ drive, wide }: DrivePlace): void {
  try {
    localStorage.setItem(STORE, JSON.stringify({ drive, wide }));
  } catch {
    // blocked storage: only the next visit starts anew
  }
}
