import { ApiError, CancelledError } from './api/client.ts';
import { messages } from './i18n/index.ts';

const t = messages('toast', { failed: 'Something went wrong. Reload the page and try again.' });

export type ToastType = 'success' | 'error' | 'warning' | 'info' | 'progress';
export type Toast = {
  id: number; type: ToastType; message: string; detail?: string;
  action?: { label: string; run: () => void };
  /** Goes away by itself although it has an action, because the same thing can be reached elsewhere. */
  fades?: boolean;
};
type Options = Partial<Omit<Toast, 'id' | 'message'>>;

/** Errors, work in progress and toasts with an action stay until closed (WCAG 2.2.1), so the stack is limited. */
const MAX = 4;
const SHOWN_MS = 6000;

class Toasts {
  list = $state.raw<Toast[]>([]);
  /** The one under the pointer or with the focus does not go away. */
  held: number | undefined;
  #next = 1;

  add(message: string, options: Options = {}): number {
    const toast: Toast = { type: 'info', ...options, id: this.#next++, message };
    this.list = [...this.list, toast];
    // An error is the last to make room.
    while (this.list.length > MAX) this.close((this.list.find(({ type }) => type !== 'error') ?? this.list[0]!).id);
    if (toast.fades || (toast.type !== 'error' && toast.type !== 'progress' && !toast.action)) this.#fade(toast.id);
    return toast.id;
  }

  rename(id: number, message: string): void {
    this.list = this.list.map((toast) => (toast.id === id && toast.message !== message ? { ...toast, message } : toast));
  }

  close(id: number): void {
    if (this.held === id) this.held = undefined;
    this.list = this.list.filter((toast) => toast.id !== id);
  }

  #fade(id: number): void {
    setTimeout(() => (this.held === id ? this.#fade(id) : this.close(id)), SHOWN_MS);
  }
}

export const toasts = new Toasts();
export const toast = (message: string, options?: Options) => toasts.add(message, options);

/** Message for a person; undefined when they cancelled themselves. */
export function errorText(error: unknown): string | undefined {
  if (error instanceof CancelledError) return undefined;
  if (error instanceof ApiError) return error.message;
  console.error(error);
  return t('failed');
}

export function toastError(error: unknown): void {
  const text = errorText(error);
  if (text) toast(text, { type: 'error' });
}
