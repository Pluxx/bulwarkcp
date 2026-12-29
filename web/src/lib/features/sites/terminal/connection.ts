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

/** Where a terminal is: the shell of a site or a console of a workspace. */
export type Line = {
  open: (size: Size) => Promise<{ id: string }>;
  read: (id: string, signal: AbortSignal) => Promise<{ stream: unknown; replay: number }>;
  write: (id: string, body: Schemas['TerminalInput']) => Promise<unknown>;
};
const replayOf = (response: Response) => Number(response.headers.get('X-Replay'));

export const siteLine = (site_id: number): Line => ({
  open: (body) => ok(api.POST('/sites/{site_id}/terminal', { params: { path: { site_id } }, body })),
  async read(terminal, signal) {
    const answer = await api.GET('/sites/{site_id}/terminal/{terminal}', { params: { path: { site_id, terminal } }, parseAs: 'stream', signal });
    return { stream: await ok(Promise.resolve(answer)), replay: replayOf(answer.response) };
  },
  write: (terminal, body) => ok(api.POST('/sites/{site_id}/terminal/{terminal}', { params: { path: { site_id, terminal } }, body })),
});

export const consoleLine = (id: number): Line => ({
  open: (body) => ok(api.POST('/coding/consoles/{id}/terminal', { params: { path: { id } }, body })),
  async read(terminal, signal) {
    const answer = await api.GET('/coding/consoles/{id}/terminal/{terminal}', { params: { path: { id, terminal } }, parseAs: 'stream', signal });
    return { stream: await ok(Promise.resolve(answer)), replay: replayOf(answer.response) };
  },
  write: (terminal, body) => ok(api.POST('/coding/consoles/{id}/terminal/{terminal}', { params: { path: { id, terminal } }, body })),
});

/** Output comes as one long answer, input goes out one request after the other, so that it stays in order. */
export class Connection {
  readonly #line: Line;
  readonly #id: string;
  readonly #events: Events;
  readonly #abort = new AbortController();
  #input = '';
  #sizes: Size[] = [];
  #sending = false;
  /** Enter follows once the input is out. */
  #enter = false;
  /** Old output is on its way: the screen answers questions that programs asked back then, and nobody waits for that any more. */
  #replaying: boolean;

  private constructor(line: Line, id: string, events: Events, again = false) {
    this.#replaying = again;
    this.#line = line;
    this.#id = id;
    this.#events = events;
  }

  static async open(line: Line, size: Size, events: Events): Promise<Connection> {
    const { id } = await line.open(size);
    return new Connection(line, id, events);
  }

  /** Takes back one that was put aside. */
  static again(line: Line, id: string, events: Events): Connection {
    return new Connection(line, id, events, true);
  }

  /** Reads until the shell ends or close() is called. `ready` runs once the old output is on the screen. */
  async read(ready?: () => void): Promise<void> {
    const { signal } = this.#abort;
    try {
      const answer = await this.#line.read(this.#id, signal);
      const stream = answer.stream as ReadableStream<Uint8Array>;
      let old = this.#replaying ? answer.replay : 0;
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

  /** Enter goes in a write of its own: programs take one that comes with a paste as part of the text. */
  submit(text: string): void {
    if (this.#replaying) return;
    this.#enter = true;
    this.type(text);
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
    await this.#line.write(this.#id, { keep: true });
    this.close();
  }

  close(): void {
    this.#input = '';
    this.#enter = false;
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
        await this.#line.write(this.#id, { ...(data && { data }), ...(size && { size }) });
        if (this.#enter && !this.#input) {
          this.#enter = false;
          this.#input = '\r';
        }
      }
    } catch (error) {
      this.#input = '';
      if (!this.#abort.signal.aborted) this.#events.failed(error);
    } finally {
      this.#sending = false;
    }
  }
}
