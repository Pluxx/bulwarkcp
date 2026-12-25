import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';

const PIECE = 16_384;
type Size = Schemas['TerminalSize'];
type Events = { output: (data: Uint8Array) => Promise<void>; failed: (error: unknown) => void };

/** The next piece of the input; never half of a character that takes two units. */
export function nextPiece(text: string, limit = PIECE): string {
  const piece = text.slice(0, limit);
  return text.length > limit && /[\ud800-\udbff]$/.test(piece) ? piece.slice(0, -1) : piece;
}

/** A shell of a site: output comes as one long answer, input goes out one request after the other, so that it stays in order. */
export class Connection {
  readonly #params: { path: { site_id: number; terminal: string } };
  readonly #events: Events;
  readonly #abort = new AbortController();
  #input = '';
  #sizes: Size[] = [];
  #sending = false;
  /** Old output is on its way: the screen answers questions that programs asked back then, and nobody waits for that any more. */
  #replaying: boolean;

  private constructor(siteId: number, terminal: string, events: Events, again = false) {
    this.#replaying = again;
    this.#params = { path: { site_id: siteId, terminal } };
    this.#events = events;
  }

  static async open(siteId: number, size: Size, events: Events): Promise<Connection> {
    const { id } = await ok(api.POST('/sites/{site_id}/terminal', { params: { path: { site_id: siteId } }, body: size }));
    return new Connection(siteId, id, events);
  }

  /** Takes back one that was put aside. */
  static again(siteId: number, terminal: string, events: Events): Connection {
    return new Connection(siteId, terminal, events, true);
  }

  /** Reads until the shell ends or close() is called. `ready` runs once the old output is on the screen. */
  async read(ready?: () => void): Promise<void> {
    const { signal } = this.#abort;
    try {
      const answer = await api.GET('/sites/{site_id}/terminal/{terminal}', { params: this.#params, parseAs: 'stream', signal });
      const stream = (await ok(Promise.resolve(answer))) as unknown as ReadableStream<Uint8Array>;
      let old = this.#replaying ? Number(answer.response.headers.get('X-Replay')) : 0;
      const replayed = () => {
        if (old > 0) return;
        this.#replaying = false;
        ready?.();
        ready = undefined;
      };
      replayed();
      const reader = stream.getReader();
      // WebKit doesn't always end a read that waits when the request is aborted.
      signal.addEventListener('abort', () => void reader.cancel().catch(() => undefined));
      for (let part = await reader.read(); !part.done && !signal.aborted; part = await reader.read()) {
        if (old > 0) await this.#events.output(part.value.subarray(0, old));
        const fresh = part.value.subarray(old);
        old = Math.max(0, old - part.value.length);
        replayed();
        if (fresh.length) await this.#events.output(fresh);
      }
    } catch (error) {
      if (!signal.aborted) this.#events.failed(error);
    } finally {
      this.close();
    }
  }

  type(data: string): void {
    if (this.#replaying) return;
    this.#input += data;
    void this.#send();
  }

  resize(size: Size): void {
    this.#sizes = [size];
    void this.#send();
  }

  /** Programs that fill the screen draw it again when its size changes. */
  redraw(size: Size): void {
    this.#sizes = [{ ...size, rows: size.rows > 2 ? size.rows - 1 : 3 }, size];
    void this.#send();
  }

  /** The shell goes on without this page. */
  async putAside(): Promise<void> {
    await ok(api.POST('/sites/{site_id}/terminal/{terminal}', { params: this.#params, body: { keep: true } }));
    this.close();
  }

  close(): void {
    this.#input = '';
    this.#sizes = [];
    this.#abort.abort();
  }

  async #send(): Promise<void> {
    if (this.#sending) return;
    this.#sending = true;
    try {
      while ((this.#input || this.#sizes.length) && !this.#abort.signal.aborted) {
        const [data, size] = [nextPiece(this.#input), this.#sizes.shift()];
        this.#input = this.#input.slice(data.length);
        await ok(api.POST('/sites/{site_id}/terminal/{terminal}', { params: this.#params, body: { ...(data && { data }), ...(size && { size }) } }));
      }
    } catch (error) {
      this.#input = '';
      if (!this.#abort.signal.aborted) this.#events.failed(error);
    } finally {
      this.#sending = false;
    }
  }
}
