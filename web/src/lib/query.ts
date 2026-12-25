import { QueryClient } from '@tanstack/svelte-query';
import { ApiError, CancelledError } from './api/client.ts';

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
