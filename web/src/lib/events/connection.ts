import type { BcpEvent, StreamStatus } from './types.ts';

/** Splits a text/event-stream into messages; feed it chunks as they arrive. */
export class SseParser {
  lastEventId = '';
  #rest = '';
  #data: string[] = [];
  #event = '';
  readonly #onData: (data: string, event: string) => void;

  /** `event` is the name from an "event:" line, or empty. */
  constructor(onData: (data: string, event: string) => void) {
    this.#onData = onData;
  }

  push(chunk: string): void {
    const lines = (this.#rest + chunk).split(/\r\n|\n|\r(?!$)/);
    this.#rest = lines.pop()!;
    for (const line of lines) this.#line(line);
  }

  #line(line: string): void {
    if (line === '') {
      if (this.#data.length) this.#onData(this.#data.join('\n'), this.#event);
      this.#data = [];
      this.#event = '';
      return;
    }
    const colon = line.indexOf(':');
    const field = colon < 0 ? line : line.slice(0, colon);
    const value = colon < 0 ? '' : line.slice(colon + 1).replace(/^ /, '');
    if (field === 'data') this.#data.push(value);
    else if (field === 'event') this.#event = value;
    else if (field === 'id') this.lastEventId = value;
  }
}

/** 1 s, 2 s, 4 s … 30 s, spread out so a restarted server isn't hit by every browser at once. */
export function backoff(attempt: number, random = Math.random()): number {
  return Math.min(30_000, 1000 * 2 ** attempt) * (0.75 + random / 2);
}

/** The server sends a comment every so often; silence this long means the connection is dead. */
const SILENCE = 90_000;

/**
 * One event stream with reconnect. It uses fetch instead of EventSource, because EventSource gives up
 * on error responses and cannot send Last-Event-ID on a connection it did not open itself.
 */
export class EventConnection {
  #abort: AbortController | undefined;
  readonly #url: string;
  readonly #onEvent: (event: BcpEvent) => void;
  readonly #onStatus: (status: StreamStatus) => void;

  constructor(url: string, onEvent: (event: BcpEvent) => void, onStatus: (status: StreamStatus) => void) {
    this.#url = url;
    this.#onEvent = onEvent;
    this.#onStatus = onStatus;
  }

  start(): void {
    if (this.#abort) return;
    this.#abort = new AbortController();
    void this.#run(this.#abort.signal);
  }

  stop(status: StreamStatus = 'off'): void {
    if (!this.#abort) return;
    this.#abort.abort();
    this.#abort = undefined;
    this.#onStatus(status);
  }

  async #run(stopped: AbortSignal): Promise<void> {
    let lastEventId = '';
    let attempt = 0;
    while (!stopped.aborted) {
      this.#onStatus('connecting');
      const parser = new SseParser((data) => this.#emit(data));
      parser.lastEventId = lastEventId;
      try {
        await this.#read(parser, stopped, () => {
          // Without an id the server cannot replay what was missed.
          if (attempt > 0 && !lastEventId) this.#onEvent({ type: 'resync', data: null });
          attempt = 0;
        });
      } catch (error) {
        if (error instanceof SignedOut) return this.stop('signed_out');
      }
      lastEventId = parser.lastEventId;
      if (stopped.aborted) return;
      this.#onStatus('waiting');
      const wait = backoff(attempt++);
      await new Promise((resolve) => setTimeout(resolve, wait));
    }
  }

  async #read(parser: SseParser, stopped: AbortSignal, onOpen: () => void): Promise<void> {
    const dead = new AbortController();
    const response = await fetch(this.#url, {
      headers: { Accept: 'text/event-stream', ...(parser.lastEventId && { 'Last-Event-ID': parser.lastEventId }) },
      credentials: 'same-origin',
      cache: 'no-store',
      signal: AbortSignal.any([stopped, dead.signal]),
    });
    if (response.status === 401 || response.status === 403) throw new SignedOut();
    if (!response.ok || !response.body) throw new Error(`status ${response.status}`);
    this.#onStatus('open');
    onOpen();
    const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
    let timer = setTimeout(() => dead.abort(), SILENCE);
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) return;
        clearTimeout(timer);
        timer = setTimeout(() => dead.abort(), SILENCE);
        parser.push(value);
      }
    } finally {
      clearTimeout(timer);
    }
  }

  #emit(data: string): void {
    try {
      this.#onEvent(JSON.parse(data) as BcpEvent);
    } catch {
      // a damaged message must not end the stream
    }
  }
}

class SignedOut extends Error {}
