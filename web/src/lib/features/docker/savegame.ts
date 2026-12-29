import { api, ok } from '#lib/api/client.ts';

/** Well below the limit of one request, so that slow lines show progress. */
const PIECE = 4 * 1024 ** 2;

/** Sends the file in pieces that follow each other. The game gets it only with `loadSavegame`. */
export async function sendSavegame(id: number, file: Blob, signal: AbortSignal, progress: (sent: number) => void): Promise<void> {
  let sent = 0;
  do {
    const piece = file.slice(sent, sent + PIECE);
    await ok(api.PUT('/stacks/{id}/savegame', {
      params: { path: { id }, query: { offset: sent } }, headers: { 'Content-Type': 'application/octet-stream' }, body: piece as unknown as string, bodySerializer: (body) => body, signal,
    }));
    sent += piece.size;
    progress(sent);
  } while (sent < file.size);
}

export const fits = (name: string, extensions: readonly string[]) => extensions.some((extension) => name.toLowerCase().endsWith(extension));
