import { QueryClient, type Query } from '@tanstack/svelte-query';
import { ApiError, CancelledError } from './api/client.ts';
import { emails, hideLater } from './emails.svelte.ts';
import { translateAnswer } from './i18n/sentences.ts';
import { maskEmails } from './mask.ts';
import { toasts } from './toast.svelte.ts';

/** Fresh data comes through events, so nothing polls and focusing the window refetches nothing. */
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 60_000,
      gcTime: 5 * 60_000,
      refetchOnWindowFocus: false,
      retry: (failures, error) => failures < 2 && !(error instanceof CancelledError) && !(error instanceof ApiError && error.status > 0 && error.status < 500),
    },
    mutations: { retry: false },
  },
});

let callOff = () => {};
/** Answers are shortened as they arrive, so those with an address are loaded again. Not the ones that run a script or cost tokens: they hold no short address. */
export function toggleEmails(): void {
  callOff();
  emails.shown = !emails.shown;
  callOff = emails.shown ? hideLater(toggleEmails) : () => {};
  const predicate = ({ queryKey, state }: Query) => queryKey[0] !== 'stack-modules' && queryKey[1] !== 'explain' && !!JSON.stringify(state.data)?.includes('@');
  if (!emails.shown) {
    // At once, even if loading them again fails.
    queryClient.setQueriesData({ predicate }, (data: unknown) => translateAnswer(structuredClone(data)));
    toasts.list = toasts.list.map((toast) => ({ ...toast, message: maskEmails(toast.message), ...(toast.detail && { detail: maskEmails(toast.detail) }) }));
  }
  void queryClient.invalidateQueries({ predicate });
}
