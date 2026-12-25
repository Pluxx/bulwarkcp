import { api, ApiError, ok } from '#lib/api/client.ts';
import { messages } from '#lib/i18n/index.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { toast, toastError } from '#lib/toast.svelte.ts';
import type { Firewall } from './rules.ts';

const t = messages('firewall.trial.result', {
  kept: 'The new firewall rules stay', back: 'The previous firewall rules are back', backText: 'Nobody confirmed the change in time. Your rules are still in the list: change them and apply again.',
  lost: 'The server did not answer. If it took the new rules, it goes back to the previous ones by itself within a minute.', gone: 'The server still does not answer. The previous rules are back by now, so the firewall is probably not the reason.',
});
const TRIAL_MS = 60_000;
const STORE = 'bcp.firewall-trial';
const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const isOffline = (error: unknown) => error instanceof ApiError && (error.status === 0 || error.status >= 502);

/**
 * New rules on trial: they go away by themselves unless the token comes back within the minute. The token and the end live in the
 * tab's storage, so a reload doesn't lose them. Time is counted on this computer from before the request, because clocks differ.
 */
class Trial {
  /** Only the tab that applied the rules can keep them. */
  token = $state<string>();
  left = $state(0);
  keeping = $state(false);
  /** A confirmation did not get through; it is repeated until the time is over. */
  offline = $state(false);
  /** The person closed the dialog to let the time run out or to look at the page. */
  hidden = $state(false);
  running = $derived(this.left > 0);
  #end = 0;
  /** Between the end and the answer of the server the cached state is out of date. */
  #settling = false;
  #timer: ReturnType<typeof setInterval> | undefined;

  async apply(): Promise<void> {
    const sent = Date.now();
    let firewall: Firewall;
    try {
      firewall = await ok(api.POST('/firewall/apply'));
    } catch (error) {
      if (!isOffline(error)) throw error;
      throw new ApiError(0, 'offline', t('lost'));
    }
    queryClient.setQueryData(keys.firewall, firewall);
    // A dialog that asked for the identity may have taken a while before the rules were loaded.
    const end = Math.max(sent, Date.now() - 5000) + TRIAL_MS;
    this.#start(end, firewall.confirm_token);
    try {
      sessionStorage.setItem(STORE, JSON.stringify({ token: firewall.confirm_token, end }));
    } catch {
      // without storage only a reload loses the token
    }
  }

  /** Picks up a trial after a reload, or shows the one of somebody else. */
  resume({ pending, revert_at: revertAt }: Firewall): void {
    if (!pending || this.running || this.#settling) return;
    let own: { token?: string; end?: number } = {};
    try {
      own = JSON.parse(sessionStorage.getItem(STORE) ?? '{}');
    } catch {
      // unreadable: treated as somebody else's
    }
    if (own.token && own.end && own.end > Date.now()) this.#start(own.end, own.token);
    else this.#start(Date.now() + Math.min(TRIAL_MS, Math.max(1000, (revertAt ?? 0) * 1000 - Date.now())));
  }

  async keep(): Promise<void> {
    if (!this.token || this.keeping) return;
    this.keeping = true;
    try {
      while (this.running) {
        try {
          // New rules may drop packets silently, so don't wait for the browser to give up.
          await ok(api.POST('/firewall/confirm', { body: { token: this.token }, signal: AbortSignal.timeout(5000) }));
          return await this.#finish();
        } catch (error) {
          if (error instanceof ApiError && error.code === 'reverted') return await this.#finish();
          if (!isOffline(error)) return toastError(error);
          this.offline = true;
          await pause(1500);
        }
      }
    } finally {
      this.keeping = false;
    }
  }

  #start(end: number, token?: string): void {
    this.#end = end;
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

  /** Asks the server what is loaded now, instead of guessing from what this page did. */
  async #finish(): Promise<void> {
    if (!this.#timer) return;
    this.#settling = true;
    clearInterval(this.#timer);
    this.#timer = undefined;
    const own = Boolean(this.token);
    this.left = 0;
    this.token = undefined;
    try {
      sessionStorage.removeItem(STORE);
    } catch {
      // nothing stored
    }
    await this.#report(own);
    this.#settling = false;
  }

  async #report(own: boolean): Promise<void> {
    // The agent needs a moment to go back.
    for (let i = 0; i < 10; i++) {
      await pause(i ? 3000 : 700);
      const now = await queryClient.fetchQuery({ queryKey: keys.firewall, queryFn: () => ok(api.GET('/firewall', { signal: AbortSignal.timeout(5000) })), staleTime: 0, retry: false }).catch(() => undefined);
      if (!now || now.pending) continue;
      if (own) toast(now.changed ? t('back') : t('kept'), now.changed ? { type: 'warning', detail: t('backText') } : { type: 'success' });
      return;
    }
    if (own) toast(t('gone'), { type: 'error' });
  }
}
export const trial = new Trial();
