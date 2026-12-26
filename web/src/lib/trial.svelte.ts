import { ApiError } from '#lib/api/client.ts';
import { toast, toastError } from '#lib/toast.svelte.ts';

const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
export const isOffline = (error: unknown) => error instanceof ApiError && (error.status === 0 || error.status >= 502);

/** Seconds at which the remaining time is read out: often enough to act, rare enough not to talk over everything. */
const ANNOUNCE_AT = [120, 90, 60, 45, 30, 20, 10, 5];
/** The mark a countdown passed last, so the live region changes only at marks. */
export const lastMark = (left: number) => ANNOUNCE_AT.findLast((mark) => left <= mark);

type Own = { token?: string; end?: number; wanted?: string };
type Kind = {
  /** Name in the storage of the tab. */
  store: string;
  seconds: number;
  confirm: (token: string, signal: AbortSignal) => Promise<unknown>;
  /** Reads what is in force and puts it into the cache. Undefined while the trial goes on at the server. */
  outcome: (signal: AbortSignal, wanted?: string) => Promise<'kept' | 'back' | undefined>;
  texts: () => { kept: string; back: string; backText: string; gone: string; /** The time is over, but the old state isn't back. */ stuck?: string };
};

/**
 * A change on trial, which goes away by itself unless its token comes back in time. The token and the end live in the
 * tab's storage, so a reload doesn't lose them. Time is counted on this computer from before the request, because clocks differ.
 */
export class Trial {
  /** Only the tab that made the change can keep it. */
  token = $state<string>();
  left = $state(0);
  keeping = $state(false);
  /** A confirmation did not get through; it is repeated until the time is over. */
  offline = $state(false);
  /** The person closed the dialog to let the time run out or to look at the page. */
  hidden = $state(false);
  running = $derived(this.left > 0);
  readonly seconds: number;
  readonly #kind: Kind;
  #end = 0;
  #wanted: string | undefined;
  /** Between the end and the answer of the server the cached state is out of date. */
  settling = $state(false);
  /** When the last one ended here. What the page read before that says nothing about how it ended. */
  ended = $state(0);
  #timer: ReturnType<typeof setInterval> | undefined;

  constructor(kind: Kind) {
    this.#kind = kind;
    this.seconds = kind.seconds;
  }

  /** `sent`: when the request left. `wanted`: what `outcome` compares with. */
  begin(sent: number, token: string | undefined, wanted?: string): void {
    // A dialog that asked for the identity may have taken a while before the change was made.
    const end = Math.max(sent, Date.now() - 5000) + this.seconds * 1000;
    this.#start({ end, token, wanted });
    try {
      sessionStorage.setItem(this.#kind.store, JSON.stringify({ token, end, wanted } satisfies Own));
    } catch {
      // without storage only a reload loses the token
    }
  }

  /** Picks up a trial after a reload, or shows the one of somebody else. `until`: its end at the server in Unix seconds, 0 without one. */
  resume(until: number): void {
    if (!until || this.running || this.settling) return;
    let own: Own = {};
    try {
      own = JSON.parse(sessionStorage.getItem(this.#kind.store) ?? '{}');
    } catch {
      // unreadable: treated as somebody else's
    }
    if (own.token && own.end && own.end > Date.now()) this.#start({ ...own, end: own.end });
    else if (until * 1000 > Date.now() - 5000) this.#start({ end: Date.now() + Math.min(this.seconds * 1000, Math.max(1000, until * 1000 - Date.now())) });
  }

  async keep(): Promise<void> {
    if (!this.token || this.keeping) return;
    this.keeping = true;
    try {
      while (this.running) {
        try {
          // The change may drop packets silently, so don't wait for the browser to give up.
          await this.#kind.confirm(this.token, AbortSignal.timeout(5000));
          return await this.#finish();
        } catch (error) {
          if (error instanceof ApiError && error.code === 'reverted') return await this.#finish();
          if (error instanceof ApiError && (error.code === 'replaced' || error.code === 'not_restored')) {
            toastError(error);
            this.token = undefined;
            return await this.#finish();
          }
          if (!isOffline(error)) return toastError(error);
          this.offline = true;
          await pause(1500);
        }
      }
    } finally {
      this.keeping = false;
    }
  }

  #start({ end, token, wanted }: Own & { end: number }): void {
    this.#end = end;
    this.#wanted = wanted;
    this.token = token;
    this.hidden = this.offline = false;
    clearInterval(this.#timer);
    const tick = () => {
      this.left = Math.max(0, Math.ceil((this.#end - Date.now()) / 1000));
      if (!this.left) void this.#finish();
    };
    this.left = Math.max(1, Math.ceil((end - Date.now()) / 1000));
    this.#timer = setInterval(tick, 250);
  }

  /** Asks the server what is in force now, instead of guessing from what this page did. */
  async #finish(): Promise<void> {
    if (!this.#timer) return;
    this.settling = true;
    this.ended = Date.now();
    clearInterval(this.#timer);
    this.#timer = undefined;
    const own = Boolean(this.token);
    this.left = 0;
    this.token = undefined;
    try {
      sessionStorage.removeItem(this.#kind.store);
    } catch {
      // nothing stored
    }
    await this.#report(own);
    this.settling = false;
  }

  async #report(own: boolean): Promise<void> {
    const texts = this.#kind.texts();
    // The agent needs a moment to go back.
    let answered = false;
    for (let i = 0; i < 10; i++) {
      await pause(i ? 3000 : 700);
      const outcome = await this.#kind.outcome(AbortSignal.timeout(5000), this.#wanted).then((now) => { answered = true; return now; }, () => { answered = false; return undefined; });
      if (!outcome) continue;
      if (own) toast(texts[outcome], outcome === 'back' ? { type: 'warning', detail: texts.backText } : { type: 'success' });
      return;
    }
    if (own) toast((answered && texts.stuck) || texts.gone, { type: 'error' });
  }
}
