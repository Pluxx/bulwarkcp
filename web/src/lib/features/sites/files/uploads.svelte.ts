import { api, ApiError, CancelledError, ok } from '#lib/api/client.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { errorText } from '#lib/toast.svelte.ts';
import { join } from './paths.ts';

const t = messages('sites.uploadQueue', { title: 'Replace {name}?', body: 'A file with this name exists in the folder already. Uploading replaces its content.', replace: 'Replace', kept: 'Not uploaded: the file on the server was kept.' });

/** Small enough to show progress on slow lines, and well below the limit of one request (16 MB). */
const CHUNK = 4 * 1024 ** 2;

export type Upload = { id: number; file: File; folder: string; replace: boolean; sent: number; state: 'waiting' | 'running' | 'done' | 'failed'; error: string };

/** Sends files one after the other in pieces, so neither the browser nor the server holds a whole file in memory. */
export class Uploads {
  list = $state<Upload[]>([]);
  readonly active = $derived(this.list.some(({ state }) => state === 'waiting' || state === 'running'));
  readonly #site: number;
  readonly #finished: (folder: string) => void;
  #next = 1;
  #running = false;
  #abort: AbortController | undefined;

  constructor(site: number, finished: (folder: string) => void) {
    this.#site = site;
    this.#finished = finished;
  }

  /** `replace`: names the person has agreed to overwrite already. */
  add(files: readonly File[], folder: string, replace: readonly string[] = []): void {
    // A new round starts with an empty list; failed files stay until they are dealt with.
    this.list = [...this.list.filter(({ state }) => state !== 'done'), ...files.map((file): Upload => ({ id: this.#next++, file, folder, replace: replace.includes(file.name), sent: 0, state: 'waiting', error: '' }))];
    void this.#work();
  }

  retry(upload: Upload): void {
    Object.assign(upload, { state: 'waiting', sent: 0, error: '' });
    void this.#work();
  }

  /** Stops the upload if it runs. The server drops unfinished pieces when the file is sent again. */
  remove(upload: Upload): void {
    if (upload.state === 'running') this.#abort?.abort();
    this.list = this.list.filter(({ id }) => id !== upload.id);
  }

  stop(): void {
    this.#abort?.abort();
    this.list = [];
  }

  async #work(): Promise<void> {
    if (this.#running) return;
    this.#running = true;
    for (let next = this.#waiting(); next; next = this.#waiting()) await this.#send(next);
    this.#running = false;
  }

  #waiting = () => this.list.find(({ state }) => state === 'waiting');

  async #send(upload: Upload): Promise<void> {
    const { file, folder } = upload;
    const { signal } = (this.#abort = new AbortController());
    upload.state = 'running';
    try {
      do {
        const piece = file.slice(upload.sent, upload.sent + CHUNK);
        const end = upload.sent + piece.size;
        await ok(api.PUT('/sites/{site_id}/files/raw', {
          params: { path: { site_id: this.#site }, query: { path: join(folder, file.name), offset: upload.sent, final: end >= file.size, overwrite: upload.replace } },
          headers: { 'Content-Type': 'application/octet-stream' }, body: piece as unknown as string, bodySerializer: (body) => body, signal,
        }));
        upload.sent = end;
      } while (upload.sent < file.size);
      upload.state = 'done';
      this.#finished(folder);
    } catch (error) {
      if (signal.aborted) return;
      // The server refuses the first piece when the file exists and nobody has agreed to replace it.
      if (error instanceof ApiError && error.code === 'exists') return this.#askToReplace(upload, signal);
      upload.state = 'failed';
      upload.error = error instanceof CancelledError ? '' : (errorText(error) ?? '');
    }
  }

  async #askToReplace(upload: Upload, signal: AbortSignal): Promise<void> {
    const replace = await confirmAction({ title: t('title', { name: upload.file.name }), body: t('body'), action: t('replace'), danger: true });
    if (signal.aborted) return;
    if (!replace) {
      Object.assign(upload, { state: 'failed', error: t('kept') });
      return;
    }
    upload.replace = true;
    await this.#send(upload);
  }
}
