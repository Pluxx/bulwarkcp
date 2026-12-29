import { api, ApiError, CancelledError, ok } from '#lib/api/client.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { errorText } from '#lib/toast.svelte.ts';
import { join } from './paths.ts';

const t = messages('sites.uploadQueue', { title: 'Replace {name}?', body: 'A file with this name exists in the folder already. Uploading replaces its content.', replace: 'Replace', kept: 'Not uploaded: the file on the server was kept.', someTitle: 'Replace existing files?', someBody: 'Some files of this folder exist already. Uploading replaces their content.', replaceAll: 'Replace all' });

/** Small enough to show progress on slow lines, and well below the limit of one request (16 MB). */
const CHUNK = 4 * 1024 ** 2;

/** `name` is the path below `folder`, which for a single file is its name. `batch` numbers the folder upload it belongs to. */
export type Upload = { id: number; file: File; name: string; folder: string; replace: boolean; batch?: number | undefined; sent: number; state: 'waiting' | 'running' | 'done' | 'failed'; error: string };

/** Sends files one after the other in pieces, so neither the browser nor the server holds a whole file in memory. */
export class Uploads {
  list = $state<Upload[]>([]);
  readonly active = $derived(this.list.some(({ state }) => state === 'waiting' || state === 'running'));
  readonly #site: number;
  readonly #finished: (folder: string) => void;
  #next = 1;
  /** One question about replacing for each folder upload. Not reactive: a state proxy per file would not share the answer. */
  readonly #answers = new Map<number, Promise<boolean>>();
  #running = false;
  #abort: AbortController | undefined;

  constructor(site: number, finished: (folder: string) => void) {
    this.#site = site;
    this.#finished = finished;
  }

  /** `replace`: names the person has agreed to overwrite already. */
  add(files: readonly File[], folder: string, replace: readonly string[] = []): void {
    this.#queue(files.map((file) => ({ file, name: file.name, folder, replace: replace.includes(file.name) })));
  }

  /** Files of a folder, each at its path below `folder`. The first one that exists asks for all of them. */
  addTree(files: readonly { file: File; path: string }[], folder: string): void {
    const batch = this.#next++;
    this.#queue(files.map(({ file, path }) => ({ file, name: path, folder, replace: false, batch })));
  }

  #queue(items: Pick<Upload, 'file' | 'name' | 'folder' | 'replace' | 'batch'>[]): void {
    // A new round starts with an empty list; failed files stay until they are dealt with.
    this.list = [...this.list.filter(({ state }) => state !== 'done'), ...items.map((item): Upload => ({ ...item, id: this.#next++, sent: 0, state: 'waiting', error: '' }))];
    void this.#work();
  }

  retry(upload: Upload): void {
    Object.assign(upload, { state: 'waiting', sent: 0, error: '', batch: undefined });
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
          params: { path: { site_id: this.#site }, query: { path: join(folder, upload.name), offset: upload.sent, final: end >= file.size, overwrite: upload.replace } },
          headers: { 'Content-Type': 'application/octet-stream' }, body: piece as unknown as string, bodySerializer: (body) => body, signal,
        }));
        upload.sent = end;
      } while (upload.sent < file.size);
      upload.state = 'done';
      this.#settled(upload);
    } catch (error) {
      if (signal.aborted) return;
      // The server refuses the first piece when the file exists and nobody has agreed to replace it.
      if (error instanceof ApiError && error.code === 'exists') return this.#askToReplace(upload, signal);
      upload.state = 'failed';
      upload.error = error instanceof CancelledError ? '' : (errorText(error) ?? '');
      this.#settled(upload);
    }
  }

  /** Reading a folder again is a process on the server: for a folder upload only once, at its end, also when the last file failed. */
  #settled({ batch, folder, state }: Upload): void {
    if (batch === undefined ? state === 'done' : !this.list.some((other) => other.batch === batch && other.state === 'waiting')) this.#finished(folder);
  }

  async #askToReplace(upload: Upload, signal: AbortSignal): Promise<void> {
    const question = () => confirmAction({ title: t('title', { name: upload.name }), body: t('body'), action: t('replace'), danger: true });
    const all = () => confirmAction({ title: t('someTitle'), body: t('someBody'), action: t('replaceAll'), danger: true });
    let answer = upload.batch === undefined ? question() : this.#answers.get(upload.batch);
    if (!answer) this.#answers.set(upload.batch!, (answer = all()));
    const replace = await answer;
    if (signal.aborted) return;
    if (!replace) {
      Object.assign(upload, { state: 'failed', error: t('kept') });
      return this.#settled(upload);
    }
    upload.replace = true;
    await this.#send(upload);
  }
}
